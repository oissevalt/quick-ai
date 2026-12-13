package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	maxRetries   = 2
	maxErrorBody = 64 << 10
)

var userAgent = "quick-ai/" + appVersion()

// chatClient sends Chat Completions requests to one endpoint.
type chatClient struct {
	endpoint string
	apiKey   Secret
	http     *http.Client
	// Set when the endpoint path doesn't end in /chat/completions, to hint
	// at a base URL given by mistake when the backend answers 404.
	unusualPath bool
}

// newChatClient posts to backend exactly as given: the full Chat Completions
// endpoint, such as https://host/v1/chat/completions.
//
// The API key is only ever sent over HTTPS, or over plain HTTP to a loopback
// address for local backends (Ollama, llama.cpp, ...). Redirects are never
// followed, so the key cannot be forwarded to another host or downgraded to
// plain HTTP.
func newChatClient(endpoint string, key Secret) (*chatClient, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("program.backend: %w", err)
	}
	if u.User != nil {
		return nil, errors.New("program.backend must not contain credentials")
	}

	tr, err := transportFor(u, endpoint)
	if err != nil {
		return nil, err
	}

	var rt http.RoundTripper = tr
	if Args.verbosity >= 3 {
		rt = loggingTransport{rt}
	}
	return &chatClient{
		endpoint:    endpoint,
		unusualPath: !strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/chat/completions"),
		apiKey:      key,
		http: &http.Client{
			Transport: rt,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// transportFor allows HTTPS anywhere, and plain HTTP only to loopback.
func transportFor(u *url.URL, endpoint string) (*http.Transport, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	switch {
	case u.Scheme == "https" && u.Host != "":
	case u.Scheme == "http" && isLoopbackHost(u.Hostname()):
		// Connect directly, and only to an address that is actually
		// loopback once the name has been resolved.
		tr.Proxy = nil
		d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: requireLoopback}
		tr.DialContext = d.DialContext
	case u.Scheme == "http":
		return nil, errors.New("program.backend: plain http is only allowed for localhost")
	default:
		return nil, fmt.Errorf("program.backend: unsupported URL %q", endpoint)
	}
	return tr, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

var errNotLoopback = errors.New("refusing HTTP connection to non-loopback address")

// requireLoopback runs after name resolution, on the address being dialled.
func requireLoopback(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("%w %s", errNotLoopback, host)
	}
	return nil
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// complete sends the request and calls onDelta with each piece of the reply
// as it arrives.
func (c *chatClient) complete(ctx context.Context, body []byte, onDelta func(string)) error {
	resp, err := c.send(ctx, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// A backend may ignore "stream": true and answer with one JSON object.
	if ct := resp.Header.Get("Content-Type"); strings.HasPrefix(ct, "application/json") {
		return decodeReply(resp.Body, onDelta)
	}
	return readEvents(resp.Body, func(data string) (bool, error) {
		return handleEvent(data, onDelta)
	})
}

// decodeReply reads a whole, non-streamed reply.
func decodeReply(r io.Reader, onDelta func(string)) error {
	var chunk completionChunk
	if err := json.NewDecoder(r).Decode(&chunk); err != nil {
		return fmt.Errorf("decoding response: %w", err)
	}
	if err := chunk.err(); err != nil {
		return err
	}
	if len(chunk.Choices) > 0 {
		onDelta(chunk.Choices[0].Message.Content)
	}
	return nil
}

// handleEvent reads one streamed chunk and reports whether the stream is done.
func handleEvent(data string, onDelta func(string)) (bool, error) {
	if data == "[DONE]" {
		return true, nil
	}
	var chunk completionChunk
	if err := json.Unmarshal([]byte(data), &chunk); err != nil {
		return false, fmt.Errorf("decoding stream event: %w", err)
	}
	if err := chunk.err(); err != nil {
		return false, err
	}
	if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
		onDelta(chunk.Choices[0].Delta.Content)
	}
	return false, nil
}

// send posts the body, retrying connection failures and retryable statuses.
// Only the request is retried, never a reply that has started streaming.
func (c *chatClient) send(ctx context.Context, body []byte) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := c.newRequest(ctx, body)
		if err != nil {
			return nil, err
		}
		resp, err := c.http.Do(req)
		if succeeded(resp, err) {
			return resp, nil
		}
		if attempt == maxRetries || ctx.Err() != nil || !shouldRetry(resp, err) {
			return nil, c.failure(resp, err)
		}
		if err := pause(ctx, resp, err, attempt); err != nil {
			return nil, err
		}
	}
}

func (c *chatClient) newRequest(ctx context.Context, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+string(c.apiKey))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", userAgent)
	return req, nil
}

func succeeded(resp *http.Response, err error) bool {
	return err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300
}

// failure is the error for an attempt that will not be retried.
func (c *chatClient) failure(resp *http.Response, err error) error {
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	err = responseError(resp)
	if resp.StatusCode == http.StatusNotFound && c.unusualPath {
		err = fmt.Errorf("%w\ncheck program.backend", err)
	}
	return err
}

// pause waits before the next attempt, unless ctx is done first.
func pause(ctx context.Context, resp *http.Response, err error, attempt int) error {
	delay := retryDelay(resp, attempt)
	infof("Request failed (%s), retrying in %s", retryReason(resp, err), delay.Round(time.Millisecond))
	select {
	case <-time.After(delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// retryReason describes a failed attempt, and drains a response to be retried.
func retryReason(resp *http.Response, err error) string {
	if err != nil {
		return err.Error()
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBody))
	resp.Body.Close()
	return resp.Status
}

func shouldRetry(resp *http.Response, err error) bool {
	if err != nil {
		var certErr *tls.CertificateVerificationError
		return !errors.Is(err, errNotLoopback) && !errors.As(err, &certErr)
	}
	switch resp.Header.Get("X-Should-Retry") {
	case "true":
		return true
	case "false":
		return false
	}
	switch resp.StatusCode {
	case http.StatusRequestTimeout, http.StatusConflict, http.StatusTooManyRequests:
		return true
	}
	return resp.StatusCode >= 500
}

// retryDelay honours Retry-After(-Ms) when it asks for at most a minute, and
// otherwise backs off exponentially from half a second, with jitter.
func retryDelay(resp *http.Response, attempt int) time.Duration {
	if resp != nil {
		if d, ok := serverDelay(resp.Header); ok {
			return d
		}
	}
	d := min(500*time.Millisecond<<attempt, 8*time.Second)
	return time.Duration(float64(d) * (1 - 0.25*rand.Float64()))
}

// serverDelay is the delay the backend asked for, if it is acceptable.
func serverDelay(h http.Header) (time.Duration, bool) {
	if ms, err := strconv.ParseFloat(h.Get("Retry-After-Ms"), 64); err == nil {
		if d := time.Duration(ms * float64(time.Millisecond)); acceptableDelay(d) {
			return d, true
		}
	}
	d := parseRetryAfter(h.Get("Retry-After"))
	return d, acceptableDelay(d)
}

// parseRetryAfter reads seconds or an HTTP date; -1 when absent or invalid.
func parseRetryAfter(v string) time.Duration {
	if s, err := strconv.Atoi(v); err == nil {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return time.Until(t)
	}
	return -1
}

func acceptableDelay(d time.Duration) bool {
	return d >= 0 && d <= time.Minute
}

// completionChunk covers a streamed chunk and a whole non-streamed reply.
type completionChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error json.RawMessage `json:"error"`
}

func (c *completionChunk) err() error {
	if msg := apiErrorMessage(c.Error); msg != "" {
		return errors.New("backend error: " + msg)
	}
	return nil
}

// apiErrorMessage reads an "error" field, either a string or an object such
// as {"message": "...", "code": 401}.
func apiErrorMessage(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var e struct {
		Message string `json:"message"`
		Code    any    `json:"code"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Message != "" {
		if e.Code != nil {
			return fmt.Sprintf("%s (code %v)", e.Message, e.Code)
		}
		return e.Message
	}
	return string(raw)
}

func responseError(resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	msg := ""
	var body struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(data, &body) == nil {
		msg = apiErrorMessage(body.Error)
	}
	if msg == "" {
		msg = strings.TrimSpace(string(data))
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		msg = "redirect to " + resp.Header.Get("Location") + " not followed; check program.backend"
	}
	if msg == "" {
		return fmt.Errorf("backend returned %s", resp.Status)
	}
	return fmt.Errorf("backend returned %s: %s", resp.Status, msg)
}

// readEvents parses a server-sent event stream and calls handle with the data
// of each event, until handle reports done or the stream ends.
func readEvents(r io.Reader, handle func(data string) (done bool, err error)) error {
	br := bufio.NewReader(r)
	ev := eventReader{handle: handle}
	for {
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if done, herr := ev.line(strings.TrimRight(line, "\r\n")); herr != nil || done {
			return herr
		}
		if err == io.EOF {
			_, err := ev.flush()
			return err
		}
	}
}

// eventReader gathers the data lines of one event at a time.
type eventReader struct {
	data   []string
	handle func(data string) (done bool, err error)
}

func (e *eventReader) line(line string) (bool, error) {
	switch {
	case line == "":
		return e.flush()
	case strings.HasPrefix(line, ":"):
		// Comment, e.g. OpenRouter's keep-alive ": OPENROUTER PROCESSING".
	default:
		if field, value, _ := strings.Cut(line, ":"); field == "data" {
			e.data = append(e.data, strings.TrimPrefix(value, " "))
		}
	}
	return false, nil
}

func (e *eventReader) flush() (bool, error) {
	if len(e.data) == 0 {
		return false, nil
	}
	d := strings.Join(e.data, "\n")
	e.data = e.data[:0]
	return e.handle(d)
}

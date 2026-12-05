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

var userAgent = "quick-ai/" + version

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
		return nil, fmt.Errorf("program.backend: plain http is only allowed for localhost; use https for %s", u.Host)
	default:
		return nil, fmt.Errorf("program.backend: unsupported URL %q", endpoint)
	}

	var rt http.RoundTripper = tr
	if CLIArgs.verbosity >= 3 {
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

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

var errNotLoopback = errors.New("refusing plain-HTTP connection to a non-loopback address")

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
		var chunk completionChunk
		if err := json.NewDecoder(resp.Body).Decode(&chunk); err != nil {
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

	return readEvents(resp.Body, func(data string) (bool, error) {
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
	})
}

// send posts the body, retrying connection failures and retryable statuses.
// Only the request is retried, never a reply that has started streaming.
func (c *chatClient) send(ctx context.Context, body []byte) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+string(c.apiKey))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("User-Agent", userAgent)

		resp, err := c.http.Do(req)
		if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}
		if attempt == maxRetries || ctx.Err() != nil || !shouldRetry(resp, err) {
			if err != nil {
				return nil, err
			}
			defer resp.Body.Close()
			err := responseError(resp)
			if resp.StatusCode == http.StatusNotFound && c.unusualPath {
				err = fmt.Errorf("%w\nprogram.backend is used as-is; it usually ends in /chat/completions", err)
			}
			return nil, err
		}

		delay := retryDelay(resp, attempt)
		reason := ""
		if err != nil {
			reason = err.Error()
		} else {
			reason = resp.Status
			io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBody))
			resp.Body.Close()
		}
		infof("Request failed (%s), retrying in %s", reason, delay.Round(time.Millisecond))
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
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
		if ms, err := strconv.ParseFloat(resp.Header.Get("Retry-After-Ms"), 64); err == nil {
			if d := time.Duration(ms * float64(time.Millisecond)); d >= 0 && d <= time.Minute {
				return d
			}
		}
		if v := resp.Header.Get("Retry-After"); v != "" {
			d := time.Duration(-1)
			if s, err := strconv.Atoi(v); err == nil {
				d = time.Duration(s) * time.Second
			} else if t, err := http.ParseTime(v); err == nil {
				d = time.Until(t)
			}
			if d >= 0 && d <= time.Minute {
				return d
			}
		}
	}
	d := min(500*time.Millisecond<<attempt, 8*time.Second)
	return time.Duration(float64(d) * (1 - 0.25*rand.Float64()))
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
	var data []string
	flush := func() (bool, error) {
		if len(data) == 0 {
			return false, nil
		}
		d := strings.Join(data, "\n")
		data = data[:0]
		return handle(d)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		eof := err == io.EOF
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if done, err := flush(); err != nil || done {
				return err
			}
		case strings.HasPrefix(line, ":"):
			// Comment, e.g. OpenRouter's keep-alive ": OPENROUTER PROCESSING".
		default:
			if field, value, _ := strings.Cut(line, ":"); field == "data" {
				data = append(data, strings.TrimPrefix(value, " "))
			}
		}
		if eof {
			_, err := flush()
			return err
		}
	}
}

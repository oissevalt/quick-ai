package main

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewChatClientChecksTheBackend(t *testing.T) {
	for endpoint, want := range map[string]string{
		"https://api.example.com/v1/chat/completions": "",
		"http://localhost:11434/v1/chat/completions":  "",
		"http://127.0.0.1:8080/v1/chat/completions":   "",
		"http://[::1]:8080/v1/chat/completions":       "",
		"http://example.com/v1/chat/completions":      "program.backend: plain http is only allowed for localhost",
		"http://10.0.0.1/v1/chat/completions":         "program.backend: plain http is only allowed for localhost",
		"https://user:pw@example.com/":                "program.backend must not contain credentials",
		"ftp://example.com/":                          `program.backend: unsupported URL "ftp://example.com/"`,
		"https:///nohost":                             `program.backend: unsupported URL "https:///nohost"`,
		"://bad":                                      `program.backend: parse "://bad": missing protocol scheme`,
	} {
		_, err := newChatClient(endpoint, "k")
		if got := errText(err); got != want {
			t.Errorf("%s: got %q, want %q", endpoint, got, want)
		}
	}
}

func TestNewChatClientNoticesUnusualPaths(t *testing.T) {
	for endpoint, want := range map[string]bool{
		"https://h/v1/chat/completions":  false,
		"https://h/v1/chat/completions/": false,
		"https://h/v1":                   true,
	} {
		c, err := newChatClient(endpoint, "k")
		if err != nil || c.unusualPath != want {
			t.Errorf("%s: unusualPath = %v, %v", endpoint, c.unusualPath, err)
		}
	}
}

func TestNewChatClientLogsHTTPAtVerbosity3(t *testing.T) {
	Args.verbosity = 3
	t.Cleanup(func() { Args.verbosity = 0 })
	c, _ := newChatClient("https://h/v1/chat/completions", "k")
	if _, ok := c.http.Transport.(loggingTransport); !ok {
		t.Errorf("transport is %T", c.http.Transport)
	}
}

func TestRequireLoopback(t *testing.T) {
	if err := requireLoopback("tcp", "127.0.0.1:80", nil); err != nil {
		t.Error(err)
	}
	if err := requireLoopback("tcp", "10.0.0.1:80", nil); !errors.Is(err, errNotLoopback) {
		t.Errorf("10.0.0.1: %v", err)
	}
	if err := requireLoopback("tcp", "nonsense", nil); err == nil {
		t.Error("no port: no error")
	}
}

// backend serves each request with the next handler, the last one repeating.
func backend(t *testing.T, handlers ...http.HandlerFunc) (*chatClient, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(n.Add(1)) - 1
		handlers[min(i, len(handlers)-1)](w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := newChatClient(srv.URL+"/v1/chat/completions", "secret")
	if err != nil {
		t.Fatal(err)
	}
	return c, &n
}

func stream(events ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, strings.Join(events, ""))
	}
}

func status(code int, headers map[string]string, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(code)
		io.WriteString(w, body)
	}
}

func collect(t *testing.T, c *chatClient) (string, error) {
	t.Helper()
	var sb strings.Builder
	err := c.complete(context.Background(), []byte(`{}`), func(s string) { sb.WriteString(s) })
	return sb.String(), err
}

func TestCompleteStreams(t *testing.T) {
	var got *http.Request
	c, _ := backend(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		stream(
			": OPENROUTER PROCESSING\n\n",
			"data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n",
			"data: {\"choices\":[{\"delta\":{}}]}\n\n",
			"data: {\"choices\":[]}\n\n",
			"event: x\ndata: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\r\n\r\n",
			"data: [DONE]\n\n",
			"data: {\"choices\":[{\"delta\":{\"content\":\"ignored\"}}]}\n\n",
		)(w, r)
	})
	reply, err := collect(t, c)
	if err != nil || reply != "Hello" {
		t.Errorf("got %q, %v", reply, err)
	}
	for k, v := range map[string]string{
		"Authorization": "Bearer secret", "Content-Type": "application/json",
		"Accept": "text/event-stream", "User-Agent": userAgent,
	} {
		if got.Header.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, got.Header.Get(k), v)
		}
	}
}

func TestCompleteStreamErrors(t *testing.T) {
	c, _ := backend(t, stream("data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n", "data: {\"error\":\"boom\"}\n\n"))
	if reply, err := collect(t, c); reply != "a" || errText(err) != "backend error: boom" {
		t.Errorf("error event: %q, %v", reply, err)
	}
	c, _ = backend(t, stream("data: {nope\n\n"))
	if _, err := collect(t, c); !strings.HasPrefix(errText(err), "decoding stream event: ") {
		t.Errorf("bad json: %v", err)
	}
}

func TestCompleteAcceptsAWholeJSONReply(t *testing.T) {
	c, _ := backend(t, status(200, map[string]string{"Content-Type": "application/json; charset=utf-8"},
		`{"choices":[{"message":{"content":"whole"}}]}`))
	if reply, err := collect(t, c); reply != "whole" || err != nil {
		t.Errorf("got %q, %v", reply, err)
	}
	c, _ = backend(t, status(200, map[string]string{"Content-Type": "application/json"}, `{"choices":[]}`))
	if reply, err := collect(t, c); reply != "" || err != nil {
		t.Errorf("no choices: %q, %v", reply, err)
	}
	c, _ = backend(t, status(200, map[string]string{"Content-Type": "application/json"}, `{"error":{"message":"bad key","code":401}}`))
	if _, err := collect(t, c); errText(err) != "backend error: bad key (code 401)" {
		t.Errorf("error: %v", err)
	}
	c, _ = backend(t, status(200, map[string]string{"Content-Type": "application/json"}, `{`))
	if _, err := collect(t, c); !strings.HasPrefix(errText(err), "decoding response: ") {
		t.Errorf("bad json: %v", err)
	}
}

func TestSendRetriesThenSucceeds(t *testing.T) {
	c, n := backend(t,
		status(503, map[string]string{"Retry-After-Ms": "1"}, "busy"),
		status(429, map[string]string{"Retry-After": "0"}, ""),
		stream("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n"),
	)
	if reply, err := collect(t, c); reply != "ok" || err != nil || n.Load() != 3 {
		t.Errorf("got %q, %v after %d requests", reply, err, n.Load())
	}
}

func TestSendGivesUpAfterMaxRetries(t *testing.T) {
	c, n := backend(t, status(500, map[string]string{"Retry-After-Ms": "0"}, `{"error":"down"}`))
	if _, err := collect(t, c); errText(err) != "backend returned 500 Internal Server Error: down" || n.Load() != maxRetries+1 {
		t.Errorf("got %v after %d requests", err, n.Load())
	}
}

func TestSendDoesNotRetryClientErrors(t *testing.T) {
	c, n := backend(t, status(401, nil, `{"error":{"message":"no"}}`))
	if _, err := collect(t, c); errText(err) != "backend returned 401 Unauthorized: no" || n.Load() != 1 {
		t.Errorf("got %v after %d requests", err, n.Load())
	}
}

func TestSendTreatsOnly2xxAsSuccess(t *testing.T) {
	c, n := backend(t, status(300, map[string]string{"Location": "https://elsewhere/"}, ""))
	if _, err := collect(t, c); errText(err) != "backend returned 300 Multiple Choices: redirect to https://elsewhere/ not followed; check program.backend" || n.Load() != 1 {
		t.Errorf("got %v after %d requests", err, n.Load())
	}
}

func TestSendHintsAtTheBackendPathOn404(t *testing.T) {
	c, _ := backend(t, status(404, nil, ""))
	if _, err := collect(t, c); errText(err) != "backend returned 404 Not Found" {
		t.Errorf("usual path: %v", err)
	}
	c.unusualPath = true
	if _, err := collect(t, c); errText(err) != "backend returned 404 Not Found\ncheck program.backend" {
		t.Errorf("unusual path: %v", err)
	}
}

func TestSendStopsWhenCancelled(t *testing.T) {
	c, n := backend(t, status(503, map[string]string{"Retry-After": "30"}, ""))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.send(ctx, nil)
	if !errors.Is(err, context.DeadlineExceeded) || n.Load() != 1 {
		t.Errorf("got %v after %d requests", err, n.Load())
	}
}

func TestSendReportsConnectionFailures(t *testing.T) {
	c, err := newChatClient("http://127.0.0.1:1/v1/chat/completions", "k")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.send(ctx, nil); err == nil {
		t.Error("no error")
	}
	c.endpoint = "http://127.0.0.1:1/\x7f"
	if _, err := c.send(context.Background(), nil); err == nil {
		t.Error("bad URL: no error")
	}
}

func TestShouldRetry(t *testing.T) {
	resp := func(code int, h string) *http.Response {
		r := &http.Response{StatusCode: code, Header: http.Header{}}
		if h != "" {
			r.Header.Set("X-Should-Retry", h)
		}
		return r
	}
	for _, tc := range []struct {
		resp *http.Response
		err  error
		want bool
	}{
		{nil, errors.New("connection reset"), true},
		{nil, errNotLoopback, false},
		{nil, &tls.CertificateVerificationError{}, false},
		{resp(400, "true"), nil, true},
		{resp(500, "false"), nil, false},
		{resp(408, ""), nil, true},
		{resp(409, ""), nil, true},
		{resp(429, ""), nil, true},
		{resp(499, ""), nil, false},
		{resp(500, ""), nil, true},
	} {
		if got := shouldRetry(tc.resp, tc.err); got != tc.want {
			t.Errorf("%+v, %v: got %v", tc.resp, tc.err, got)
		}
	}
}

func TestRetryDelay(t *testing.T) {
	resp := func(h ...string) *http.Response {
		r := &http.Response{Header: http.Header{}}
		for i := 0; i < len(h); i += 2 {
			r.Header.Set(h[i], h[i+1])
		}
		return r
	}
	for _, tc := range []struct {
		resp *http.Response
		want time.Duration
	}{
		{resp("Retry-After-Ms", "250.5"), 250500 * time.Microsecond},
		{resp("Retry-After-Ms", "90000", "Retry-After", "2"), 2 * time.Second},
		{resp("Retry-After", "60"), time.Minute},
		{resp("Retry-After", "0"), 0},
		{resp("Retry-After-Ms", "0"), 0},
		{resp("Retry-After", time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat)), -1},
		{resp("Retry-After", "61"), -1},
		{resp("Retry-After", "soon"), -1},
		{resp(), -1},
		{nil, -1},
	} {
		got := retryDelay(tc.resp, 0)
		if tc.want >= 0 && got != tc.want {
			t.Errorf("%v: got %v, want %v", tc.resp, got, tc.want)
		}
		if tc.want < 0 && (got < 375*time.Millisecond || got > 500*time.Millisecond) {
			t.Errorf("%v: got %v, want backoff", tc.resp, got)
		}
	}
	future := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	if got := retryDelay(resp("Retry-After", future), 0); got <= 28*time.Second || got > 30*time.Second {
		t.Errorf("date: got %v", got)
	}
	if got := retryDelay(nil, 3); got < 3*time.Second || got > 4*time.Second {
		t.Errorf("attempt 3: got %v", got)
	}
	if got := retryDelay(nil, 10); got < 6*time.Second || got > 8*time.Second {
		t.Errorf("attempt 10: got %v", got)
	}
}

func TestAPIErrorMessage(t *testing.T) {
	for raw, want := range map[string]string{
		``:                                 "",
		`null`:                             "",
		`"plain"`:                          "plain",
		`{"message":"m"}`:                  "m",
		`{"message":"m","code":"invalid"}`: "m (code invalid)",
		`{"code":5}`:                       `{"code":5}`,
		`42`:                               `42`,
		`5`:                                `5`,
	} {
		if got := apiErrorMessage([]byte(raw)); got != want {
			t.Errorf("%s: got %q, want %q", raw, got, want)
		}
	}
}

func TestResponseError(t *testing.T) {
	resp := func(code int, body string, h ...string) *http.Response {
		r := &http.Response{StatusCode: code, Status: http.StatusText(code), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
		for i := 0; i < len(h); i += 2 {
			r.Header.Set(h[i], h[i+1])
		}
		return r
	}
	long := strings.Repeat("x", 301)
	for _, tc := range []struct {
		resp *http.Response
		want string
	}{
		{resp(500, `{"error":"e"}`), "backend returned Internal Server Error: e"},
		{resp(500, "  oops \n"), "backend returned Internal Server Error: oops"},
		{resp(500, ""), "backend returned Internal Server Error"},
		{resp(500, long), "backend returned Internal Server Error: " + long[:300] + "…"},
		{resp(500, long[:300]), "backend returned Internal Server Error: " + long[:300]},
		{resp(300, "", "Location", "https://x/"), "backend returned Multiple Choices: redirect to https://x/ not followed; check program.backend"},
		{resp(400, "bad"), "backend returned Bad Request: bad"},
		{resp(500, `{"other":1}`), `backend returned Internal Server Error: {"other":1}`},
		{resp(301, "moved", "Location", "https://x/"), "backend returned Moved Permanently: redirect to https://x/ not followed; check program.backend"},
	} {
		if got := errText(responseError(tc.resp)); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestReadEvents(t *testing.T) {
	var got []string
	handle := func(d string) (bool, error) {
		got = append(got, d)
		return d == "stop", nil
	}
	in := "data: a\ndata:b\nid: 1\n\n\n: comment\ndata: c\n\ndata: stop\n\ndata: after\n\n"
	if err := readEvents(strings.NewReader(in), handle); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "a\nb|c|stop" {
		t.Errorf("got %q", got)
	}

	got = nil
	if err := readEvents(strings.NewReader("data: x\n\ndata: tail"), handle); err != nil || strings.Join(got, "|") != "x|tail" {
		t.Errorf("unterminated: %q, %v", got, err)
	}

	boom := errors.New("boom")
	if err := readEvents(strings.NewReader("data: x\n\n"), func(string) (bool, error) { return false, boom }); err != boom {
		t.Errorf("handler error: %v", err)
	}
	if err := readEvents(io.MultiReader(strings.NewReader("data: x\n"), errReader{boom}), handle); err != boom {
		t.Errorf("read error: %v", err)
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

package main

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestLogHTTPRedactsCredentials(t *testing.T) {
	req, _ := http.NewRequest("POST", "https://h/v1/chat/completions", strings.NewReader(`{"model":"m"}`))
	req.Header.Set("Authorization", "Bearer sk-secret")
	req.Header.Set("X-Api-Key", "raw-secret")
	req.Header.Set("Cookie", "a=b c=d")
	var stderr string
	var resp *http.Response
	stderr = captureStderr(t, func() {
		resp, _ = logHTTP(req, func(*http.Request) (*http.Response, error) {
			return &http.Response{
				Proto: "HTTP/1.1", Status: "400 Bad Request", StatusCode: 400,
				Header: http.Header{"Set-Cookie": {"s=1"}},
				Body:   io.NopCloser(strings.NewReader(`{"error":"bad"}`)),
			}, nil
		})
	})
	for _, want := range []string{
		"> POST https://h/v1/chat/completions\n",
		"> Authorization: Bearer [REDACTED]\n",
		"> X-Api-Key: [REDACTED]\n",
		"> Cookie: [REDACTED]\n",
		"{\n  \"model\": \"m\"\n}\n",
		"< HTTP/1.1 400 Bad Request (",
		"< Set-Cookie: [REDACTED]\n",
		"{\n  \"error\": \"bad\"\n}\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("missing %q in:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "secret") {
		t.Errorf("leaked a credential:\n%s", stderr)
	}
	if body, _ := io.ReadAll(resp.Body); string(body) != `{"error":"bad"}` {
		t.Errorf("error body not kept for the caller: %q", body)
	}
}

func TestLogHTTPLeavesStreamsAlone(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://h/", nil)
	stderr := captureStderr(t, func() {
		logHTTP(req, func(*http.Request) (*http.Response, error) {
			return &http.Response{Status: "200 OK", StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("data: x"))}, nil
		})
	})
	if strings.Contains(stderr, "data: x") {
		t.Errorf("streamed body was logged:\n%s", stderr)
	}
}

func TestLogHTTPReportsTransportErrors(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://h/", nil)
	var err error
	stderr := captureStderr(t, func() {
		_, err = loggingTransport{roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("refused")
		})}.RoundTrip(req)
	})
	if errText(err) != "refused" || !strings.Contains(stderr, "< error after ") || !strings.Contains(stderr, ": refused\n") {
		t.Errorf("err %v, stderr:\n%s", err, stderr)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRedactHeader(t *testing.T) {
	for in, want := range map[string]string{
		"Bearer abc":  "Bearer [REDACTED]",
		"abc":         "[REDACTED]",
		"a=b c=d":     "[REDACTED]",
		"Basic x y z": "Basic [REDACTED]",
	} {
		if got := redactHeader(in); got != want {
			t.Errorf("redactHeader(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSecretNeverPrints(t *testing.T) {
	s := Secret("sk")
	if s.String() != "[REDACTED]" || s.GoString() != `"[REDACTED]"` {
		t.Errorf("got %s %#v", s, s)
	}
}

func TestIndentJSON(t *testing.T) {
	if got := indentJSON([]byte(`{"a":1}`)); got != "{\n  \"a\": 1\n}" {
		t.Errorf("json: %q", got)
	}
	if got := indentJSON([]byte("not json")); got != "not json" {
		t.Errorf("text: %q", got)
	}
}

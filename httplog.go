package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

var sensitiveHeaders = []string{
	"Authorization", "Proxy-Authorization", "Api-Key", "X-Api-Key", "Cookie", "Set-Cookie",
}

// loggingTransport prints each request and response to stderr, with
// credentials redacted. Streamed response bodies are not printed; error
// bodies are.
type loggingTransport struct{ next http.RoundTripper }

func (t loggingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return logHTTP(req, t.next.RoundTrip)
}

func logHTTP(req *http.Request, next func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "> %s %s\n", req.Method, req.URL)
	writeHeaders(&b, "> ", req.Header)
	if req.GetBody != nil {
		if body, err := req.GetBody(); err == nil {
			data, _ := io.ReadAll(body)
			body.Close()
			b.WriteString(">\n")
			b.WriteString(indentJSON(data))
			b.WriteString("\n")
		}
	}
	os.Stderr.WriteString(b.String())

	start := time.Now()
	resp, err := next(req)
	elapsed := time.Since(start).Round(time.Millisecond)
	if err != nil {
		fmt.Fprintf(os.Stderr, "< error after %s: %v\n", elapsed, err)
		return resp, err
	}

	b.Reset()
	fmt.Fprintf(&b, "< %s %s (%s)\n", resp.Proto, resp.Status, elapsed)
	writeHeaders(&b, "< ", resp.Header)
	if resp.StatusCode >= 400 {
		data, rerr := io.ReadAll(resp.Body)
		resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(data))
		if rerr == nil {
			b.WriteString(">\n")
			b.WriteString(indentJSON(data))
			b.WriteString("\n")
		}
	}
	os.Stderr.WriteString(b.String())
	return resp, nil
}

func writeHeaders(b *strings.Builder, prefix string, h http.Header) {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		for _, v := range h[k] {
			if slices.ContainsFunc(sensitiveHeaders, func(s string) bool { return strings.EqualFold(s, k) }) {
				v = redactHeader(v)
			}
			fmt.Fprintf(b, "%s%s: %s\n", prefix, k, v)
		}
	}
}

// redactHeader hides a credential, keeping an auth scheme such as "Bearer".
func redactHeader(v string) string {
	if scheme, cred, ok := strings.Cut(v, " "); ok && !strings.Contains(scheme, "=") {
		return scheme + " " + Secret(cred).String()
	}
	return Secret(v).String()
}

func indentJSON(data []byte) string {
	var out bytes.Buffer
	if json.Indent(&out, data, "", "  ") == nil {
		return out.String()
	}
	return string(data)
}

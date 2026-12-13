package main

import (
	"io"
	"os"
	"testing"
)

// redirect points *f at a pipe while fn runs and returns what was written.
func redirect(t *testing.T, f **os.File, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := *f
	*f = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { *f = old }()
	fn()
	w.Close()
	return <-done
}

// captureStderr runs fn with os.Stderr redirected and returns what it wrote.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	return redirect(t, &os.Stderr, fn)
}

// captureOutput runs fn with os.Stdout and os.Stderr redirected.
func captureOutput(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	stderr = redirect(t, &os.Stderr, func() {
		stdout = redirect(t, &os.Stdout, fn)
	})
	return stdout, stderr
}

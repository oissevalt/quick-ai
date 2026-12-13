//go:build darwin

package main

import (
	"strings"
	"testing"
)

func TestAppendOSReadsThisMac(t *testing.T) {
	got, err := appendOS("")
	if err != nil || !strings.HasPrefix(got, "Operating system: macOS ") {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := appendOS("productname"); err != nil || got != "Operating system ProductName: macOS" {
		t.Errorf("key: got %q, %v", got, err)
	}
}

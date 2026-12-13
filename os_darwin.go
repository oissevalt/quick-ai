//go:build darwin

package main

import (
	"fmt"
	"os"
)

const systemVersionPath = "/System/Library/CoreServices/SystemVersion.plist"

// appendOS reads a key from SystemVersion.plist; see systemVersionEntry.
func appendOS(key string) (string, error) {
	f, err := os.Open(systemVersionPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	vars, err := parsePlistStrings(f)
	if err != nil {
		return "", fmt.Errorf("%s: %w", systemVersionPath, err)
	}
	return systemVersionEntry(systemVersionPath, vars, key)
}

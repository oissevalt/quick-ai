//go:build !windows && !darwin

package main

// osReleasePaths are tried in order, as os-release(5) prescribes.
var osReleasePaths = []string{"/etc/os-release", "/usr/lib/os-release"}

// appendOS reads a key from os-release; see osReleaseEntry.
func appendOS(key string) (string, error) {
	path, vars, err := readOSRelease(osReleasePaths)
	if err != nil {
		return "", err
	}
	return osReleaseEntry(path, vars, key)
}

//go:build !windows && !darwin

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// osReleasePaths are tried in order, as os-release(5) prescribes.
var osReleasePaths = []string{"/etc/os-release", "/usr/lib/os-release"}

// appendOS reads a key from os-release, case-insensitively. With no key it
// gives PRETTY_NAME, falling back to NAME and VERSION.
func appendOS(key string) (string, error) {
	path, vars, err := readOSRelease()
	if err != nil {
		return "", err
	}
	if key == "" {
		name := osReleaseDisplayName(vars)
		if name == "" {
			return "", fmt.Errorf("%s has neither PRETTY_NAME nor NAME", path)
		}
		return "Operating system: " + name, nil
	}
	key = strings.ToUpper(key)
	val, ok := vars[key]
	if !ok {
		return "", fmt.Errorf("%s has no key %s", path, key)
	}
	return fmt.Sprintf("Operating system %s: %s", key, val), nil
}

// osReleaseDisplayName gives PRETTY_NAME (or NAME) followed by the version,
// unless the name already carries it, as in "Ubuntu 24.04.1 LTS". Rolling
// releases without a version fall back to BUILD_ID, as in "Arch Linux rolling".
func osReleaseDisplayName(vars map[string]string) string {
	name := vars["PRETTY_NAME"]
	if name == "" {
		name = vars["NAME"]
	}
	if name == "" {
		return ""
	}
	for _, k := range []string{"VERSION_ID", "VERSION"} {
		if v := vars[k]; v != "" && strings.Contains(name, v) {
			return name
		}
	}
	for _, k := range []string{"VERSION", "VERSION_ID", "BUILD_ID"} {
		if v := vars[k]; v != "" {
			return name + " " + v
		}
	}
	return name
}

func readOSRelease() (string, map[string]string, error) {
	var errs []error
	for _, path := range osReleasePaths {
		f, err := os.Open(path)
		if errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		if err != nil {
			return "", nil, err
		}
		defer f.Close()
		vars, err := parseOSRelease(f)
		if err != nil {
			return "", nil, fmt.Errorf("%s: %w", path, err)
		}
		return path, vars, nil
	}
	return "", nil, errors.Join(errs...)
}

// parseOSRelease parses the shell-compatible KEY=VALUE format of
// os-release(5); keys are upper-cased.
func parseOSRelease(f *os.File) (map[string]string, error) {
	vars := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		vars[strings.ToUpper(strings.TrimSpace(k))] = unquoteOSRelease(strings.TrimSpace(v))
	}
	return vars, sc.Err()
}

// unquoteOSRelease strips single or double quotes; inside double quotes,
// a backslash escapes $, ", \ and `.
func unquoteOSRelease(v string) string {
	if len(v) < 2 || v[0] != v[len(v)-1] || (v[0] != '"' && v[0] != '\'') {
		return v
	}
	q, v := v[0], v[1:len(v)-1]
	if q == '\'' {
		return v
	}
	var sb strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) && strings.IndexByte("$\"\\`", v[i+1]) >= 0 {
			i++
		}
		sb.WriteByte(v[i])
	}
	return sb.String()
}

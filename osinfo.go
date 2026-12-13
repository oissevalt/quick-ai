package main

// Parsing for the `os` append entry. The files read differ by platform (see
// os_unix.go, os_darwin.go and os_windows.go), but parsing them doesn't, so it
// lives here where it can be tested on any platform.

import (
	"bufio"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// osReleaseEntry gives key from os-release, case-insensitively. With no key it
// gives PRETTY_NAME, falling back to NAME and VERSION.
func osReleaseEntry(path string, vars map[string]string, key string) (string, error) {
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

// readOSRelease parses the first of paths that exists.
func readOSRelease(paths []string) (string, map[string]string, error) {
	var errs []error
	for _, path := range paths {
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
func parseOSRelease(r io.Reader) (map[string]string, error) {
	vars := map[string]string{}
	sc := bufio.NewScanner(r)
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
	return unescapeDoubleQuoted(v)
}

func unescapeDoubleQuoted(v string) string {
	var sb strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) && strings.IndexByte("$\"\\`", v[i+1]) >= 0 {
			i++
		}
		sb.WriteByte(v[i])
	}
	return sb.String()
}

// systemVersionEntry gives key from SystemVersion.plist, case-insensitively.
// With no key it gives the product name and version, such as
// "macOS 15.1 (24B83)".
func systemVersionEntry(path string, vars map[string]string, key string) (string, error) {
	if key == "" {
		s, err := systemVersionName(path, vars)
		if err != nil {
			return "", err
		}
		return "Operating system: " + s, nil
	}
	k, v, ok := lookupFold(vars, key)
	if !ok {
		return "", fmt.Errorf("%s has no key %s", path, key)
	}
	return fmt.Sprintf("Operating system %s: %s", k, v), nil
}

func systemVersionName(path string, vars map[string]string) (string, error) {
	_, name, _ := lookupFold(vars, "ProductName")
	_, version, ok := lookupFold(vars, "ProductUserVisibleVersion")
	if !ok {
		_, version, _ = lookupFold(vars, "ProductVersion")
	}
	if name == "" {
		return "", fmt.Errorf("%s has no ProductName", path)
	}
	s := strings.TrimSpace(name + " " + version)
	if _, build, _ := lookupFold(vars, "ProductBuildVersion"); build != "" {
		s += " (" + build + ")"
	}
	return s, nil
}

// lookupFold finds name in vars case-insensitively, returning the key as
// spelled in vars.
func lookupFold(vars map[string]string, name string) (string, string, bool) {
	for k, v := range vars {
		if strings.EqualFold(k, name) {
			return k, v, true
		}
	}
	return "", "", false
}

// parsePlistStrings collects the <key>/<string> pairs of an XML property
// list's top-level dict; values of other types are ignored.
func parsePlistStrings(r io.Reader) (map[string]string, error) {
	p := plistParser{dec: xml.NewDecoder(r), vars: map[string]string{}}
	for {
		tok, err := p.dec.Token()
		if errors.Is(err, io.EOF) {
			return p.vars, nil
		}
		if err != nil {
			return nil, err
		}
		if err := p.token(tok); err != nil {
			return nil, err
		}
	}
}

type plistParser struct {
	dec   *xml.Decoder
	vars  map[string]string
	depth int
	key   string // the <key> waiting for its value
}

func (p *plistParser) token(tok xml.Token) error {
	switch t := tok.(type) {
	case xml.StartElement:
		p.depth++
		// <plist> is depth 1, its <dict> depth 2, the entries depth 3.
		if p.depth == 3 {
			return p.entry(t)
		}
	case xml.EndElement:
		p.depth--
	}
	return nil
}

func (p *plistParser) entry(t xml.StartElement) error {
	name := t.Name.Local
	if name != "key" && name != "string" {
		p.key = ""
		return nil
	}
	var text string
	if err := p.dec.DecodeElement(&text, &t); err != nil {
		return err
	}
	p.depth--
	if name == "key" {
		p.key = text
	} else if p.key != "" {
		p.vars[p.key] = text
		p.key = ""
	}
	return nil
}

// registryEntry gives a value of the registry's CurrentVersion key. With no
// name it gives a display name such as "Windows 11 Pro 23H2 (build 22631)".
// str reads a string value, value a value of any common type.
func registryEntry(name string, str, value func(string) (string, error)) (string, error) {
	if name == "" {
		s, err := windowsDisplayName(str)
		if err != nil {
			return "", err
		}
		return "Operating system: " + s, nil
	}
	val, err := value(name)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Operating system %s: %s", name, val), nil
}

func windowsDisplayName(str func(string) (string, error)) (string, error) {
	product, err := str("ProductName")
	if err != nil {
		return "", fmt.Errorf("ProductName: %w", err)
	}
	build, _ := str("CurrentBuildNumber")
	// Windows 11 still reports "Windows 10" as its ProductName.
	if n, err := strconv.Atoi(build); err == nil && n >= 22000 {
		product = strings.Replace(product, "Windows 10", "Windows 11", 1)
	}
	parts := []string{product}
	if v := windowsRelease(str); v != "" {
		parts = append(parts, v)
	}
	if build != "" {
		parts = append(parts, "(build "+build+")")
	}
	return strings.Join(parts, " "), nil
}

// windowsRelease is the feature update, such as 23H2; older builds only
// have ReleaseId.
func windowsRelease(str func(string) (string, error)) string {
	for _, name := range []string{"DisplayVersion", "ReleaseId"} {
		if v, err := str(name); err == nil && v != "" {
			return v
		}
	}
	return ""
}

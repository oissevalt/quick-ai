//go:build darwin

package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const systemVersionPath = "/System/Library/CoreServices/SystemVersion.plist"

// appendOS reads a key from SystemVersion.plist, case-insensitively. With no
// key it gives the product name and version, such as "macOS 15.1 (24B83)".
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
	lookup := func(name string) (string, string, bool) {
		for k, v := range vars {
			if strings.EqualFold(k, name) {
				return k, v, true
			}
		}
		return "", "", false
	}
	if key == "" {
		_, name, _ := lookup("ProductName")
		_, version, ok := lookup("ProductUserVisibleVersion")
		if !ok {
			_, version, _ = lookup("ProductVersion")
		}
		if name == "" {
			return "", fmt.Errorf("%s has no ProductName", systemVersionPath)
		}
		s := strings.TrimSpace(name + " " + version)
		if _, build, _ := lookup("ProductBuildVersion"); build != "" {
			s += " (" + build + ")"
		}
		return "Operating system: " + s, nil
	}
	k, v, ok := lookup(key)
	if !ok {
		return "", fmt.Errorf("%s has no key %s", systemVersionPath, key)
	}
	return fmt.Sprintf("Operating system %s: %s", k, v), nil
}

// parsePlistStrings collects the <key>/<string> pairs of an XML property
// list's top-level dict; values of other types are ignored.
func parsePlistStrings(r io.Reader) (map[string]string, error) {
	vars := map[string]string{}
	dec := xml.NewDecoder(r)
	depth, key := 0, ""
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return vars, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			// <plist> is depth 1, its <dict> depth 2, the entries depth 3.
			if depth != 3 {
				continue
			}
			var text string
			if t.Name.Local == "key" || t.Name.Local == "string" {
				if err := dec.DecodeElement(&text, &t); err != nil {
					return nil, err
				}
				depth--
			}
			switch {
			case t.Name.Local == "key":
				key = text
			case t.Name.Local == "string" && key != "":
				vars[key] = text
				key = ""
			default:
				key = ""
			}
		case xml.EndElement:
			depth--
		}
	}
}

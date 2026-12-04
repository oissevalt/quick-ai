//go:build windows

package main

import (
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const currentVersionKey = `SOFTWARE\Microsoft\Windows NT\CurrentVersion`

// appendOS reads a value from the registry's CurrentVersion key (value names
// are case-insensitive there). With no key it gives a display name such as
// "Windows 11 Pro 23H2 (build 22631)".
func appendOS(name string) (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, currentVersionKey, registry.QUERY_VALUE)
	if err != nil {
		return "", fmt.Errorf(`HKLM\%s: %w`, currentVersionKey, err)
	}
	defer k.Close()
	if name == "" {
		s, err := windowsDisplayName(k)
		if err != nil {
			return "", err
		}
		return "Operating system: " + s, nil
	}
	val, err := registryValue(k, name)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Operating system %s: %s", name, val), nil
}

func windowsDisplayName(k registry.Key) (string, error) {
	product, _, err := k.GetStringValue("ProductName")
	if err != nil {
		return "", fmt.Errorf("ProductName: %w", err)
	}
	build, _, _ := k.GetStringValue("CurrentBuildNumber")
	// Windows 11 still reports "Windows 10" as its ProductName.
	if n, err := strconv.Atoi(build); err == nil && n >= 22000 {
		product = strings.Replace(product, "Windows 10", "Windows 11", 1)
	}
	parts := []string{product}
	if v, _, err := k.GetStringValue("DisplayVersion"); err == nil && v != "" {
		parts = append(parts, v)
	} else if v, _, err := k.GetStringValue("ReleaseId"); err == nil && v != "" {
		parts = append(parts, v)
	}
	if build != "" {
		parts = append(parts, "(build "+build+")")
	}
	return strings.Join(parts, " "), nil
}

// registryValue formats a value of any common type as a string.
func registryValue(k registry.Key, name string) (string, error) {
	_, typ, err := k.GetValue(name, nil)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	switch typ {
	case registry.SZ, registry.EXPAND_SZ:
		s, _, err := k.GetStringValue(name)
		return s, err
	case registry.MULTI_SZ:
		s, _, err := k.GetStringsValue(name)
		return strings.Join(s, ", "), err
	case registry.DWORD, registry.QWORD:
		n, _, err := k.GetIntegerValue(name)
		return strconv.FormatUint(n, 10), err
	default:
		return "", fmt.Errorf("%s: unsupported registry value type %d", name, typ)
	}
}

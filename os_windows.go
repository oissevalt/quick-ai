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
// are case-insensitive there); see registryEntry.
func appendOS(name string) (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, currentVersionKey, registry.QUERY_VALUE)
	if err != nil {
		return "", fmt.Errorf(`HKLM\%s: %w`, currentVersionKey, err)
	}
	defer k.Close()
	str := func(name string) (string, error) {
		s, _, err := k.GetStringValue(name)
		return s, err
	}
	return registryEntry(name, str, func(name string) (string, error) { return registryValue(k, name) })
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

package main

import (
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const osRelease = `# comment
#COMMENTED=out
NAME="Ubuntu"
VERSION="24.04.1 LTS (Noble Numbat)"
ID=ubuntu
PRETTY_NAME="Ubuntu 24.04.1 LTS"
VERSION_ID='24.04'
quoted="a \"b\" \$c \\d \x"
not a pair
`

func TestParseOSRelease(t *testing.T) {
	vars, err := parseOSRelease(strings.NewReader(osRelease))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"NAME": "Ubuntu", "VERSION": "24.04.1 LTS (Noble Numbat)", "ID": "ubuntu",
		"PRETTY_NAME": "Ubuntu 24.04.1 LTS", "VERSION_ID": "24.04", "QUOTED": `a "b" $c \d \x`,
	}
	if !reflect.DeepEqual(vars, want) {
		t.Errorf("got %v", vars)
	}
}

func TestUnquoteOSRelease(t *testing.T) {
	for in, want := range map[string]string{
		`"x"`:     "x",
		`'a\"b'`:  `a\"b`,
		`"a\`:     `"a\`,
		`"a'`:     `"a'`,
		`plain`:   "plain",
		`x`:       "x",
		`""`:      "",
		`"a\\"`:   `a\`,
		`"tail\"`: `tail\`,
	} {
		if got := unquoteOSRelease(in); got != want {
			t.Errorf("unquoteOSRelease(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestOSReleaseDisplayName(t *testing.T) {
	for _, tc := range []struct {
		vars map[string]string
		want string
	}{
		{map[string]string{"PRETTY_NAME": "Ubuntu 24.04.1 LTS", "VERSION_ID": "24.04"}, "Ubuntu 24.04.1 LTS"},
		{map[string]string{"PRETTY_NAME": "Debian GNU/Linux", "VERSION": "12 (bookworm)", "VERSION_ID": "12"}, "Debian GNU/Linux 12 (bookworm)"},
		{map[string]string{"NAME": "Fedora", "VERSION_ID": "41"}, "Fedora 41"},
		{map[string]string{"PRETTY_NAME": "Arch Linux", "BUILD_ID": "rolling"}, "Arch Linux rolling"},
		{map[string]string{"NAME": "Plain"}, "Plain"},
		{map[string]string{"VERSION": "1"}, ""},
	} {
		if got := osReleaseDisplayName(tc.vars); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.vars, got, tc.want)
		}
	}
}

func TestOSReleaseEntry(t *testing.T) {
	vars := map[string]string{"PRETTY_NAME": "Arch Linux", "ID": "arch"}
	for key, want := range map[string]string{
		"":     "Operating system: Arch Linux",
		"id":   "Operating system ID: arch",
		"nope": "error: /etc/os-release has no key NOPE",
	} {
		got, err := osReleaseEntry("/etc/os-release", vars, key)
		if err != nil {
			got = "error: " + err.Error()
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", key, got, want)
		}
	}
	if _, err := osReleaseEntry("/p", map[string]string{}, ""); errText(err) != "/p has neither PRETTY_NAME nor NAME" {
		t.Errorf("no name: %v", err)
	}
}

func TestReadOSReleaseTakesTheFirstThatExists(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	path := writeFile(t, "os-release", "ID=x\n")
	got, vars, err := readOSRelease([]string{missing, path, writeFile(t, "other", "ID=y\n")})
	if got != path || vars["ID"] != "x" || err != nil {
		t.Errorf("got %q %v %v", got, vars, err)
	}
	if _, _, err := readOSRelease([]string{missing}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("none exist: %v", err)
	}
	if _, _, err := readOSRelease([]string{t.TempDir()}); err == nil {
		t.Error("a directory: no error")
	}
	long := writeFile(t, "long", "ID="+strings.Repeat("x", 70000)+"\n")
	if _, _, err := readOSRelease([]string{long}); !strings.HasPrefix(errText(err), long+": ") {
		t.Errorf("unreadable: %v", err)
	}
}

const systemVersion = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>BuildID</key>
	<integer>5</integer>
	<key>Nested</key>
	<dict><key>Inner</key><string>no</string></dict>
	<key>ProductBuildVersion</key>
	<string>24B83</string>
	<key>ProductName</key>
	<string>macOS</string>
	<string>orphan</string>
	<key>ProductUserVisibleVersion</key>
	<string>15.1</string>
	<key>ProductVersion</key>
	<string>15.1.0</string>
</dict>
</plist>`

func TestParsePlistStrings(t *testing.T) {
	vars, err := parsePlistStrings(strings.NewReader(systemVersion))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"ProductBuildVersion": "24B83", "ProductName": "macOS",
		"ProductUserVisibleVersion": "15.1", "ProductVersion": "15.1.0",
	}
	if !reflect.DeepEqual(vars, want) {
		t.Errorf("got %v", vars)
	}
	if _, err := parsePlistStrings(strings.NewReader("<plist><dict><key>a</dict>")); err == nil {
		t.Error("broken key: no error")
	}
	if _, err := parsePlistStrings(strings.NewReader("<plist><")); err == nil {
		t.Error("broken xml: no error")
	}
}

func TestSystemVersionEntry(t *testing.T) {
	vars := map[string]string{"ProductName": "macOS", "ProductUserVisibleVersion": "15.1", "ProductVersion": "15.1.0", "ProductBuildVersion": "24B83"}
	for key, want := range map[string]string{
		"":               "Operating system: macOS 15.1 (24B83)",
		"productversion": "Operating system ProductVersion: 15.1.0",
		"nope":           "error: /S.plist has no key nope",
	} {
		got, err := systemVersionEntry("/S.plist", vars, key)
		if err != nil {
			got = "error: " + err.Error()
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", key, got, want)
		}
	}
	if got, _ := systemVersionEntry("/S.plist", map[string]string{"ProductName": "macOS", "ProductVersion": "10.9"}, ""); got != "Operating system: macOS 10.9" {
		t.Errorf("old macOS: %q", got)
	}
	if _, err := systemVersionEntry("/S.plist", map[string]string{}, ""); errText(err) != "/S.plist has no ProductName" {
		t.Errorf("no name: %v", err)
	}
}

// fakeRegistry fakes reading string values from the registry.
func fakeRegistry(values map[string]string) func(string) (string, error) {
	return func(name string) (string, error) {
		if v, ok := values[name]; ok {
			return v, nil
		}
		return "", errors.New("not found")
	}
}

func TestWindowsDisplayName(t *testing.T) {
	for _, tc := range []struct {
		values map[string]string
		want   string
	}{
		{map[string]string{"ProductName": "Windows 10 Pro", "CurrentBuildNumber": "22631", "DisplayVersion": "23H2"}, "Windows 11 Pro 23H2 (build 22631)"},
		{map[string]string{"ProductName": "Windows 10 Pro", "CurrentBuildNumber": "19045", "DisplayVersion": "", "ReleaseId": "2009"}, "Windows 10 Pro 2009 (build 19045)"},
		{map[string]string{"ProductName": "Windows 10 Home", "CurrentBuildNumber": "21999"}, "Windows 10 Home (build 21999)"},
		{map[string]string{"ProductName": "Windows 10 Home", "CurrentBuildNumber": "22000"}, "Windows 11 Home (build 22000)"},
		{map[string]string{"ProductName": "Windows Server"}, "Windows Server"},
	} {
		got, err := windowsDisplayName(fakeRegistry(tc.values))
		if got != tc.want || err != nil {
			t.Errorf("%v: got %q, %v; want %q", tc.values, got, err, tc.want)
		}
	}
	if _, err := windowsDisplayName(fakeRegistry(nil)); errText(err) != "ProductName: not found" {
		t.Errorf("no ProductName: %v", err)
	}
}

func TestRegistryEntry(t *testing.T) {
	str := fakeRegistry(map[string]string{"ProductName": "Windows 10 Pro", "CurrentBuildNumber": "22631"})
	value := fakeRegistry(map[string]string{"InstallDate": "1700000000"})
	for name, want := range map[string]string{
		"":            "Operating system: Windows 11 Pro (build 22631)",
		"InstallDate": "Operating system InstallDate: 1700000000",
		"Nope":        "error: not found",
	} {
		got, err := registryEntry(name, str, value)
		if err != nil {
			got = "error: " + err.Error()
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", name, got, want)
		}
	}
	if _, err := registryEntry("", fakeRegistry(nil), value); errText(err) != "ProductName: not found" {
		t.Errorf("no ProductName: %v", err)
	}
}

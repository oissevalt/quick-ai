package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigDir(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	if dir, err := configDir(); dir != "/xdg/quick-ai" || err != nil {
		t.Errorf("xdg: %q, %v", dir, err)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "/home/u")
	if dir, err := configDir(); dir != "/home/u/.config/quick-ai" || err != nil {
		t.Errorf("home: %q, %v", dir, err)
	}
	t.Setenv("HOME", "")
	if _, err := configDir(); err == nil {
		t.Error("no HOME: no error")
	}
}

func TestInstallDefaultNeverOverwrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.toml")
	created, err := installDefault(path, []byte("one"), 0o600)
	if !created || err != nil {
		t.Fatalf("first: %v, %v", created, err)
	}
	created, err = installDefault(path, []byte("two"), 0o600)
	if created || err != nil {
		t.Fatalf("second: %v, %v", created, err)
	}
	if b, _ := os.ReadFile(path); string(b) != "one" {
		t.Errorf("content %q", b)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
}

func TestInstallDefaultErrors(t *testing.T) {
	file := writeFile(t, "file", "")
	if _, err := installDefault(filepath.Join(file, "x", "y"), nil, 0o600); err == nil {
		t.Error("parent is a file: no error")
	}
	dir := t.TempDir()
	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if _, err := installDefault(filepath.Join(dir, "x"), nil, 0o600); err == nil {
		t.Error("read-only dir: no error")
	}
	if _, err := installDefault(filepath.Join(file, "x"), nil, 0o600); err == nil {
		t.Error("stat through a file: no error")
	}
}

func TestSyncFileReplacesOutdatedContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "schema.json")
	for _, data := range []string{"v1", "v1", "v2"} {
		if err := syncFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(path); string(b) != data {
			t.Errorf("content %q, want %q", b, data)
		}
	}
	file := writeFile(t, "file", "")
	if err := syncFile(filepath.Join(file, "x"), nil, 0o644); err == nil {
		t.Error("parent is a file: no error")
	}
}

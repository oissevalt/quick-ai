package main

import (
	"bytes"
	_ "embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed default/config.toml
var defaultConfig []byte

//go:embed default/.env
var defaultEnv []byte

//go:embed default/config.schema.json
var configSchema []byte

// configSchemaName is the file the bundled config's #:schema line points to.
const configSchemaName = "config.schema.json"

// configDir returns $XDG_CONFIG_HOME/quick-ai, falling back to
// ~/.config/quick-ai.
func configDir() (string, error) {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "quick-ai"), nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".config", "quick-ai"), nil
}

// installDefault writes data to path unless a file already exists there.
// It reports whether the file was created.
func installDefault(path string, data []byte, perm fs.FileMode) (bool, error) {
	if _, err := os.Stat(path); err == nil {
		return false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return false, err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return false, err
	}
	return true, f.Close()
}

// syncFile writes data to path unless the file there already holds exactly
// data. Unlike installDefault it replaces outdated content, so it is only for
// files the user is not meant to edit.
func syncFile(path string, data []byte, perm fs.FileMode) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, perm)
}

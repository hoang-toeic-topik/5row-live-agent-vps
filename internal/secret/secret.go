// Package secret stores the agent token and the TTS API key outside
// config.json. On Windows the bytes are encrypted with DPAPI
// (CryptProtectData, current-user scope); elsewhere they are written to a
// 0600 file. Values are never logged.
package secret

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Store keeps named secrets in Dir.
type Store struct{ Dir string }

func (s Store) path(name string) string { return filepath.Join(s.Dir, name+fileSuffix) }

// Get returns the secret or "" when not set.
func (s Store) Get(name string) (string, error) {
	b, err := os.ReadFile(s.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	plain, err := unprotect(b)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(plain)), nil
}

// Set saves the secret; an empty value deletes it.
func (s Store) Set(name, value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		err := os.Remove(s.path(name))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	enc, err := protect([]byte(value))
	if err != nil {
		return err
	}
	tmp := s.path(name) + ".tmp"
	if err := os.WriteFile(tmp, enc, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(name))
}

// Backend names the protection in use (shown in the UI).
func Backend() string { return backendName }

// Mask shows only the last 4 characters.
func Mask(v string) string {
	if v == "" {
		return ""
	}
	if len(v) <= 8 {
		return "••••"
	}
	return "••••" + v[len(v)-4:]
}

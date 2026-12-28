package config

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestGetNeverReturnsNilSlices(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	c := s.Get()
	c.PiperArgs, c.BadWords = nil, nil
	if err := s.Set(c); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(s.Get())
	if strings.Contains(string(b), `"piperArgs":null`) || strings.Contains(string(b), `"badWords":null`) {
		t.Fatalf("nil slice in config JSON: %s", b)
	}
}

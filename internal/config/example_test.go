package config

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"testing"
)

var update = flag.Bool("update", false, "rewrite config.example.json from Default()")

const examplePath = "../../config.example.json"

// TestConfigExample keeps config.example.json (shipped in the release zip)
// equal to Default(): no invented fields, no missing ones.
// Regenerate with: go test ./internal/config -run TestConfigExample -update
func TestConfigExample(t *testing.T) {
	want, err := json.MarshalIndent(Default(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	if *update {
		if err := os.WriteFile(examplePath, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(got))
	dec.DisallowUnknownFields()
	var c Config
	if err := dec.Decode(&c); err != nil {
		t.Fatalf("config.example.json: %v", err)
	}
	if !reflect.DeepEqual(c, Default()) {
		t.Fatalf("config.example.json differs from Default(); run: go test ./internal/config -run TestConfigExample -update")
	}
}

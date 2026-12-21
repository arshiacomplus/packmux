package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arshiacomplus/packmux/internal/config"
	"github.com/arshiacomplus/packmux/internal/detect"
	"gopkg.in/yaml.v3"
)

func TestSanitizeSlug(t *testing.T) {
	cases := map[string]string{
		"hello-tui":   "hello_tui",
		"My Cool App": "my_cool_app",
		"123tool":     "app_123tool",
		"---":         "app",
		"sysdash":     "sysdash",
	}
	for in, want := range cases {
		if got := detect.SanitizeSlug(in); got != want {
			t.Errorf("SanitizeSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRunInit(t *testing.T) {
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	dir := filepath.Join(t.TempDir(), "My-Tool")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	if err := runInit(nil); err != nil {
		t.Fatalf("runInit failed: %v", err)
	}

	data, err := os.ReadFile("packmux.yaml")
	if err != nil {
		t.Fatalf("read packmux.yaml: %v", err)
	}
	if !strings.HasPrefix(string(data), schemaHeader) {
		t.Fatalf("expected schema header at top of packmux.yaml, got:\n%s", data)
	}

	var cfg config.Config
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		t.Fatalf("generated yaml invalid: %v", err)
	}
	if cfg.App.Name != "My-Tool" || cfg.App.ID != "io.packmux.my_tool" || cfg.Runtime.Entry != "./my_tool-arm64" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	if err := runInit(nil); err == nil {
		t.Fatal("expected error when packmux.yaml exists without --force")
	}

	if err := runInit([]string{"--force", "--name", "Custom", "--id", "io.example.custom", "--entry", "./bin/custom"}); err != nil {
		t.Fatalf("runInit --force failed: %v", err)
	}

	data, err = os.ReadFile("packmux.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg = config.Config{}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse overwritten yaml: %v", err)
	}
	if cfg.App.Name != "Custom" || cfg.App.ID != "io.example.custom" || cfg.Runtime.Entry != "./bin/custom" {
		t.Fatalf("unexpected overridden config: %+v", cfg)
	}

	// --dry-run must succeed even when packmux.yaml already exists without --force.
	if err := runInit([]string{"--dry-run", "--json"}); err != nil {
		t.Fatalf("runInit --dry-run --json failed: %v", err)
	}
}

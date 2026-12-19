package config

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	defaultMode   = "bundled"
	defaultArch   = "arm64-v8a"
	defaultBg     = "#1C1B1A"
	defaultFg     = "#ECE6DC"
	defaultAccent = "#D89A7A"
	elfMachineARM = 0x00B7
)

var (
	defaultKeys = []string{"UP", "DOWN", "LEFT", "RIGHT", "ENTER", "ESC", "TAB", "CTRL+C"}
	validKeys   = map[string]bool{
		"UP": true, "DOWN": true, "LEFT": true, "RIGHT": true,
		"ENTER": true, "ESC": true, "TAB": true, "CTRL+C": true,
	}
	pkgNameRe  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
	hexColorRe = regexp.MustCompile(`^#([0-9A-Fa-f]{6}|[0-9A-Fa-f]{8})$`)
)

type AppConfig struct {
	Name    string `yaml:"name"`
	ID      string `yaml:"id"`
	Version string `yaml:"version"`
	Icon    string `yaml:"icon"`
}

type RuntimeConfig struct {
	Mode  string            `yaml:"mode"`
	Arch  string            `yaml:"arch"`
	Entry string            `yaml:"entry"`
	Args  []string          `yaml:"args"`
	Env   map[string]string `yaml:"env"`
}

type UIConfig struct {
	Bg     string   `yaml:"bg"`
	Fg     string   `yaml:"fg"`
	Accent string   `yaml:"accent"`
	Keys   []string `yaml:"keys"`
}

type Config struct {
	App     AppConfig     `yaml:"app"`
	Runtime RuntimeConfig `yaml:"runtime"`
	UI      UIConfig      `yaml:"ui"`
}

type packJSON struct {
	Name string            `json:"name"`
	Args []string          `json:"args"`
	Env  map[string]string `json:"env"`
	UI   packUIJSON        `json:"ui"`
}

type packUIJSON struct {
	Bg     string   `json:"bg"`
	Fg     string   `json:"fg"`
	Accent string   `json:"accent"`
	Keys   []string `json:"keys"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}

	var cfg Config
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}

	applyDefaults(&cfg)

	baseDir := filepath.Dir(path)
	if cfg.Runtime.Entry != "" && !filepath.IsAbs(cfg.Runtime.Entry) {
		cfg.Runtime.Entry = filepath.Join(baseDir, cfg.Runtime.Entry)
	}
	if cfg.App.Icon != "" && !filepath.IsAbs(cfg.App.Icon) {
		cfg.App.Icon = filepath.Join(baseDir, cfg.App.Icon)
	}

	if err := validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func applyDefaults(cfg *Config) {
	if cfg.Runtime.Mode == "" {
		cfg.Runtime.Mode = defaultMode
	}
	if cfg.Runtime.Arch == "" {
		cfg.Runtime.Arch = defaultArch
	}
	if cfg.Runtime.Args == nil {
		cfg.Runtime.Args = []string{}
	}
	if cfg.Runtime.Env == nil {
		cfg.Runtime.Env = map[string]string{"TERM": "xterm-256color"}
	} else if _, ok := cfg.Runtime.Env["TERM"]; !ok {
		cfg.Runtime.Env["TERM"] = "xterm-256color"
	}
	if cfg.UI.Bg == "" {
		cfg.UI.Bg = defaultBg
	}
	if cfg.UI.Fg == "" {
		cfg.UI.Fg = defaultFg
	}
	if cfg.UI.Accent == "" {
		cfg.UI.Accent = defaultAccent
	}
	if len(cfg.UI.Keys) == 0 {
		cfg.UI.Keys = append([]string(nil), defaultKeys...)
	}
}

func validate(cfg *Config) error {
	if strings.TrimSpace(cfg.App.Name) == "" {
		return errors.New("config: app.name is required")
	}
	if !pkgNameRe.MatchString(cfg.App.ID) {
		return fmt.Errorf("config: invalid app.id %q (expected reverse-DNS package name)", cfg.App.ID)
	}
	if strings.TrimSpace(cfg.App.Version) == "" {
		return errors.New("config: app.version is required")
	}
	if cfg.Runtime.Mode != "bundled" {
		return fmt.Errorf("config: unsupported runtime.mode %q (only 'bundled' is supported)", cfg.Runtime.Mode)
	}
	if cfg.Runtime.Arch != "arm64-v8a" {
		return fmt.Errorf("config: unsupported runtime.arch %q (only 'arm64-v8a' is supported)", cfg.Runtime.Arch)
	}
	if strings.TrimSpace(cfg.Runtime.Entry) == "" {
		return errors.New("config: runtime.entry is required")
	}
	if err := checkAArch64ELF(cfg.Runtime.Entry); err != nil {
		return err
	}
	if cfg.App.Icon != "" {
		info, err := os.Stat(cfg.App.Icon)
		if err != nil {
			return fmt.Errorf("config: app.icon %s: %w", cfg.App.Icon, err)
		}
		if info.IsDir() {
			return fmt.Errorf("config: app.icon %s is a directory", cfg.App.Icon)
		}
	}
	for name, hex := range map[string]string{"ui.bg": cfg.UI.Bg, "ui.fg": cfg.UI.Fg, "ui.accent": cfg.UI.Accent} {
		if !hexColorRe.MatchString(hex) {
			return fmt.Errorf("config: invalid hex color for %s: %q", name, hex)
		}
	}
	for _, key := range cfg.UI.Keys {
		if !validKeys[key] {
			return fmt.Errorf("config: unsupported ui.keys entry %q", key)
		}
	}
	return nil
}

func checkAArch64ELF(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("config: runtime.entry %s: %w", path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("config: runtime.entry %s is a directory", path)
	}

	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open runtime.entry %s: %w", path, err)
	}
	defer f.Close()

	var hdr [20]byte
	n, err := f.Read(hdr[:])
	if err != nil || n < len(hdr) {
		return fmt.Errorf("config: runtime.entry %s is too small to be an ELF binary", path)
	}
	if string(hdr[0:4]) != "\x7fELF" {
		return fmt.Errorf("config: runtime.entry %s is not an ELF binary", path)
	}
	if hdr[4] != 2 || hdr[5] != 1 {
		return fmt.Errorf("config: runtime.entry %s must be 64-bit little-endian ELF", path)
	}
	if machine := binary.LittleEndian.Uint16(hdr[18:20]); machine != elfMachineARM {
		return fmt.Errorf("config: runtime.entry %s has ELF machine 0x%x, expected 0x%x (aarch64)", path, machine, elfMachineARM)
	}
	return nil
}

func (c *Config) PackJSON() ([]byte, error) {
	payload := packJSON{
		Name: c.App.Name,
		Args: c.Runtime.Args,
		Env:  c.Runtime.Env,
		UI: packUIJSON{
			Bg:     c.UI.Bg,
			Fg:     c.UI.Fg,
			Accent: c.UI.Accent,
			Keys:   c.UI.Keys,
		},
	}
	return json.MarshalIndent(payload, "", "  ")
}

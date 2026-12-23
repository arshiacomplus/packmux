package config

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	DefaultAlpineMirror       = "https://dl-cdn.alpinelinux.org/alpine"
	DefaultAlpineRootfsFile   = "alpine-minirootfs-3.21.10-aarch64.tar.gz"
	DefaultAlpineRootfsURL    = DefaultAlpineMirror + "/v3.21/releases/aarch64/" + DefaultAlpineRootfsFile
	DefaultAlpineRootfsSHA256 = "fc957a820e80660eec7c1dde2b619385f153f1c04d0eb537449eb6b6c24ba107"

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
		"CTRL": true, "ALT": true, "HOME": true, "END": true,
		"PGUP": true, "PGDN": true, "PASTE": true,
	}
	pkgNameRe  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
	apkPkgRe   = regexp.MustCompile(`^[A-Za-z0-9_.+~-]+$`)
	hexColorRe = regexp.MustCompile(`^#([0-9A-Fa-f]{6}|[0-9A-Fa-f]{8})$`)
)

type AppConfig struct {
	Name        string `yaml:"name"`
	ID          string `yaml:"id"`
	Version     string `yaml:"version"`
	VersionCode int    `yaml:"version_code,omitempty"`
	Icon        string `yaml:"icon"`
}

func (a AppConfig) EffectiveVersionCode() int {
	if a.VersionCode > 0 {
		return a.VersionCode
	}
	v := strings.TrimLeft(strings.TrimSpace(a.Version), "vV")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return 1
	}
	var nums [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 1
		}
		nums[i] = n
	}
	code := nums[0]*10000 + nums[1]*100 + nums[2]
	if code <= 0 {
		return 1
	}
	return code
}

type FileSpec struct {
	Src  string `yaml:"src"`
	Dest string `yaml:"dest,omitempty"`
}

type AlpineConfig struct {
	Mirror       string   `yaml:"mirror,omitempty" json:"mirror,omitempty"`
	RootfsURL    string   `yaml:"rootfs_url,omitempty" json:"rootfs_url"`
	RootfsSHA256 string   `yaml:"rootfs_sha256,omitempty" json:"rootfs_sha256,omitempty"`
	Packages     []string `yaml:"packages,omitempty" json:"packages,omitempty"`
	Setup        []string `yaml:"setup,omitempty" json:"setup,omitempty"`
	Cmd          []string `yaml:"cmd,omitempty" json:"cmd"`
}

type RuntimeConfig struct {
	Mode      string            `yaml:"mode"`
	Arch      string            `yaml:"arch"`
	Entry     string            `yaml:"entry,omitempty"`
	Args      []string          `yaml:"args"`
	Env       map[string]string `yaml:"env"`
	Network   *bool             `yaml:"network,omitempty"`
	ShareText bool              `yaml:"share_text,omitempty"`
	Files     []FileSpec        `yaml:"files,omitempty"`
	Libs      []string          `yaml:"libs,omitempty"`
	Alpine    *AlpineConfig     `yaml:"alpine,omitempty"`
}

func (r RuntimeConfig) NeedsInternet() bool {
	return r.Mode == "alpine" || (r.Network != nil && *r.Network)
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
	Name       string            `json:"name"`
	Mode       string            `json:"mode"`
	Args       []string          `json:"args"`
	Env        map[string]string `json:"env"`
	BundleHash string            `json:"bundle_hash,omitempty"`
	Alpine     *AlpineConfig     `json:"alpine,omitempty"`
	UI         packUIJSON        `json:"ui"`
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
	for i := range cfg.Runtime.Files {
		spec := &cfg.Runtime.Files[i]
		if spec.Dest == "" && spec.Src != "" {
			spec.Dest = filepath.Base(spec.Src)
		}
		if spec.Src != "" && !filepath.IsAbs(spec.Src) {
			spec.Src = filepath.Join(baseDir, spec.Src)
		}
	}
	for i, lib := range cfg.Runtime.Libs {
		if lib != "" && !filepath.IsAbs(lib) {
			cfg.Runtime.Libs[i] = filepath.Join(baseDir, lib)
		}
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
	if cfg.Runtime.Mode == "alpine" && cfg.Runtime.Alpine != nil {
		if cfg.Runtime.Alpine.Mirror == "" {
			cfg.Runtime.Alpine.Mirror = DefaultAlpineMirror
		} else {
			cfg.Runtime.Alpine.Mirror = strings.TrimRight(cfg.Runtime.Alpine.Mirror, "/")
		}
		if cfg.Runtime.Alpine.RootfsURL == "" {
			cfg.Runtime.Alpine.RootfsURL = cfg.Runtime.Alpine.Mirror + "/v3.21/releases/aarch64/" + DefaultAlpineRootfsFile
			if cfg.Runtime.Alpine.RootfsSHA256 == "" {
				cfg.Runtime.Alpine.RootfsSHA256 = DefaultAlpineRootfsSHA256
			}
		}
	}
	if cfg.Runtime.Network == nil {
		needNet := cfg.Runtime.Mode == "alpine"
		cfg.Runtime.Network = &needNet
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
	if cfg.App.VersionCode < 0 {
		return errors.New("config: app.version_code must be >= 1")
	}
	if cfg.Runtime.Arch != "arm64-v8a" {
		return fmt.Errorf("config: unsupported runtime.arch %q (only 'arm64-v8a' is supported)", cfg.Runtime.Arch)
	}

	switch cfg.Runtime.Mode {
	case "bundled":
		if cfg.Runtime.Alpine != nil {
			return errors.New("config: runtime.alpine is only valid when runtime.mode is 'alpine'")
		}
		if strings.TrimSpace(cfg.Runtime.Entry) == "" {
			return errors.New("config: runtime.entry is required for bundled mode")
		}
		if err := checkAArch64ELF("runtime.entry", cfg.Runtime.Entry); err != nil {
			return err
		}
	case "alpine":
		if strings.TrimSpace(cfg.Runtime.Entry) != "" {
			return errors.New("config: runtime.entry must not be set when runtime.mode is 'alpine' (use runtime.alpine.cmd)")
		}
		if err := validateAlpine(cfg.Runtime.Alpine); err != nil {
			return err
		}
	default:
		return fmt.Errorf("config: unsupported runtime.mode %q (expected 'bundled' or 'alpine')", cfg.Runtime.Mode)
	}

	for i := range cfg.Runtime.Files {
		if err := validateFileSpec(&cfg.Runtime.Files[i]); err != nil {
			return err
		}
	}
	for _, lib := range cfg.Runtime.Libs {
		if err := validateLib(lib); err != nil {
			return err
		}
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

func validateAlpine(a *AlpineConfig) error {
	if a == nil {
		return errors.New("config: runtime.alpine is required when runtime.mode is 'alpine'")
	}
	if len(a.Cmd) == 0 {
		return errors.New("config: runtime.alpine.cmd is required when runtime.mode is 'alpine'")
	}
	for _, arg := range a.Cmd {
		if arg == "" {
			return errors.New("config: runtime.alpine.cmd entries must not be empty")
		}
	}
	if !strings.HasPrefix(a.Mirror, "https://") && !strings.HasPrefix(a.Mirror, "http://") {
		return fmt.Errorf("config: invalid runtime.alpine.mirror %q (expected http:// or https://)", a.Mirror)
	}
	if !strings.HasPrefix(a.RootfsURL, "https://") && !strings.HasPrefix(a.RootfsURL, "http://") {
		return fmt.Errorf("config: invalid runtime.alpine.rootfs_url %q (expected http:// or https://)", a.RootfsURL)
	}
	if a.RootfsSHA256 != "" {
		sum := strings.ToLower(a.RootfsSHA256)
		if len(sum) != 64 {
			return fmt.Errorf("config: invalid runtime.alpine.rootfs_sha256 %q (expected 64 hex chars)", a.RootfsSHA256)
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return fmt.Errorf("config: invalid runtime.alpine.rootfs_sha256 %q", a.RootfsSHA256)
		}
		a.RootfsSHA256 = sum
	}
	for _, pkg := range a.Packages {
		if !apkPkgRe.MatchString(pkg) {
			return fmt.Errorf("config: invalid runtime.alpine.packages entry %q", pkg)
		}
	}
	return nil
}

func validateFileSpec(spec *FileSpec) error {
	if strings.TrimSpace(spec.Src) == "" {
		return errors.New("config: runtime.files[].src is required")
	}
	if _, err := os.Stat(spec.Src); err != nil {
		return fmt.Errorf("config: runtime.files src %s: %w", spec.Src, err)
	}
	if strings.TrimSpace(spec.Dest) == "" {
		return fmt.Errorf("config: runtime.files dest for %s must not be empty", spec.Src)
	}
	if filepath.IsAbs(spec.Dest) || strings.HasPrefix(spec.Dest, "/") || strings.HasPrefix(spec.Dest, `\`) {
		return fmt.Errorf("config: runtime.files dest %q must be a relative path", spec.Dest)
	}
	normalized := filepath.ToSlash(spec.Dest)
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return fmt.Errorf("config: runtime.files dest %q must not contain '..'", spec.Dest)
		}
	}
	cleaned := path.Clean(normalized)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return fmt.Errorf("config: runtime.files dest %q must be a clean relative path", spec.Dest)
	}
	spec.Dest = cleaned
	return nil
}

func validateLib(libPath string) error {
	if strings.TrimSpace(libPath) == "" {
		return errors.New("config: runtime.libs entry must not be empty")
	}
	base := filepath.Base(libPath)
	// Android PackageManager only extracts native libraries named lib*.so.
	if !strings.HasPrefix(base, "lib") || !strings.HasSuffix(base, ".so") || len(base) <= len("lib.so") {
		return fmt.Errorf("config: runtime.libs %q must match lib*.so", base)
	}
	return checkAArch64ELF("runtime.libs", libPath)
}

func checkAArch64ELF(field, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("config: %s %s: %w", field, path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("config: %s %s is a directory", field, path)
	}

	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s %s: %w", field, path, err)
	}
	defer f.Close()

	var hdr [20]byte
	n, err := f.Read(hdr[:])
	if err != nil || n < len(hdr) {
		return fmt.Errorf("config: %s %s is too small to be an ELF binary", field, path)
	}
	if string(hdr[0:4]) != "\x7fELF" {
		return fmt.Errorf("config: %s %s is not an ELF binary", field, path)
	}
	if hdr[4] != 2 || hdr[5] != 1 {
		return fmt.Errorf("config: %s %s must be 64-bit little-endian ELF", field, path)
	}
	if machine := binary.LittleEndian.Uint16(hdr[18:20]); machine != elfMachineARM {
		return fmt.Errorf("config: %s %s has ELF machine 0x%x, expected 0x%x (aarch64)", field, path, machine, elfMachineARM)
	}
	return nil
}

func (c *Config) PackJSON(bundleHash string) ([]byte, error) {
	payload := packJSON{
		Name:       c.App.Name,
		Mode:       c.Runtime.Mode,
		Args:       c.Runtime.Args,
		Env:        c.Runtime.Env,
		BundleHash: bundleHash,
		Alpine:     c.Runtime.Alpine,
		UI: packUIJSON{
			Bg:     c.UI.Bg,
			Fg:     c.UI.Fg,
			Accent: c.UI.Accent,
			Keys:   c.UI.Keys,
		},
	}
	return json.MarshalIndent(payload, "", "  ")
}

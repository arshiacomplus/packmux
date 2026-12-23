package config

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeELF(t *testing.T, path string, eType, machine uint16) {
	t.Helper()
	var hdr [64]byte
	copy(hdr[0:4], "\x7fELF")
	hdr[4] = 2 // ELFCLASS64
	hdr[5] = 1 // ELFDATA2LSB
	hdr[6] = 1 // EV_CURRENT
	binary.LittleEndian.PutUint16(hdr[16:18], eType)
	binary.LittleEndian.PutUint16(hdr[18:20], machine)
	if err := os.WriteFile(path, hdr[:], 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeFilesValidation(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "app-arm64")
	writeFakeELF(t, entry, 2, elfMachineARM)

	filePath := filepath.Join(dir, "motd.txt")
	if err := os.WriteFile(filePath, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	writeCfg := func(filesYAML string) string {
		p := filepath.Join(dir, "packmux.yaml")
		content := "app:\n  name: Test\n  id: io.packmux.test\n  version: 0.2.0\nruntime:\n  entry: ./app-arm64\n  files:\n" + filesYAML
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("valid file default dest and dir", func(t *testing.T) {
		p := writeCfg("    - src: ./motd.txt\n    - src: ./data\n      dest: cfg/data\n")
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Runtime.Files[0].Dest != "motd.txt" {
			t.Fatalf("got default dest %q, want motd.txt", cfg.Runtime.Files[0].Dest)
		}
		if cfg.Runtime.Files[1].Dest != "cfg/data" {
			t.Fatalf("got dest %q, want cfg/data", cfg.Runtime.Files[1].Dest)
		}
	})

	for _, bad := range []string{"../escape", "a/../../b", "/abs/path", "."} {
		t.Run("reject dest "+bad, func(t *testing.T) {
			p := writeCfg("    - src: ./motd.txt\n      dest: " + bad + "\n")
			if _, err := Load(p); err == nil {
				t.Fatalf("expected error for dest %q", bad)
			}
		})
	}

	t.Run("reject missing src", func(t *testing.T) {
		p := writeCfg("    - src: ./missing.txt\n")
		if _, err := Load(p); err == nil {
			t.Fatal("expected error for missing src")
		}
	})
}

func TestRuntimeLibsValidation(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "app-arm64")
	writeFakeELF(t, entry, 2, elfMachineARM)

	soDyn := filepath.Join(dir, "libfoo.so")
	writeFakeELF(t, soDyn, 3, elfMachineARM) // ET_DYN

	soExec := filepath.Join(dir, "libbar.so")
	writeFakeELF(t, soExec, 2, elfMachineARM) // ET_EXEC

	badName := filepath.Join(dir, "foo.so")
	writeFakeELF(t, badName, 3, elfMachineARM)

	badArch := filepath.Join(dir, "libx86.so")
	writeFakeELF(t, badArch, 3, 0x003E)

	writeCfg := func(libsYAML string) string {
		p := filepath.Join(dir, "packmux.yaml")
		content := "app:\n  name: Test\n  id: io.packmux.test\n  version: 0.2.0\nruntime:\n  entry: ./app-arm64\n  libs:\n" + libsYAML
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("accept ET_DYN and ET_EXEC aarch64 lib*.so", func(t *testing.T) {
		p := writeCfg("    - ./libfoo.so\n    - ./libbar.so\n")
		if _, err := Load(p); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("reject non-lib*.so filename", func(t *testing.T) {
		p := writeCfg("    - ./foo.so\n")
		_, err := Load(p)
		if err == nil || !strings.Contains(err.Error(), "lib*.so") {
			t.Fatalf("expected lib*.so error, got %v", err)
		}
	})

	t.Run("reject non-aarch64 ELF", func(t *testing.T) {
		p := writeCfg("    - ./libx86.so\n")
		if _, err := Load(p); err == nil {
			t.Fatal("expected error for non-aarch64 lib")
		}
	})
}

func TestPackJSONBundleHash(t *testing.T) {
	cfg := &Config{
		App:     AppConfig{Name: "Test", ID: "io.packmux.test", Version: "0.2.0"},
		Runtime: RuntimeConfig{Args: []string{"-v"}, Env: map[string]string{"TERM": "xterm-256color"}},
		UI:      UIConfig{Bg: defaultBg, Fg: defaultFg, Accent: defaultAccent, Keys: defaultKeys},
	}

	empty, err := cfg.PackJSON("")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(empty), "bundle_hash") {
		t.Fatalf("expected bundle_hash omitted when empty, got %s", empty)
	}

	withHash, err := cfg.PackJSON("abc123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(withHash), `"bundle_hash": "abc123"`) {
		t.Fatalf("expected bundle_hash in output, got %s", withHash)
	}
}

func TestAlpineConfigValidation(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "app-arm64")
	writeFakeELF(t, entry, 2, elfMachineARM)

	writeCfg := func(body string) string {
		p := filepath.Join(dir, "packmux.yaml")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("valid alpine defaults rootfs", func(t *testing.T) {
		p := writeCfg("app:\n  name: Py\n  id: io.packmux.py\n  version: 0.3.0\nruntime:\n  mode: alpine\n  alpine:\n    packages: [python3]\n    cmd: [python3, /app/main.py]\n")
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Runtime.Alpine.RootfsURL != DefaultAlpineRootfsURL {
			t.Fatalf("got rootfs_url %q, want default", cfg.Runtime.Alpine.RootfsURL)
		}
		if cfg.Runtime.Alpine.RootfsSHA256 != DefaultAlpineRootfsSHA256 {
			t.Fatalf("got rootfs_sha256 %q, want default", cfg.Runtime.Alpine.RootfsSHA256)
		}
	})

	t.Run("reject entry with alpine mode", func(t *testing.T) {
		p := writeCfg("app:\n  name: Py\n  id: io.packmux.py\n  version: 0.3.0\nruntime:\n  mode: alpine\n  entry: ./app-arm64\n  alpine:\n    cmd: [python3]\n")
		if _, err := Load(p); err == nil {
			t.Fatal("expected error when both mode=alpine and entry are set")
		}
	})

	t.Run("reject empty cmd", func(t *testing.T) {
		p := writeCfg("app:\n  name: Py\n  id: io.packmux.py\n  version: 0.3.0\nruntime:\n  mode: alpine\n  alpine:\n    packages: [python3]\n")
		if _, err := Load(p); err == nil {
			t.Fatal("expected error for missing alpine.cmd")
		}
	})

	t.Run("reject alpine block in bundled mode", func(t *testing.T) {
		p := writeCfg("app:\n  name: Py\n  id: io.packmux.py\n  version: 0.3.0\nruntime:\n  mode: bundled\n  entry: ./app-arm64\n  alpine:\n    cmd: [python3]\n")
		if _, err := Load(p); err == nil {
			t.Fatal("expected error for alpine block in bundled mode")
		}
	})

	t.Run("reject unsafe package name", func(t *testing.T) {
		p := writeCfg("app:\n  name: Py\n  id: io.packmux.py\n  version: 0.3.0\nruntime:\n  mode: alpine\n  alpine:\n    packages: [\"python3;id\"]\n    cmd: [python3]\n")
		if _, err := Load(p); err == nil {
			t.Fatal("expected error for unsafe package name")
		}
	})

	t.Run("custom alpine mirror derives rootfs_url", func(t *testing.T) {
		p := writeCfg("app:\n  name: Py\n  id: io.packmux.py\n  version: 0.5.0\nruntime:\n  mode: alpine\n  alpine:\n    mirror: https://mirrors.edge.kernel.org/alpine/\n    cmd: [python3]\n")
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Runtime.Alpine.Mirror != "https://mirrors.edge.kernel.org/alpine" {
			t.Fatalf("expected trimmed mirror, got %q", cfg.Runtime.Alpine.Mirror)
		}
		wantURL := "https://mirrors.edge.kernel.org/alpine/v3.21/releases/aarch64/" + DefaultAlpineRootfsFile
		if cfg.Runtime.Alpine.RootfsURL != wantURL {
			t.Fatalf("got rootfs_url %q, want %q", cfg.Runtime.Alpine.RootfsURL, wantURL)
		}
	})

	t.Run("reject invalid alpine mirror scheme", func(t *testing.T) {
		p := writeCfg("app:\n  name: Py\n  id: io.packmux.py\n  version: 0.5.0\nruntime:\n  mode: alpine\n  alpine:\n    mirror: ftp://example.com/alpine\n    cmd: [python3]\n")
		if _, err := Load(p); err == nil {
			t.Fatal("expected error for non-http(s) mirror")
		}
	})
}

func TestVersionCodeAndNetwork(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "app-arm64")
	writeFakeELF(t, entry, 2, elfMachineARM)

	p := filepath.Join(dir, "packmux.yaml")
	if err := os.WriteFile(p, []byte("app:\n  name: App\n  id: io.packmux.app\n  version: v1.2.3-beta\nruntime:\n  entry: ./app-arm64\n  network: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := cfg.App.EffectiveVersionCode(); got != 10203 {
		t.Fatalf("EffectiveVersionCode() = %d, want 10203", got)
	}
	if !cfg.Runtime.NeedsInternet() {
		t.Fatal("expected NeedsInternet() true when runtime.network is true")
	}

	if err := os.WriteFile(p, []byte("app:\n  name: App\n  id: io.packmux.app\n  version: rolling\n  version_code: 42\nruntime:\n  entry: ./app-arm64\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := cfg.App.EffectiveVersionCode(); got != 42 {
		t.Fatalf("EffectiveVersionCode() = %d, want 42", got)
	}
	if cfg.Runtime.NeedsInternet() {
		t.Fatal("expected NeedsInternet() false by default in bundled mode")
	}

	if err := os.WriteFile(p, []byte("app:\n  name: App\n  id: io.packmux.app\n  version: 0.1.0\n  version_code: -1\nruntime:\n  entry: ./app-arm64\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("expected error for negative version_code")
	}
}

func TestShareTextAndExtraKeys(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "app-arm64")
	writeFakeELF(t, entry, 2, elfMachineARM)

	p := filepath.Join(dir, "packmux.yaml")
	body := `app:
  name: Share
  id: io.packmux.share
  version: 0.6.0
runtime:
  entry: ./app-arm64
  share_text: true
ui:
  keys: [CTRL, ALT, HOME, END, PGUP, PGDN, PASTE, ESC, TAB, ENTER, UP, DOWN, LEFT, RIGHT, CTRL+C]
`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.Runtime.ShareText {
		t.Fatal("expected runtime.share_text true")
	}
	if len(cfg.UI.Keys) != 15 {
		t.Fatalf("got %d keys, want 15", len(cfg.UI.Keys))
	}

	if err := os.WriteFile(p, []byte("app:\n  name: Share\n  id: io.packmux.share\n  version: 0.6.0\nruntime:\n  entry: ./app-arm64\nui:\n  keys: [BOGUS]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("expected error for unsupported key")
	}
}

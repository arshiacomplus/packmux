package builder

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arshiacomplus/packmux/internal/axml"
	"github.com/arshiacomplus/packmux/internal/config"
	"github.com/arshiacomplus/packmux/internal/template"
)

func TestCollectBundleAndDeterministicHash(t *testing.T) {
	srcDir := t.TempDir()
	fileA := filepath.Join(srcDir, "a.txt")
	subDir := filepath.Join(srcDir, "nested")
	fileB := filepath.Join(subDir, "b.txt")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileA, []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("beta"), 0o644); err != nil {
		t.Fatal(err)
	}

	e1, h1, err := collectBundleEntries([]config.FileSpec{
		{Src: fileA, Dest: "a.txt"},
		{Src: subDir, Dest: "nested"},
	})
	if err != nil {
		t.Fatalf("collectBundleEntries 1: %v", err)
	}
	// Reversed order must produce the exact same hash.
	_, h2, err := collectBundleEntries([]config.FileSpec{
		{Src: subDir, Dest: "nested"},
		{Src: fileA, Dest: "a.txt"},
	})
	if err != nil {
		t.Fatalf("collectBundleEntries 2: %v", err)
	}
	if len(e1) != 2 || len(h1) != 64 || h1 != h2 {
		t.Fatalf("expected 2 entries and identical 64-char hashes, got %d, %q, %q", len(e1), h1, h2)
	}

	if err := os.WriteFile(fileB, []byte("gamma"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, h3, err := collectBundleEntries([]config.FileSpec{
		{Src: fileA, Dest: "a.txt"},
		{Src: subDir, Dest: "nested"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if h3 == h1 {
		t.Fatal("expected hash to change when bundle file contents change")
	}
}

func TestCollectLibsCollisions(t *testing.T) {
	srcDir := t.TempDir()

	makeFile := func(dir, name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("so"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	for _, reserved := range []string{"libpackmux_entry.so", "libtermux.so"} {
		lib := makeFile(srcDir, reserved)
		_, err := collectLibEntries([]string{lib}, "arm64-v8a", false)
		if err == nil || !strings.Contains(err.Error(), "collides") {
			t.Fatalf("expected collision error for %s, got %v", reserved, err)
		}
	}
	for _, reserved := range template.ProotLibNames {
		lib := makeFile(srcDir, reserved)
		_, err := collectLibEntries([]string{lib}, "arm64-v8a", true)
		if err == nil || !strings.Contains(err.Error(), "collides") {
			t.Fatalf("expected alpine collision error for %s, got %v", reserved, err)
		}
	}

	dirA := t.TempDir()
	dirB := t.TempDir()
	_, err := collectLibEntries([]string{makeFile(dirA, "libdup.so"), makeFile(dirB, "libdup.so")}, "arm64-v8a", false)
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate error, got %v", err)
	}

	okLib := makeFile(srcDir, "libok.so")
	entries, err := collectLibEntries([]string{okLib}, "arm64-v8a", false)
	if err != nil {
		t.Fatalf("unexpected error for libok.so: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "lib/arm64-v8a/libok.so" || entries[0].Align != 4096 || !entries[0].Store {
		t.Fatalf("unexpected lib entry: %#v", entries)
	}
}

func TestCollectBundleSkipsJunk(t *testing.T) {
	src := t.TempDir()
	mustWrite := func(rel string) {
		p := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("app.py")
	mustWrite("sub/mod.py")
	mustWrite("sub/__pycache__/mod.cpython-312.pyc")
	mustWrite("sub/.git/config")
	mustWrite(".venv/bin/python")
	mustWrite("venv/lib/x.py")
	mustWrite("sub/.DS_Store")
	mustWrite("loose.pyc")

	entries, _, err := collectBundleEntries([]config.FileSpec{{Src: src, Dest: "src"}})
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]bool, len(entries))
	for _, e := range entries {
		got[e.Name] = true
	}
	if len(got) != 2 || !got["assets/bundle/src/app.py"] || !got["assets/bundle/src/sub/mod.py"] {
		t.Fatalf("unexpected bundle entries: %#v", got)
	}
}

func TestAssembleUnsignedEndToEnd(t *testing.T) {
	tplAPK := filepath.Join("..", "..", "..", "template-app", "app", "build", "outputs", "apk", "release", "app-release-unsigned.apk")
	if _, err := os.Stat(tplAPK); err != nil {
		t.Skipf("template APK not available: %v", err)
	}

	dir := t.TempDir()
	entryBin := filepath.Join(dir, "app-arm64")
	if err := os.WriteFile(entryBin, []byte("\x7fELFfake"), 0o755); err != nil {
		t.Fatal(err)
	}
	motd := filepath.Join(dir, "motd.txt")
	if err := os.WriteFile(motd, []byte("hello pure go"), 0o644); err != nil {
		t.Fatal(err)
	}

	netTrue := true
	cfg := &config.Config{
		App: config.AppConfig{Name: "PureGo", ID: "io.packmux.purego", Version: "0.7.0", VersionCode: 700},
		Runtime: config.RuntimeConfig{
			Mode:      "bundled",
			Arch:      "arm64-v8a",
			Entry:     entryBin,
			Args:      []string{},
			Env:       map[string]string{"TERM": "xterm-256color"},
			Network:   &netTrue,
			ShareText: true,
			Files:     []config.FileSpec{{Src: motd, Dest: "motd.txt"}},
		},
		UI: config.UIConfig{Bg: "#1C1B1A", Fg: "#ECE6DC", Accent: "#D89A7A", Keys: []string{"UP", "ENTER"}},
	}

	outAPK := filepath.Join(dir, "out.apk")
	if err := AssembleUnsigned(cfg, tplAPK, outAPK, ""); err != nil {
		t.Fatalf("AssembleUnsigned: %v", err)
	}

	zr, err := zip.OpenReader(outAPK)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()

	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	for _, want := range []string{"AndroidManifest.xml", "assets/packmux.json", "assets/bundle/motd.txt", "lib/arm64-v8a/libpackmux_entry.so", "lib/arm64-v8a/libtermux.so"} {
		if _, ok := files[want]; !ok {
			t.Fatalf("missing %s in assembled APK", want)
		}
	}
	for _, lib := range []string{"lib/arm64-v8a/libpackmux_entry.so", "lib/arm64-v8a/libtermux.so"} {
		off, err := files[lib].DataOffset()
		if err != nil {
			t.Fatal(err)
		}
		if files[lib].Method != zip.Store || off%4096 != 0 {
			t.Fatalf("expected %s stored and 4096-aligned, got method=%d off=%d", lib, files[lib].Method, off)
		}
	}

	rc, err := files["AndroidManifest.xml"].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	buf, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := axml.Parse(buf); err != nil {
		t.Fatalf("patched AndroidManifest.xml failed axml.Parse: %v", err)
	}
}

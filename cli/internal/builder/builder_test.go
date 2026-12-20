package builder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arshiacomplus/packmux/internal/config"
)

func TestCopyBundleAndDeterministicHash(t *testing.T) {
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

	b1 := filepath.Join(t.TempDir(), "bundle")
	b2 := filepath.Join(t.TempDir(), "bundle")
	if err := copyBundleFiles([]config.FileSpec{
		{Src: fileA, Dest: "a.txt"},
		{Src: subDir, Dest: "nested"},
	}, b1); err != nil {
		t.Fatalf("copyBundleFiles b1: %v", err)
	}
	// Reversed order must produce the exact same hash.
	if err := copyBundleFiles([]config.FileSpec{
		{Src: subDir, Dest: "nested"},
		{Src: fileA, Dest: "a.txt"},
	}, b2); err != nil {
		t.Fatalf("copyBundleFiles b2: %v", err)
	}

	h1, err := hashDir(b1)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := hashDir(b2)
	if err != nil {
		t.Fatal(err)
	}
	if len(h1) != 64 || h1 != h2 {
		t.Fatalf("expected identical 64-char hashes, got %q and %q", h1, h2)
	}

	if err := os.WriteFile(filepath.Join(b2, "nested", "b.txt"), []byte("gamma"), 0o644); err != nil {
		t.Fatal(err)
	}
	h3, err := hashDir(b2)
	if err != nil {
		t.Fatal(err)
	}
	if h3 == h1 {
		t.Fatal("expected hash to change when bundle file contents change")
	}
}

func TestCopyLibsCollisions(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	makeFile := func(dir, name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("so"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	for _, reserved := range []string{"libpackmux_entry.so", "libtermux.so"} {
		lib := makeFile(srcDir, reserved)
		err := copyLibs([]string{lib}, dstDir)
		if err == nil || !strings.Contains(err.Error(), "collides") {
			t.Fatalf("expected collision error for %s, got %v", reserved, err)
		}
	}

	dirA := t.TempDir()
	dirB := t.TempDir()
	err := copyLibs([]string{makeFile(dirA, "libdup.so"), makeFile(dirB, "libdup.so")}, dstDir)
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate error, got %v", err)
	}

	okLib := makeFile(srcDir, "libok.so")
	if err := copyLibs([]string{okLib}, dstDir); err != nil {
		t.Fatalf("unexpected error for libok.so: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "libok.so")); err != nil {
		t.Fatalf("expected libok.so to be copied: %v", err)
	}
}

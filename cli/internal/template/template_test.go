package template

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLookupChecksum(t *testing.T) {
	sum := strings.Repeat("a", 64)
	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{"plain", sum + "  packmux-template.apk\n", sum, false},
		{"binary marker", strings.ToUpper(sum) + " *packmux-template.apk\n", sum, false},
		{"missing", sum + "  other-file\n", "", true},
		{"bad length", "abcd  packmux-template.apk\n", "", true},
		{"bad hex", strings.Repeat("z", 64) + "  packmux-template.apk\n", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := LookupChecksum(tc.input, assetName)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDownloadAndVerifySuccess(t *testing.T) {
	payload := []byte("fake-apk-bytes")
	digest := sha256.Sum256(payload)
	sums := hex.EncodeToString(digest[:]) + "  " + assetName + "\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + checksumsName:
			_, _ = w.Write([]byte(sums))
		case "/" + assetName:
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	dst := filepath.Join(dir, "cache", assetName)
	if err := downloadAndVerify(srv.URL, dst); err != nil {
		t.Fatalf("downloadAndVerify failed: %v", err)
	}

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read cached file: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("got %q, want %q", got, payload)
	}

	entries, err := os.ReadDir(filepath.Dir(dst))
	if err != nil {
		t.Fatalf("read cache dir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != assetName {
		t.Fatalf("unexpected files left in cache dir: %v", entries)
	}
}

func TestDownloadAndVerifyMismatch(t *testing.T) {
	wrongSum := strings.Repeat("0", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + checksumsName:
			_, _ = w.Write([]byte(wrongSum + "  " + assetName + "\n"))
		case "/" + assetName:
			_, _ = w.Write([]byte("corrupted"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	dst := filepath.Join(dir, assetName)
	err := downloadAndVerify(srv.URL, dst)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error, got %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read temp dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no files after failed download, found %v", entries)
	}
}

func TestResolveEnvOverride(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "tpl.apk")
	if err := os.WriteFile(fake, []byte("apk"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PACKMUX_TEMPLATE", fake)
	got, err := Resolve("v0.1.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != fake {
		t.Fatalf("got %q, want %q", got, fake)
	}

	t.Setenv("PACKMUX_TEMPLATE", filepath.Join(dir, "missing.apk"))
	if _, err := Resolve("v0.1.0"); err == nil {
		t.Fatal("expected error for missing PACKMUX_TEMPLATE")
	}
}

func makeProotTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for name, content := range files {
		hdr := &tar.Header{
			Name:     name,
			Mode:     0o755,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDownloadAndExtractProotSuccess(t *testing.T) {
	files := map[string]string{
		"libproot.so":         "proot-bin",
		"libproot_loader.so":  "loader-bin",
		"libtalloc.so":        "talloc-bin",
		"libandroid-shmem.so": "shmem-bin",
	}
	archive := makeProotTarGz(t, files)
	digest := sha256.Sum256(archive)
	archiveName := "packmux-proot-arm64-v8a.tar.gz"
	sums := hex.EncodeToString(digest[:]) + "  " + archiveName + "\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + checksumsName:
			_, _ = w.Write([]byte(sums))
		case "/" + archiveName:
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	parent := t.TempDir()
	dstDir := filepath.Join(parent, "proot-arm64-v8a")
	if err := downloadAndExtractProot(srv.URL, archiveName, dstDir); err != nil {
		t.Fatalf("downloadAndExtractProot failed: %v", err)
	}

	for name, want := range files {
		p := filepath.Join(dstDir, name)
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if string(got) != want {
			t.Fatalf("%s: got %q, want %q", name, got, want)
		}
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("%s: expected executable mode, got %o", name, info.Mode().Perm())
		}
	}

	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "proot-arm64-v8a" {
		t.Fatalf("unexpected entries left in cache parent: %v", entries)
	}
}

func TestDownloadAndExtractProotMismatch(t *testing.T) {
	archiveName := "packmux-proot-arm64-v8a.tar.gz"
	wrongSum := strings.Repeat("0", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + checksumsName:
			_, _ = w.Write([]byte(wrongSum + "  " + archiveName + "\n"))
		case "/" + archiveName:
			_, _ = w.Write([]byte("corrupted"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	parent := t.TempDir()
	dstDir := filepath.Join(parent, "proot-arm64-v8a")
	err := downloadAndExtractProot(srv.URL, archiveName, dstDir)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error, got %v", err)
	}

	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty parent dir after mismatch, found %v", entries)
	}
}

func TestProotCacheDirVersioned(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	p1, err := ProotCacheDir("arm64-v8a", "v0.5.0")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := ProotCacheDir("arm64-v8a", "v0.5.1")
	if err != nil {
		t.Fatal(err)
	}
	pDev, err := ProotCacheDir("arm64-v8a", "dev")
	if err != nil {
		t.Fatal(err)
	}
	if p1 == p2 || !strings.Contains(p1, "v0.5.0") || !strings.Contains(pDev, "latest") {
		t.Fatalf("unexpected proot cache dirs: v0.5.0=%q v0.5.1=%q dev=%q", p1, p2, pDev)
	}
}

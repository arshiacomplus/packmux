package template

import (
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

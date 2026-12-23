package apkzip

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRepackageAlignmentAndSignatureSkip(t *testing.T) {
	dir := t.TempDir()
	tpl := filepath.Join(dir, "template.apk")
	out := filepath.Join(dir, "out.apk")

	f, err := os.Create(tpl)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	add := func(name string, body []byte, method uint16) {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	add("META-INF/MANIFEST.MF", []byte("old"), zip.Deflate)
	add("META-INF/CERT.SF", []byte("old"), zip.Deflate)
	add("META-INF/CERT.RSA", []byte("old"), zip.Deflate)
	add("META-INF/com/android/build/gradle/app-metadata.properties", []byte("keep"), zip.Deflate)
	add("AndroidManifest.xml", []byte("old-manifest"), zip.Deflate)
	add("resources.arsc", bytes.Repeat([]byte("R"), 37), zip.Store)
	add("lib/arm64-v8a/libtermux.so", bytes.Repeat([]byte("T"), 123), zip.Deflate)
	add("classes.dex", bytes.Repeat([]byte("D"), 500), zip.Deflate)
	add("res/drawable/icon.png", []byte("old-png"), zip.Store)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	err = Repackage(tpl, out, map[string][]byte{
		"AndroidManifest.xml":  []byte("new-manifest"),
		"assets/packmux.json":  []byte(`{"name":"test"}`),
		"res/drawable/icon.png": []byte("new-png"),
	}, []Entry{
		{Name: "lib/arm64-v8a/libpackmux_entry.so", Data: bytes.Repeat([]byte("E"), 64), Store: true, Align: 4096},
		{Name: "assets/bundle/motd.txt", Data: []byte("hello")},
	})
	if err != nil {
		t.Fatalf("Repackage: %v", err)
	}

	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()

	seen := map[string]*zip.File{}
	for _, entry := range zr.File {
		seen[entry.Name] = entry
	}
	for _, skipped := range []string{"META-INF/MANIFEST.MF", "META-INF/CERT.SF", "META-INF/CERT.RSA"} {
		if _, ok := seen[skipped]; ok {
			t.Fatalf("expected %s to be skipped", skipped)
		}
	}
	if _, ok := seen["META-INF/com/android/build/gradle/app-metadata.properties"]; !ok {
		t.Fatal("expected gradle metadata property to be preserved")
	}

	checkAligned := func(name string, align int64) {
		ef, ok := seen[name]
		if !ok {
			t.Fatalf("missing %s", name)
		}
		if ef.Method != zip.Store {
			t.Fatalf("expected %s stored, got method %d", name, ef.Method)
		}
		off, err := ef.DataOffset()
		if err != nil {
			t.Fatalf("DataOffset %s: %v", name, err)
		}
		if off%align != 0 {
			t.Fatalf("%s data offset %d not aligned to %d bytes", name, off, align)
		}
	}
	checkAligned("resources.arsc", 4)
	checkAligned("res/drawable/icon.png", 4)
	checkAligned("lib/arm64-v8a/libtermux.so", 4096)
	checkAligned("lib/arm64-v8a/libpackmux_entry.so", 4096)

	if _, ok := seen["assets/packmux.json"]; !ok {
		t.Fatal("missing assets/packmux.json")
	}
	if _, ok := seen["assets/bundle/motd.txt"]; !ok {
		t.Fatal("missing assets/bundle/motd.txt")
	}
}

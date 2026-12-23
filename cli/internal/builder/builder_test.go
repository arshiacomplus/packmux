package builder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arshiacomplus/packmux/internal/config"
	"github.com/arshiacomplus/packmux/internal/template"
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
		err := copyLibs([]string{lib}, dstDir, false)
		if err == nil || !strings.Contains(err.Error(), "collides") {
			t.Fatalf("expected collision error for %s, got %v", reserved, err)
		}
	}
	for _, reserved := range template.ProotLibNames {
		lib := makeFile(srcDir, reserved)
		err := copyLibs([]string{lib}, dstDir, true)
		if err == nil || !strings.Contains(err.Error(), "collides") {
			t.Fatalf("expected alpine collision error for %s, got %v", reserved, err)
		}
	}

	dirA := t.TempDir()
	dirB := t.TempDir()
	err := copyLibs([]string{makeFile(dirA, "libdup.so"), makeFile(dirB, "libdup.so")}, dstDir, false)
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate error, got %v", err)
	}

	okLib := makeFile(srcDir, "libok.so")
	if err := copyLibs([]string{okLib}, dstDir, false); err != nil {
		t.Fatalf("unexpected error for libok.so: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "libok.so")); err != nil {
		t.Fatalf("expected libok.so to be copied: %v", err)
	}
}

func TestPatchAlpineManifestAndApktoolYML(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "AndroidManifest.xml")
	manifest := `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="dev.packmux">
    <application android:label="Packmux">
        <activity android:name="dev.packmux.MainActivity"/>
    </application>
</manifest>`
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	ymlPath := filepath.Join(dir, "apktool.yml")
	yml := "sdkInfo:\n  minSdkVersion: 26\n  targetSdkVersion: 33\nversionInfo:\n  versionCode: 1\n  versionName: 0.1.0\n"
	if err := os.WriteFile(ymlPath, []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}

	bundledCfg := &config.Config{
		App:     config.AppConfig{Name: "Bundled", ID: "io.packmux.bundled", Version: "0.2.0"},
		Runtime: config.RuntimeConfig{Mode: "bundled"},
	}
	if err := patchApktoolYML(ymlPath, bundledCfg); err != nil {
		t.Fatal(err)
	}
	gotBundled, _ := os.ReadFile(ymlPath)
	if !strings.Contains(string(gotBundled), "targetSdkVersion: 33") || !strings.Contains(string(gotBundled), "versionCode: 200") {
		t.Fatalf("expected bundled targetSdkVersion 33 and versionCode 200, got:\n%s", gotBundled)
	}

	netTrue := true
	bundledNetCfg := &config.Config{
		App:     config.AppConfig{Name: "BundledNet", ID: "io.packmux.net", Version: "1.0.0", VersionCode: 7},
		Runtime: config.RuntimeConfig{Mode: "bundled", Network: &netTrue},
	}
	netManifest := filepath.Join(dir, "NetManifest.xml")
	if err := os.WriteFile(netManifest, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := patchManifest(netManifest, bundledNetCfg); err != nil {
		t.Fatal(err)
	}
	gotNetManifest, _ := os.ReadFile(netManifest)
	if !strings.Contains(string(gotNetManifest), internetPermission) {
		t.Fatalf("expected INTERNET permission when runtime.network=true, got:\n%s", gotNetManifest)
	}

	alpineCfg := &config.Config{
		App:     config.AppConfig{Name: "Py TUI", ID: "io.packmux.pytui", Version: "0.3.0", VersionCode: 305},
		Runtime: config.RuntimeConfig{Mode: "alpine"},
	}
	if err := patchManifest(manifestPath, alpineCfg); err != nil {
		t.Fatal(err)
	}
	if err := patchApktoolYML(ymlPath, alpineCfg); err != nil {
		t.Fatal(err)
	}

	gotManifest, _ := os.ReadFile(manifestPath)
	if !strings.Contains(string(gotManifest), internetPermission) {
		t.Fatalf("expected INTERNET permission in alpine manifest, got:\n%s", gotManifest)
	}
	gotAlpine, _ := os.ReadFile(ymlPath)
	if !strings.Contains(string(gotAlpine), "targetSdkVersion: '28'") || !strings.Contains(string(gotAlpine), "versionCode: 305") {
		t.Fatalf("expected targetSdkVersion '28' and versionCode 305 in alpine apktool.yml, got:\n%s", gotAlpine)
	}
}

func TestCopyDirSkipsJunk(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "bundle")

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

	if err := copyDir(src, dst); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"app.py", "sub/mod.py"} {
		if _, err := os.Stat(filepath.Join(dst, want)); err != nil {
			t.Fatalf("expected %s to be copied: %v", want, err)
		}
	}
	for _, unwanted := range []string{"sub/__pycache__", "sub/.git", ".venv", "venv", "sub/.DS_Store", "loose.pyc"} {
		if _, err := os.Stat(filepath.Join(dst, unwanted)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be skipped", unwanted)
		}
	}
}

func TestPatchManifestShareText(t *testing.T) {
	dir := t.TempDir()
	selfClosing := `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="dev.packmux">
    <application android:label="Packmux">
        <activity android:name="dev.packmux.MainActivity"/>
    </application>
</manifest>`
	openTag := `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="dev.packmux">
    <application android:label="Packmux">
        <activity android:name="dev.packmux.MainActivity" android:exported="true">
            <intent-filter>
                <action android:name="android.intent.action.MAIN"/>
                <category android:name="android.intent.category.LAUNCHER"/>
            </intent-filter>
        </activity>
    </application>
</manifest>`

	cfg := &config.Config{
		App:     config.AppConfig{Name: "Share", ID: "io.packmux.share", Version: "0.6.0"},
		Runtime: config.RuntimeConfig{Mode: "bundled", ShareText: true},
	}

	for name, body := range map[string]string{"self-closing": selfClosing, "open": openTag} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(dir, name+".xml")
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := patchManifest(p, cfg); err != nil {
				t.Fatalf("patchManifest: %v", err)
			}
			got, _ := os.ReadFile(p)
			s := string(got)
			for _, want := range []string{
				`android.intent.action.SEND`,
				`android.intent.category.DEFAULT`,
				`android:mimeType="text/plain"`,
				`</activity>`,
			} {
				if !strings.Contains(s, want) {
					t.Fatalf("expected %q in patched manifest:\n%s", want, s)
				}
			}
		})
	}

	noShare := filepath.Join(dir, "noshare.xml")
	if err := os.WriteFile(noShare, []byte(openTag), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgOff := &config.Config{
		App:     config.AppConfig{Name: "Share", ID: "io.packmux.share", Version: "0.6.0"},
		Runtime: config.RuntimeConfig{Mode: "bundled", ShareText: false},
	}
	if err := patchManifest(noShare, cfgOff); err != nil {
		t.Fatal(err)
	}
	gotOff, _ := os.ReadFile(noShare)
	if strings.Contains(string(gotOff), "android.intent.action.SEND") {
		t.Fatalf("did not expect ACTION_SEND when share_text is false:\n%s", gotOff)
	}
}

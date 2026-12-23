package axml

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func loadTemplateManifest(t *testing.T) ([]byte, string) {
	t.Helper()
	apkPath := filepath.Join("..", "..", "..", "template-app", "app", "build", "outputs", "apk", "release", "app-release-unsigned.apk")
	zr, err := zip.OpenReader(apkPath)
	if err != nil {
		t.Skipf("template APK not available at %s: %v", apkPath, err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == "AndroidManifest.xml" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer rc.Close()
			data, err := io.ReadAll(rc)
			if err != nil {
				t.Fatal(err)
			}
			return data, apkPath
		}
	}
	t.Fatalf("AndroidManifest.xml missing in %s", apkPath)
	return nil, ""
}

func TestRoundTripTemplateManifest(t *testing.T) {
	raw, _ := loadTemplateManifest(t)
	doc, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	out := doc.Bytes()
	reparsed, err := Parse(out)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	if len(reparsed.strings) != len(doc.strings) {
		t.Fatalf("string count mismatch: %d vs %d", len(reparsed.strings), len(doc.strings))
	}
	if len(reparsed.resMap) != len(doc.resMap) {
		t.Fatalf("resMap count mismatch: %d vs %d", len(reparsed.resMap), len(doc.resMap))
	}
	if !bytes.Equal(out, reparsed.Bytes()) {
		t.Fatal("serialized output not idempotent across second round-trip")
	}
}

func TestPatchTemplateManifestAlpineAndShare(t *testing.T) {
	raw, tplAPK := loadTemplateManifest(t)
	doc, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	err = doc.PatchManifest(ManifestPatch{
		PackageID:   "io.packmux.axmltest",
		VersionCode: 605,
		VersionName: "0.6.5",
		Label:       "AXML Test 🚀",
		TargetSDK:   28,
		Internet:    true,
		ShareText:   true,
		Activity:    "dev.packmux.MainActivity",
	})
	if err != nil {
		t.Fatalf("PatchManifest: %v", err)
	}

	patched := doc.Bytes()
	reparsed, err := Parse(patched)
	if err != nil {
		t.Fatalf("re-Parse patched: %v", err)
	}

	mIdx := reparsed.findElementIndex("manifest")
	if mIdx < 0 {
		t.Fatal("missing manifest")
	}
	m := &reparsed.chunks[mIdx]
	if pos := reparsed.findAttr(m, "", "package", 0); pos < 0 || reparsed.StringAt(m.attrs[pos].Data) != "io.packmux.axmltest" {
		t.Fatalf("package not patched properly")
	}
	if pos := reparsed.findAttr(m, AndroidNS, "versionCode", ResIDVersionCode); pos < 0 || m.attrs[pos].Data != 605 {
		t.Fatalf("versionCode not patched properly")
	}
	if pos := reparsed.findAttr(m, AndroidNS, "versionName", ResIDVersionName); pos < 0 || reparsed.StringAt(m.attrs[pos].Data) != "0.6.5" {
		t.Fatalf("versionName not patched properly")
	}
	if !reparsed.hasUsesPermission("android.permission.INTERNET") {
		t.Fatal("expected INTERNET permission")
	}
	if !reparsed.hasAction("android.intent.action.SEND") {
		t.Fatal("expected ACTION_SEND")
	}

	appIdx := reparsed.findElementIndex("application")
	app := &reparsed.chunks[appIdx]
	if pos := reparsed.findAttr(app, AndroidNS, "label", ResIDLabel); pos < 0 || reparsed.StringAt(app.attrs[pos].Data) != "AXML Test 🚀" {
		t.Fatalf("label not patched properly")
	}

	usesIdx := reparsed.findElementIndex("uses-sdk")
	uses := &reparsed.chunks[usesIdx]
	if pos := reparsed.findAttr(uses, AndroidNS, "targetSdkVersion", ResIDTargetSDKVersion); pos < 0 || uses.attrs[pos].Data != 28 {
		t.Fatalf("targetSdkVersion not patched to 28")
	}

	aapt := findAAPT()
	if aapt == "" {
		return
	}

	tmpAPK := filepath.Join(t.TempDir(), "patched.apk")
	if err := replaceManifestInZip(tplAPK, tmpAPK, patched); err != nil {
		t.Fatal(err)
	}
	xmlOut, err := exec.Command(aapt, "dump", "xmltree", tmpAPK, "AndroidManifest.xml").CombinedOutput()
	if err != nil {
		t.Fatalf("aapt xmltree failed: %v\n%s", err, xmlOut)
	}
	s := string(xmlOut)
	for _, want := range []string{
		`package="io.packmux.axmltest"`,
		`android:versionCode(0x0101021b)=(type 0x10)0x25d`,
		`android:versionName(0x0101021c)="0.6.5"`,
		`android:label(0x01010001)="AXML Test 🚀"`,
		`android:targetSdkVersion(0x01010270)=(type 0x10)0x1c`,
		`android.permission.INTERNET`,
		`android.intent.action.SEND`,
		`android.intent.category.DEFAULT`,
		`android:mimeType(0x01010026)="text/plain"`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("expected %q in aapt xmltree output:\n%s", want, s)
		}
	}

	badgOut, err := exec.Command(aapt, "dump", "badging", tmpAPK).CombinedOutput()
	if err != nil {
		t.Fatalf("aapt badging failed: %v\n%s", err, badgOut)
	}
	bs := string(badgOut)
	if !strings.Contains(bs, "name='io.packmux.axmltest' versionCode='605' versionName='0.6.5'") {
		t.Fatalf("unexpected badging package line:\n%s", bs)
	}
	if !strings.Contains(bs, "targetSdkVersion:'28'") {
		t.Fatalf("expected targetSdkVersion:'28' in badging:\n%s", bs)
	}
}

func TestUTF16StringPoolRoundTrip(t *testing.T) {
	doc := &Document{
		utf8:    false,
		flags:   0,
		strings: []string{"manifest", "package", "dev.packmux"},
	}
	doc.chunks = []chunk{
		{typ: resXMLStartElement, headerSize: 16, comment: noIndex, ns: noIndex, name: 0, attrs: []Attr{
			{NS: noIndex, Name: 1, RawValue: 2, DataType: TypeString, Data: 2},
		}},
		{typ: resXMLEndElement, headerSize: 16, comment: noIndex, ns: noIndex, name: 0},
	}
	raw := doc.Bytes()
	parsed, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse UTF-16: %v", err)
	}
	if parsed.utf8 {
		t.Fatal("expected UTF-16 flag preserved")
	}
	if err := parsed.PatchManifest(ManifestPatch{PackageID: "io.packmux.u16"}); err == nil {
		t.Fatal("expected missing <application> error")
	}
	if parsed.StringAt(2) != "io.packmux.u16" && parsed.StringAt(uint32(len(parsed.strings)-1)) != "io.packmux.u16" {
		t.Fatalf("expected updated package string in pool: %#v", parsed.strings)
	}
}

func findAAPT() string {
	if p, err := exec.LookPath("aapt"); err == nil {
		return p
	}
	if sdk := os.Getenv("ANDROID_HOME"); sdk != "" {
		matches, _ := filepath.Glob(filepath.Join(sdk, "build-tools", "*", "aapt"))
		if len(matches) > 0 {
			return matches[len(matches)-1]
		}
	}
	if _, err := os.Stat("/opt/android-sdk/build-tools/33.0.2/aapt"); err == nil {
		return "/opt/android-sdk/build-tools/33.0.2/aapt"
	}
	return ""
}

func replaceManifestInZip(src, dst string, manifest []byte) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	for _, f := range zr.File {
		if f.Name == "AndroidManifest.xml" {
			w, err := zw.Create(f.Name)
			if err != nil {
				out.Close()
				return err
			}
			if _, err := w.Write(manifest); err != nil {
				out.Close()
				return err
			}
			continue
		}
		if err := zw.Copy(f); err != nil {
			out.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

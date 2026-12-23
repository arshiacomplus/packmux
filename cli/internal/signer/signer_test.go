package signer

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveKeystoreFlagPrecedenceAndEnv(t *testing.T) {
	dir := t.TempDir()
	envKS := filepath.Join(dir, "env.keystore")
	flagKS := filepath.Join(dir, "flag.keystore")
	if err := os.WriteFile(envKS, []byte("env"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(flagKS, []byte("flag"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PACKMUX_KEYSTORE", envKS)
	t.Setenv("PACKMUX_KEYSTORE_B64", "")
	t.Setenv("PACKMUX_KEYSTORE_PASS", "envpass")
	t.Setenv("PACKMUX_KEY_ALIAS", "envalias")
	t.Setenv("PACKMUX_KEY_PASS", "envkeypass")

	ks, err := ResolveKeystore(Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ks.IsDebug || ks.Path != envKS || ks.Pass != "envpass" || ks.Alias != "envalias" || ks.KeyPass != "envkeypass" {
		t.Fatalf("unexpected env keystore resolution: %+v", ks)
	}

	ks, err = ResolveKeystore(Options{Keystore: flagKS, Pass: "flagpass", Alias: "flagalias", KeyPass: "flagkeypass"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ks.IsDebug || ks.Path != flagKS || ks.Pass != "flagpass" || ks.Alias != "flagalias" || ks.KeyPass != "flagkeypass" {
		t.Fatalf("flags must override env: %+v", ks)
	}
}

func TestResolveKeystoreBase64DecodeAndCleanup(t *testing.T) {
	raw := []byte("fake-pkcs12-bytes")
	encoded := base64.StdEncoding.EncodeToString(raw)

	t.Setenv("PACKMUX_KEYSTORE", "")
	t.Setenv("PACKMUX_KEYSTORE_B64", encoded[:8]+"\n"+encoded[8:])
	t.Setenv("PACKMUX_KEYSTORE_PASS", "secretpass")
	t.Setenv("PACKMUX_KEY_ALIAS", "")
	t.Setenv("PACKMUX_KEY_PASS", "")

	ks, err := ResolveKeystore(Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ks.IsDebug || ks.Alias != "packmux" || ks.KeyPass != "secretpass" || ks.TempFile == "" {
		t.Fatalf("unexpected b64 keystore resolution: %+v", ks)
	}

	info, err := os.Stat(ks.TempFile)
	if err != nil {
		t.Fatalf("temp keystore missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms, got %o", info.Mode().Perm())
	}
	got, err := os.ReadFile(ks.TempFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(raw) {
		t.Fatalf("got %q, want %q", got, raw)
	}

	ks.Cleanup()
	if _, err := os.Stat(ks.TempFile); !os.IsNotExist(err) {
		t.Fatalf("expected temp keystore to be removed after Cleanup(), err=%v", err)
	}
}

func TestRandomPassword(t *testing.T) {
	p1, err := RandomPassword(24)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := RandomPassword(24)
	if err != nil {
		t.Fatal(err)
	}
	if len(p1) != 24 || len(p2) != 24 || p1 == p2 {
		t.Fatalf("unexpected passwords: %q, %q", p1, p2)
	}
}

func TestResolveKeystoreRefusesParamsWithoutKeystore(t *testing.T) {
	cases := []struct {
		name string
		opts Options
		env  map[string]string
	}{
		{"flag ks-pass", Options{Pass: "secret"}, nil},
		{"flag ks-alias", Options{Alias: "myalias"}, nil},
		{"flag ks-key-pass", Options{KeyPass: "keysec"}, nil},
		{"env PACKMUX_KEYSTORE_PASS", Options{}, map[string]string{"PACKMUX_KEYSTORE_PASS": "secret"}},
		{"env PACKMUX_KEY_ALIAS", Options{}, map[string]string{"PACKMUX_KEY_ALIAS": "myalias"}},
		{"env PACKMUX_KEY_PASS", Options{}, map[string]string{"PACKMUX_KEY_PASS": "keysec"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{"PACKMUX_KEYSTORE", "PACKMUX_KEYSTORE_B64", "PACKMUX_KEYSTORE_PASS", "PACKMUX_KEY_ALIAS", "PACKMUX_KEY_PASS"} {
				t.Setenv(k, "")
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if _, err := ResolveKeystore(tc.opts); err == nil {
				t.Fatal("expected error when signing parameters are set without a keystore")
			}
		})
	}
}

func TestPureGoDebugAndPEMSigning(t *testing.T) {
	tplAPK := filepath.Join("..", "..", "..", "template-app", "app", "build", "outputs", "apk", "release", "app-release-unsigned.apk")
	if _, err := os.Stat(tplAPK); err != nil {
		t.Skipf("template APK not available: %v", err)
	}

	origPATH := os.Getenv("PATH")
	apksignerPath, _ := FindBuildTool("apksigner")
	verify := func(apk string) {
		t.Helper()
		if apksignerPath == "" {
			return
		}
		cmd := exec.Command(apksignerPath, "verify", "--verbose", "--print-certs", apk)
		cmd.Env = append(os.Environ(), "PATH="+origPATH)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("apksigner verify failed: %v\n%s", err, out)
		}
		if !strings.Contains(string(out), "Verified using v2 scheme (APK Signature Scheme v2): true") {
			t.Fatalf("expected v2 verified true, got:\n%s", out)
		}
	}

	dir := t.TempDir()
	for _, k := range []string{"PACKMUX_KEYSTORE", "PACKMUX_KEYSTORE_B64", "PACKMUX_KEYSTORE_PASS", "PACKMUX_KEY_ALIAS", "PACKMUX_KEY_PASS", "ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		t.Setenv(k, "")
	}
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("PATH", "")

	// Pure-Go auto-generated debug.pem signing with zero external tools.
	debugOut := filepath.Join(dir, "debug-signed.apk")
	if err := SignAPK(tplAPK, debugOut, Options{}); err != nil {
		t.Fatalf("SignAPK debug: %v", err)
	}
	debugKeyPath := filepath.Join(dir, "cache", "packmux", "debug.pem")
	info, err := os.Stat(debugKeyPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected debug.pem with 0600 perms, got info=%v err=%v", info, err)
	}
	verify(debugOut)

	// Pure-Go ECDSA PEM release signing (file and base64 env without password).
	pemPath := filepath.Join(dir, "release.pem")
	if err := GeneratePEM(pemPath, "CN=Packmux Release,O=Packmux,C=US", "ecdsa", false); err != nil {
		t.Fatalf("GeneratePEM: %v", err)
	}
	pemOut := filepath.Join(dir, "pem-signed.apk")
	if err := SignAPK(tplAPK, pemOut, Options{Keystore: pemPath}); err != nil {
		t.Fatalf("SignAPK pem file: %v", err)
	}
	verify(pemOut)

	pemRaw, err := os.ReadFile(pemPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PACKMUX_KEYSTORE_B64", base64.StdEncoding.EncodeToString(pemRaw))
	b64Out := filepath.Join(dir, "b64-signed.apk")
	if err := SignAPK(tplAPK, b64Out, Options{}); err != nil {
		t.Fatalf("SignAPK pem b64: %v", err)
	}
	verify(b64Out)
}

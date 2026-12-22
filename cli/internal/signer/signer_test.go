package signer

import (
	"encoding/base64"
	"os"
	"path/filepath"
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

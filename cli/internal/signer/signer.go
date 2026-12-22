package signer

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	defaultDebugAlias   = "androiddebugkey"
	defaultDebugPass    = "android"
	defaultReleaseAlias = "packmux"
	passwordAlphabet    = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
)

type Options struct {
	Keystore string
	Pass     string
	Alias    string
	KeyPass  string
}

type ResolvedKeystore struct {
	Path     string
	Pass     string
	Alias    string
	KeyPass  string
	IsDebug  bool
	TempFile string
}

func (k *ResolvedKeystore) Cleanup() {
	if k.TempFile != "" {
		_ = os.Remove(k.TempFile)
	}
}

func AlignAndSign(unsignedAPK, outputAPK string, opts Options) error {
	zipalign, err := FindBuildTool("zipalign")
	if err != nil {
		return err
	}
	apksigner, err := FindBuildTool("apksigner")
	if err != nil {
		return err
	}

	alignedAPK := filepath.Join(filepath.Dir(unsignedAPK), "aligned.apk")
	if err := runCmd(zipalign, "-p", "-f", "4", unsignedAPK, alignedAPK); err != nil {
		return fmt.Errorf("zipalign failed: %w", err)
	}

	ks, err := ResolveKeystore(opts)
	if err != nil {
		return err
	}
	defer ks.Cleanup()

	if ks.IsDebug {
		fmt.Fprintln(os.Stderr, "signing with local debug keystore (set --keystore or PACKMUX_KEYSTORE_B64 for release builds)")
	} else {
		fmt.Fprintf(os.Stderr, "signing with release keystore (alias: %s)\n", ks.Alias)
	}

	if err := os.MkdirAll(filepath.Dir(outputAPK), 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}

	err = runCmdEnv(
		[]string{
			"PACKMUX_INTERNAL_KS_PASS=" + ks.Pass,
			"PACKMUX_INTERNAL_KEY_PASS=" + ks.KeyPass,
		},
		apksigner, "sign",
		"--ks", ks.Path,
		"--ks-pass", "env:PACKMUX_INTERNAL_KS_PASS",
		"--ks-key-alias", ks.Alias,
		"--key-pass", "env:PACKMUX_INTERNAL_KEY_PASS",
		"--out", outputAPK,
		alignedAPK,
	)
	if err != nil {
		return fmt.Errorf("apksigner failed: %w", err)
	}
	return nil
}

func ResolveKeystore(opts Options) (*ResolvedKeystore, error) {
	ksPath := opts.Keystore
	if ksPath == "" {
		ksPath = os.Getenv("PACKMUX_KEYSTORE")
	}
	ksB64 := ""
	if ksPath == "" {
		ksB64 = os.Getenv("PACKMUX_KEYSTORE_B64")
	}

	ksPass := opts.Pass
	if ksPass == "" {
		ksPass = os.Getenv("PACKMUX_KEYSTORE_PASS")
	}
	ksAlias := opts.Alias
	if ksAlias == "" {
		ksAlias = os.Getenv("PACKMUX_KEY_ALIAS")
	}
	keyPass := opts.KeyPass
	if keyPass == "" {
		keyPass = os.Getenv("PACKMUX_KEY_PASS")
	}

	if ksPath != "" {
		if ksPass == "" {
			return nil, errors.New("custom keystore requires --ks-pass or PACKMUX_KEYSTORE_PASS")
		}
		if ksAlias == "" {
			ksAlias = defaultReleaseAlias
		}
		if keyPass == "" {
			keyPass = ksPass
		}
		info, err := os.Stat(ksPath)
		if err != nil {
			return nil, fmt.Errorf("keystore %s: %w", ksPath, err)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("keystore %s is a directory", ksPath)
		}
		return &ResolvedKeystore{
			Path:    ksPath,
			Pass:    ksPass,
			Alias:   ksAlias,
			KeyPass: keyPass,
			IsDebug: false,
		}, nil
	}

	if strings.TrimSpace(ksB64) != "" {
		if ksPass == "" {
			return nil, errors.New("PACKMUX_KEYSTORE_B64 requires --ks-pass or PACKMUX_KEYSTORE_PASS")
		}
		if ksAlias == "" {
			ksAlias = defaultReleaseAlias
		}
		if keyPass == "" {
			keyPass = ksPass
		}
		cleaned := strings.NewReplacer("\n", "", "\r", "", " ", "", "\t", "").Replace(ksB64)
		raw, err := base64.StdEncoding.DecodeString(cleaned)
		if err != nil {
			return nil, fmt.Errorf("decode PACKMUX_KEYSTORE_B64: %w", err)
		}
		tmp, err := os.CreateTemp("", "packmux-ks-*.keystore")
		if err != nil {
			return nil, fmt.Errorf("create temp keystore: %w", err)
		}
		tmpPath := tmp.Name()
		if err := os.Chmod(tmpPath, 0o600); err != nil {
			tmp.Close()
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("chmod temp keystore: %w", err)
		}
		if _, err := tmp.Write(raw); err != nil {
			tmp.Close()
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("write temp keystore: %w", err)
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("close temp keystore: %w", err)
		}
		return &ResolvedKeystore{
			Path:     tmpPath,
			Pass:     ksPass,
			Alias:    ksAlias,
			KeyPass:  keyPass,
			IsDebug:  false,
			TempFile: tmpPath,
		}, nil
	}

	if ksPass != "" || ksAlias != "" || keyPass != "" {
		return nil, errors.New("signing parameters (--ks-pass/--ks-key-pass/--ks-alias or PACKMUX_KEY* env vars) set without a keystore (provide --keystore, PACKMUX_KEYSTORE, or PACKMUX_KEYSTORE_B64)")
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home directory: %w", err)
	}
	debugPath := filepath.Join(home, ".config", "packmux", "debug.keystore")
	if _, err := os.Stat(debugPath); errors.Is(err, os.ErrNotExist) {
		if err := GenerateKeystore(debugPath, defaultDebugAlias, defaultDebugPass, "CN=Packmux Debug,O=Packmux,C=US", false); err != nil {
			return nil, fmt.Errorf("create debug keystore: %w", err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("stat debug keystore %s: %w", debugPath, err)
	}
	return &ResolvedKeystore{
		Path:    debugPath,
		Pass:    defaultDebugPass,
		Alias:   defaultDebugAlias,
		KeyPass: defaultDebugPass,
		IsDebug: true,
	}, nil
}

func GenerateKeystore(path, alias, pass, dname string, force bool) error {
	if strings.TrimSpace(alias) == "" {
		return errors.New("keystore alias must not be empty")
	}
	if len(pass) < 6 {
		return errors.New("keystore password must be at least 6 characters")
	}
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("keystore %s already exists (pass --force to overwrite)", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stat keystore %s: %w", path, err)
		}
	}
	keytool, err := exec.LookPath("keytool")
	if err != nil {
		return errors.New("keytool not found in PATH")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create keystore directory: %w", err)
	}
	if force {
		_ = os.Remove(path)
	}
	err = runCmdEnv(
		[]string{"PACKMUX_INTERNAL_KS_PASS=" + pass},
		keytool, "-genkeypair",
		"-storetype", "PKCS12",
		"-keystore", path,
		"-storepass:env", "PACKMUX_INTERNAL_KS_PASS",
		"-alias", alias,
		"-keypass:env", "PACKMUX_INTERNAL_KS_PASS",
		"-keyalg", "RSA",
		"-keysize", "2048",
		"-validity", "10000",
		"-dname", dname,
	)
	if err != nil {
		return fmt.Errorf("keytool failed: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("chmod keystore: %w", err)
	}
	return nil
}

func RandomPassword(length int) (string, error) {
	if length <= 0 {
		return "", errors.New("password length must be positive")
	}
	max := big.NewInt(int64(len(passwordAlphabet)))
	out := make([]byte, length)
	for i := range out {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("generate random password: %w", err)
		}
		out[i] = passwordAlphabet[n.Int64()]
	}
	return string(out), nil
}

func FindBuildTool(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}

	sdk := os.Getenv("ANDROID_HOME")
	if sdk == "" {
		sdk = os.Getenv("ANDROID_SDK_ROOT")
	}
	if sdk == "" {
		return "", fmt.Errorf("%s not found in PATH and ANDROID_HOME is not set", name)
	}

	buildToolsDir := filepath.Join(sdk, "build-tools")
	entries, err := os.ReadDir(buildToolsDir)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", buildToolsDir, err)
	}

	var versions []string
	for _, entry := range entries {
		if entry.IsDir() {
			candidate := filepath.Join(buildToolsDir, entry.Name(), name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				versions = append(versions, entry.Name())
			}
		}
	}
	if len(versions) == 0 {
		return "", fmt.Errorf("%s not found under %s", name, buildToolsDir)
	}

	sort.Slice(versions, func(i, j int) bool {
		return compareVersion(versions[i], versions[j]) > 0
	})
	return filepath.Join(buildToolsDir, versions[0], name), nil
}

func compareVersion(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			va, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			vb, _ = strconv.Atoi(pb[i])
		}
		if va != vb {
			if va > vb {
				return 1
			}
			return -1
		}
	}
	return strings.Compare(a, b)
}

func runCmd(name string, args ...string) error {
	return runCmdEnv(nil, name, args...)
}

func runCmdEnv(extraEnv []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

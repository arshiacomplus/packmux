package signer

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	defaultDebugAlias = "androiddebugkey"
	defaultDebugPass  = "android"
)

type Options struct {
	Keystore string
	Pass     string
	Alias    string
}

func AlignAndSign(unsignedAPK, outputAPK string, opts Options) error {
	zipalign, err := findBuildTool("zipalign")
	if err != nil {
		return err
	}
	apksigner, err := findBuildTool("apksigner")
	if err != nil {
		return err
	}

	alignedAPK := filepath.Join(filepath.Dir(unsignedAPK), "aligned.apk")
	if err := runCmd(zipalign, "-p", "-f", "4", unsignedAPK, alignedAPK); err != nil {
		return fmt.Errorf("zipalign failed: %w", err)
	}

	ksPath, ksPass, ksAlias, err := resolveKeystore(opts)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(outputAPK), 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}

	err = runCmd(
		apksigner, "sign",
		"--ks", ksPath,
		"--ks-pass", "pass:"+ksPass,
		"--ks-key-alias", ksAlias,
		"--key-pass", "pass:"+ksPass,
		"--out", outputAPK,
		alignedAPK,
	)
	if err != nil {
		return fmt.Errorf("apksigner failed: %w", err)
	}
	return nil
}

func resolveKeystore(opts Options) (path, pass, alias string, err error) {
	if opts.Keystore != "" {
		if opts.Pass == "" || opts.Alias == "" {
			return "", "", "", errors.New("custom --keystore requires both --ks-pass and --ks-alias")
		}
		info, statErr := os.Stat(opts.Keystore)
		if statErr != nil {
			return "", "", "", fmt.Errorf("keystore %s: %w", opts.Keystore, statErr)
		}
		if info.IsDir() {
			return "", "", "", fmt.Errorf("keystore %s is a directory", opts.Keystore)
		}
		return opts.Keystore, opts.Pass, opts.Alias, nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", "", fmt.Errorf("resolve home directory: %w", err)
	}
	ksPath := filepath.Join(home, ".config", "packmux", "debug.keystore")
	if _, err := os.Stat(ksPath); errors.Is(err, os.ErrNotExist) {
		if err := createDebugKeystore(ksPath); err != nil {
			return "", "", "", err
		}
	} else if err != nil {
		return "", "", "", fmt.Errorf("stat debug keystore %s: %w", ksPath, err)
	}
	return ksPath, defaultDebugPass, defaultDebugAlias, nil
}

func createDebugKeystore(path string) error {
	keytool, err := exec.LookPath("keytool")
	if err != nil {
		return errors.New("keytool not found in PATH (required to create debug keystore)")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create keystore directory: %w", err)
	}
	err = runCmd(
		keytool, "-genkeypair",
		"-keystore", path,
		"-storepass", defaultDebugPass,
		"-alias", defaultDebugAlias,
		"-keypass", defaultDebugPass,
		"-keyalg", "RSA",
		"-keysize", "2048",
		"-validity", "10000",
		"-dname", "CN=Packmux Debug,O=Packmux,C=US",
	)
	if err != nil {
		return fmt.Errorf("create debug keystore: %w", err)
	}
	return nil
}

func findBuildTool(name string) (string, error) {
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
	cmd := exec.Command(name, args...)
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

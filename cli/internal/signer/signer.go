package signer

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/arshiacomplus/packmux/internal/apksig"
)

const (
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
	IsPEM    bool
	TempFile string
}

func (k *ResolvedKeystore) Cleanup() {
	if k.TempFile != "" {
		_ = os.Remove(k.TempFile)
	}
}

func SignAPK(alignedAPK, outputAPK string, opts Options) error {
	ks, err := ResolveKeystore(opts)
	if err != nil {
		return err
	}
	defer ks.Cleanup()

	if err := os.MkdirAll(filepath.Dir(outputAPK), 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}

	if ks.IsPEM {
		if ks.IsDebug {
			fmt.Fprintln(os.Stderr, "signing with local debug key (set --keystore or PACKMUX_KEYSTORE_B64 for release builds)")
		} else {
			fmt.Fprintf(os.Stderr, "signing with release PEM key (%s)\n", ks.Path)
		}
		key, cert, err := LoadPEM(ks.Path)
		if err != nil {
			return err
		}
		return apksig.SignFile(alignedAPK, outputAPK, key, cert)
	}

	apksigner, err := FindBuildTool("apksigner")
	if err != nil {
		return fmt.Errorf("legacy keystore requires apksigner (%w); consider switching to a .pem key via 'packmux keygen'", err)
	}

	fmt.Fprintf(os.Stderr, "signing with legacy release keystore (alias: %s)\n", ks.Alias)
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
		info, err := os.Stat(ksPath)
		if err != nil {
			return nil, fmt.Errorf("keystore %s: %w", ksPath, err)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("keystore %s is a directory", ksPath)
		}
		if isPEMFile(ksPath) {
			return &ResolvedKeystore{
				Path:  ksPath,
				IsPEM: true,
			}, nil
		}
		if ksPass == "" {
			return nil, errors.New("custom keystore requires --ks-pass or PACKMUX_KEYSTORE_PASS")
		}
		if ksAlias == "" {
			ksAlias = defaultReleaseAlias
		}
		if keyPass == "" {
			keyPass = ksPass
		}
		return &ResolvedKeystore{
			Path:    ksPath,
			Pass:    ksPass,
			Alias:   ksAlias,
			KeyPass: keyPass,
		}, nil
	}

	if strings.TrimSpace(ksB64) != "" {
		cleaned := strings.NewReplacer("\n", "", "\r", "", " ", "", "\t", "").Replace(ksB64)
		raw, err := base64.StdEncoding.DecodeString(cleaned)
		if err != nil {
			return nil, fmt.Errorf("decode PACKMUX_KEYSTORE_B64: %w", err)
		}
		isPEM := isPEMBytes(raw)
		if !isPEM && ksPass == "" {
			return nil, errors.New("PACKMUX_KEYSTORE_B64 requires --ks-pass or PACKMUX_KEYSTORE_PASS")
		}
		if ksAlias == "" {
			ksAlias = defaultReleaseAlias
		}
		if keyPass == "" {
			keyPass = ksPass
		}
		pattern := "packmux-ks-*.keystore"
		if isPEM {
			pattern = "packmux-ks-*.pem"
		}
		tmp, err := os.CreateTemp("", pattern)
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
			IsPEM:    isPEM,
			TempFile: tmpPath,
		}, nil
	}

	if ksPass != "" || ksAlias != "" || keyPass != "" {
		return nil, errors.New("signing parameters (--ks-pass/--ks-key-pass/--ks-alias or PACKMUX_KEY* env vars) set without a keystore (provide --keystore, PACKMUX_KEYSTORE, or PACKMUX_KEYSTORE_B64)")
	}

	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return nil, fmt.Errorf("resolve cache directory: %w", err)
	}
	debugPath := filepath.Join(cacheDir, "packmux", "debug.pem")
	if _, err := os.Stat(debugPath); errors.Is(err, os.ErrNotExist) {
		if err := GeneratePEM(debugPath, "CN=Packmux Debug,O=Packmux,C=US", "rsa", false); err != nil {
			return nil, fmt.Errorf("create debug key: %w", err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("stat debug key %s: %w", debugPath, err)
	}
	return &ResolvedKeystore{
		Path:    debugPath,
		IsDebug: true,
		IsPEM:   true,
	}, nil
}

func GeneratePEM(path, dname, keyType string, force bool) error {
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("key %s already exists (pass --force to overwrite)", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stat key %s: %w", path, err)
		}
	}

	var priv crypto.Signer
	var err error
	switch strings.ToLower(strings.TrimSpace(keyType)) {
	case "", "rsa":
		priv, err = rsa.GenerateKey(rand.Reader, 2048)
	case "ecdsa", "p256":
		priv, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	default:
		return fmt.Errorf("unsupported key type %q (expected 'rsa' or 'ecdsa')", keyType)
	}
	if err != nil {
		return fmt.Errorf("generate %s key: %w", keyType, err)
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return fmt.Errorf("generate cert serial: %w", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      parseDName(dname),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(10000 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, priv.Public(), priv)
	if err != nil {
		return fmt.Errorf("create self-signed certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return fmt.Errorf("marshal PKCS#8 private key: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create key directory: %w", err)
	}

	var buf bytes.Buffer
	if err := pem.Encode(&buf, &pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}); err != nil {
		return fmt.Errorf("encode private key PEM: %w", err)
	}
	if err := pem.Encode(&buf, &pem.Block{Type: "CERTIFICATE", Bytes: certDER}); err != nil {
		return fmt.Errorf("encode certificate PEM: %w", err)
	}

	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		return fmt.Errorf("write PEM key %s: %w", path, err)
	}
	return os.Chmod(path, 0o600)
}

func LoadPEM(path string) (crypto.Signer, *x509.Certificate, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read PEM key %s: %w", path, err)
	}
	var key crypto.Signer
	var cert *x509.Certificate
	rest := raw
	for len(rest) > 0 {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		switch blk.Type {
		case "PRIVATE KEY":
			parsed, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
			if err != nil {
				return nil, nil, fmt.Errorf("parse PKCS#8 private key: %w", err)
			}
			signerKey, ok := parsed.(crypto.Signer)
			if !ok {
				return nil, nil, fmt.Errorf("unsupported private key type %T", parsed)
			}
			key = signerKey
		case "RSA PRIVATE KEY":
			parsed, err := x509.ParsePKCS1PrivateKey(blk.Bytes)
			if err != nil {
				return nil, nil, fmt.Errorf("parse RSA private key: %w", err)
			}
			key = parsed
		case "EC PRIVATE KEY":
			parsed, err := x509.ParseECPrivateKey(blk.Bytes)
			if err != nil {
				return nil, nil, fmt.Errorf("parse EC private key: %w", err)
			}
			key = parsed
		case "CERTIFICATE":
			parsed, err := x509.ParseCertificate(blk.Bytes)
			if err != nil {
				return nil, nil, fmt.Errorf("parse certificate: %w", err)
			}
			cert = parsed
		}
	}
	if key == nil {
		return nil, nil, fmt.Errorf("PEM file %s missing private key block", path)
	}
	if cert == nil {
		return nil, nil, fmt.Errorf("PEM file %s missing CERTIFICATE block", path)
	}
	return key, cert, nil
}

func isPEMFile(path string) bool {
	if strings.EqualFold(filepath.Ext(path), ".pem") {
		return true
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var buf [32]byte
	n, _ := f.Read(buf[:])
	return isPEMBytes(buf[:n])
}

func isPEMBytes(data []byte) bool {
	return bytes.HasPrefix(bytes.TrimSpace(data), []byte("-----BEGIN "))
}

func parseDName(dname string) pkix.Name {
	name := pkix.Name{}
	for _, part := range strings.Split(dname, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.ToUpper(strings.TrimSpace(k)) {
		case "CN":
			name.CommonName = v
		case "O":
			name.Organization = append(name.Organization, v)
		case "OU":
			name.OrganizationalUnit = append(name.OrganizationalUnit, v)
		case "C":
			name.Country = append(name.Country, v)
		case "ST", "S":
			name.Province = append(name.Province, v)
		case "L":
			name.Locality = append(name.Locality, v)
		}
	}
	if name.CommonName == "" && len(name.Organization) == 0 {
		name.CommonName = "Packmux App"
	}
	return name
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
		return errors.New("keytool not found in PATH (use --out release.pem for pure-Go key generation)")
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
	return os.Chmod(path, 0o600)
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

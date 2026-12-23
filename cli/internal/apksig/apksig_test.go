package apksig

import (
	"archive/zip"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func selfSignTestCert(t *testing.T, key crypto.Signer) *x509.Certificate {
	t.Helper()
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Packmux Test", Organization: []string{"Packmux"}, Country: []string{"US"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func findAPKSigner() string {
	if p, err := exec.LookPath("apksigner"); err == nil {
		return p
	}
	if sdk := os.Getenv("ANDROID_HOME"); sdk != "" {
		matches, _ := filepath.Glob(filepath.Join(sdk, "build-tools", "*", "apksigner"))
		if len(matches) > 0 {
			return matches[len(matches)-1]
		}
	}
	if _, err := os.Stat("/opt/android-sdk/build-tools/33.0.2/apksigner"); err == nil {
		return "/opt/android-sdk/build-tools/33.0.2/apksigner"
	}
	return ""
}

func TestSignV2RSAAndECDSA(t *testing.T) {
	tplAPK := filepath.Join("..", "..", "..", "template-app", "app", "build", "outputs", "apk", "release", "app-release-unsigned.apk")
	if _, err := os.Stat(tplAPK); err != nil {
		t.Skipf("template APK not available: %v", err)
	}

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	apksigner := findAPKSigner()

	for _, tc := range []struct {
		name string
		key  crypto.Signer
	}{
		{"rsa-2048", rsaKey},
		{"ecdsa-p256", ecKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cert := selfSignTestCert(t, tc.key)
			outAPK := filepath.Join(t.TempDir(), "signed.apk")
			if err := SignFile(tplAPK, outAPK, tc.key, cert); err != nil {
				t.Fatalf("SignFile: %v", err)
			}

			zr, err := zip.OpenReader(outAPK)
			if err != nil {
				t.Fatalf("signed APK not readable as zip: %v", err)
			}
			count := len(zr.File)
			zr.Close()
			if count == 0 {
				t.Fatal("signed APK has no entries")
			}

			if apksigner == "" {
				return
			}
			out, err := exec.Command(apksigner, "verify", "--verbose", "--print-certs", outAPK).CombinedOutput()
			if err != nil {
				t.Fatalf("apksigner verify failed: %v\n%s", err, out)
			}
			if !strings.Contains(string(out), "Verified using v2 scheme (APK Signature Scheme v2): true") {
				t.Fatalf("expected v2 verification true, got:\n%s", out)
			}
		})
	}
}

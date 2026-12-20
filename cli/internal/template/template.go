package template

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	assetName      = "packmux-template.apk"
	checksumsName  = "SHA256SUMS.txt"
	releaseBaseURL = "https://github.com/arshiacomplus/packmux/releases"
)

var LocalRelPaths = []string{
	"template-app/app/build/outputs/apk/release/app-release-unsigned.apk",
	"template-app/app/build/outputs/apk/debug/app-debug.apk",
}

func tagForVersion(version string) string {
	if version == "" || version == "dev" {
		return "latest"
	}
	return version
}

func baseURLForVersion(version string) string {
	if version == "" || version == "dev" {
		return releaseBaseURL + "/latest/download"
	}
	return releaseBaseURL + "/download/" + version
}

func CachePath(version string) (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolve user cache dir: %w", err)
	}
	return filepath.Join(cacheDir, "packmux", tagForVersion(version), assetName), nil
}

func FindLocal() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		for _, rel := range LocalRelPaths {
			candidate := filepath.Join(dir, rel)
			if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
				return candidate
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func Resolve(version string) (string, error) {
	if envPath := os.Getenv("PACKMUX_TEMPLATE"); envPath != "" {
		info, err := os.Stat(envPath)
		if err != nil {
			return "", fmt.Errorf("PACKMUX_TEMPLATE %s: %w", envPath, err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("PACKMUX_TEMPLATE %s is a directory", envPath)
		}
		return envPath, nil
	}

	if local := FindLocal(); local != "" {
		return local, nil
	}

	dst, err := CachePath(version)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(dst); err == nil && !info.IsDir() {
		return dst, nil
	}

	tag := tagForVersion(version)
	fmt.Fprintf(os.Stderr, "downloading template APK (%s)...\n", tag)
	if err := downloadAndVerify(baseURLForVersion(version), dst); err != nil {
		return "", err
	}
	return dst, nil
}

func downloadAndVerify(baseURL, dst string) error {
	client := &http.Client{Timeout: 2 * time.Minute}

	sumsBody, err := httpGet(client, baseURL+"/"+checksumsName)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", checksumsName, err)
	}
	sumsData, err := io.ReadAll(io.LimitReader(sumsBody, 1<<20))
	sumsBody.Close()
	if err != nil {
		return fmt.Errorf("read %s: %w", checksumsName, err)
	}

	expected, err := LookupChecksum(string(sumsData), assetName)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("create template cache dir: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(dst), assetName+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	keep := false
	defer func() {
		tmp.Close()
		if !keep {
			os.Remove(tmpPath)
		}
	}()

	apkBody, err := httpGet(client, baseURL+"/"+assetName)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", assetName, err)
	}
	defer apkBody.Close()

	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, hasher), apkBody); err != nil {
		return fmt.Errorf("download %s: %w", assetName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}

	actual := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("checksum mismatch for %s: got %s, expected %s", assetName, actual, expected)
	}

	if err := os.Rename(tmpPath, dst); err != nil {
		return fmt.Errorf("install cached template: %w", err)
	}
	keep = true
	return nil
}

func httpGet(client *http.Client, url string) (io.ReadCloser, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s returned HTTP %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

func LookupChecksum(sums, target string) (string, error) {
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == target {
			sum := strings.ToLower(fields[0])
			if len(sum) != 64 {
				return "", fmt.Errorf("invalid sha256 digest for %s: %q", target, fields[0])
			}
			if _, err := hex.DecodeString(sum); err != nil {
				return "", fmt.Errorf("invalid sha256 hex for %s: %q", target, fields[0])
			}
			return sum, nil
		}
	}
	return "", fmt.Errorf("%s not listed in %s", target, checksumsName)
}

package template

import (
	"archive/tar"
	"compress/gzip"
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

var (
	LocalRelPaths = []string{
		"template-app/app/build/outputs/apk/release/app-release-unsigned.apk",
		"template-app/app/build/outputs/apk/debug/app-debug.apk",
	}
	ProotLibNames = []string{
		"libproot.so",
		"libproot_loader.so",
		"libtalloc.so",
		"libandroid-shmem.so",
	}
)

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

func ProotCacheDir(arch, version string) (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolve user cache dir: %w", err)
	}
	return filepath.Join(cacheDir, "packmux", tagForVersion(version), "proot-"+arch), nil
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

func ResolveProot(arch, version string) (string, error) {
	if envDir := os.Getenv("PACKMUX_PROOT_DIR"); envDir != "" {
		if err := CheckProotDir(envDir); err != nil {
			return "", fmt.Errorf("PACKMUX_PROOT_DIR: %w", err)
		}
		return envDir, nil
	}

	cacheDir, err := ProotCacheDir(arch, version)
	if err != nil {
		return "", err
	}
	if CheckProotDir(cacheDir) == nil {
		return cacheDir, nil
	}

	if dir, err := os.Getwd(); err == nil {
		for {
			candidate := filepath.Join(dir, "dist", "proot-"+arch)
			if CheckProotDir(candidate) == nil {
				return candidate, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	tag := tagForVersion(version)
	archiveName := "packmux-proot-" + arch + ".tar.gz"
	fmt.Fprintf(os.Stderr, "downloading proot runtime (%s, %s)...\n", arch, tag)
	if err := downloadAndExtractProot(baseURLForVersion(version), archiveName, cacheDir); err != nil {
		return "", err
	}
	return cacheDir, nil
}

func CheckProotDir(dir string) error {
	for _, name := range ProotLibNames {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.IsDir() {
			return fmt.Errorf("missing %s in %s", name, dir)
		}
	}
	return nil
}

func downloadAndVerify(baseURL, dst string) error {
	client := &http.Client{Timeout: 2 * time.Minute}
	expected, err := fetchExpectedChecksum(client, baseURL, assetName)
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

	if err := downloadVerifiedFile(client, baseURL+"/"+assetName, assetName, expected, tmp); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return fmt.Errorf("install cached template: %w", err)
	}
	keep = true
	return nil
}

func downloadAndExtractProot(baseURL, archiveName, dstDir string) error {
	client := &http.Client{Timeout: 2 * time.Minute}
	expected, err := fetchExpectedChecksum(client, baseURL, archiveName)
	if err != nil {
		return err
	}

	parent := filepath.Dir(dstDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("create proot cache parent dir: %w", err)
	}

	stageDir, err := os.MkdirTemp(parent, "proot-*.tmp")
	if err != nil {
		return fmt.Errorf("create proot staging dir: %w", err)
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(stageDir)
		}
	}()

	archivePath := filepath.Join(stageDir, archiveName)
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		return fmt.Errorf("create temp archive: %w", err)
	}
	if err := downloadVerifiedFile(client, baseURL+"/"+archiveName, archiveName, expected, archiveFile); err != nil {
		archiveFile.Close()
		return err
	}
	if err := archiveFile.Close(); err != nil {
		return fmt.Errorf("close temp archive: %w", err)
	}

	if err := extractFlatProotTarGz(archivePath, stageDir); err != nil {
		return err
	}
	if err := os.Remove(archivePath); err != nil {
		return fmt.Errorf("remove temp archive: %w", err)
	}
	if err := CheckProotDir(stageDir); err != nil {
		return fmt.Errorf("incomplete proot archive %s: %w", archiveName, err)
	}

	// Remove any partial previous cache directory before atomic rename into place.
	if err := os.RemoveAll(dstDir); err != nil {
		return fmt.Errorf("clear stale proot cache: %w", err)
	}
	if err := os.Rename(stageDir, dstDir); err != nil {
		return fmt.Errorf("install proot cache: %w", err)
	}
	keep = true
	return nil
}

func extractFlatProotTarGz(archivePath, dstDir string) error {
	allowed := make(map[string]bool, len(ProotLibNames))
	for _, name := range ProotLibNames {
		allowed[name] = true
	}

	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open proot archive: %w", err)
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open proot gzip stream: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read proot tar entry: %w", err)
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if name == "" || name == "." {
			continue
		}
		if strings.Contains(name, "/") || strings.Contains(name, `\`) || strings.Contains(name, "..") {
			return fmt.Errorf("proot archive contains non-flat entry %q", hdr.Name)
		}
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("proot archive entry %q is not a regular file", hdr.Name)
		}
		if !allowed[name] {
			return fmt.Errorf("proot archive contains unexpected file %q", name)
		}

		out, err := os.OpenFile(filepath.Join(dstDir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return fmt.Errorf("create %s: %w", name, err)
		}
		if _, err := io.Copy(out, tr); err != nil {
			out.Close()
			return fmt.Errorf("extract %s: %w", name, err)
		}
		if err := out.Close(); err != nil {
			return fmt.Errorf("close %s: %w", name, err)
		}
	}
}

func fetchExpectedChecksum(client *http.Client, baseURL, target string) (string, error) {
	sumsBody, err := httpGet(client, baseURL+"/"+checksumsName)
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", checksumsName, err)
	}
	sumsData, err := io.ReadAll(io.LimitReader(sumsBody, 1<<20))
	sumsBody.Close()
	if err != nil {
		return "", fmt.Errorf("read %s: %w", checksumsName, err)
	}
	return LookupChecksum(string(sumsData), target)
}

func downloadVerifiedFile(client *http.Client, url, name, expected string, dst io.Writer) error {
	body, err := httpGet(client, url)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", name, err)
	}
	defer body.Close()

	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(dst, hasher), body); err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}

	actual := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("checksum mismatch for %s: got %s, expected %s", name, actual, expected)
	}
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

package builder

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/arshiacomplus/packmux/internal/config"
	"github.com/arshiacomplus/packmux/internal/signer"
	"github.com/arshiacomplus/packmux/internal/template"
)

const (
	templatePackage    = "dev.packmux"
	alpineTargetSDK    = "28"
	internetPermission = `android.permission.INTERNET`
)

var (
	reservedLibs = map[string]bool{
		"libpackmux_entry.so": true,
		"libtermux.so":        true,
	}
	skipCopyDirNames = map[string]bool{
		".git": true, "__pycache__": true, ".venv": true, "venv": true,
	}
	appTagRe        = regexp.MustCompile(`<application\b[^>]*>`)
	mainActivityRe  = regexp.MustCompile(`<activity\b[^>]*\bandroid:name="dev\.packmux\.MainActivity"[^>]*/?>`)
	labelAttrRe     = regexp.MustCompile(`\bandroid:label="[^"]*"`)
	iconAttrRe      = regexp.MustCompile(`\bandroid:icon="[^"]*"`)
	versionCodeRe   = regexp.MustCompile(`(?m)^(\s*versionCode:\s*).*$`)
	versionNameRe   = regexp.MustCompile(`(?m)^(\s*versionName:\s*).*$`)
	targetSDKRe     = regexp.MustCompile(`(?m)^(\s*targetSdkVersion:\s*).*$`)
	renamePkgLineRe = regexp.MustCompile(`(?m)^(\s*renameManifestPackage:\s*).*$`)
)

func Build(cfg *config.Config, templateAPK, outputAPK, version string, signOpts signer.Options) error {
	apktool, err := exec.LookPath("apktool")
	if err != nil {
		return errors.New("apktool not found in PATH")
	}

	var prootDir string
	if cfg.Runtime.Mode == "alpine" {
		prootDir, err = template.ResolveProot(cfg.Runtime.Arch, version)
		if err != nil {
			return err
		}
	}

	workDir, err := os.MkdirTemp("", "packmux-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(workDir)

	decodedDir := filepath.Join(workDir, "decoded")
	if err := runCmd(apktool, "d", "-f", "-s", "-o", decodedDir, templateAPK); err != nil {
		return fmt.Errorf("apktool decode failed: %w", err)
	}

	if err := patchManifest(filepath.Join(decodedDir, "AndroidManifest.xml"), cfg); err != nil {
		return err
	}
	if err := patchApktoolYML(filepath.Join(decodedDir, "apktool.yml"), cfg); err != nil {
		return err
	}

	assetsDir := filepath.Join(decodedDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return fmt.Errorf("create assets dir: %w", err)
	}

	var bundleHash string
	if len(cfg.Runtime.Files) > 0 {
		bundleDir := filepath.Join(assetsDir, "bundle")
		if err := copyBundleFiles(cfg.Runtime.Files, bundleDir); err != nil {
			return err
		}
		bundleHash, err = hashDir(bundleDir)
		if err != nil {
			return fmt.Errorf("hash bundle: %w", err)
		}
	}

	packJSON, err := cfg.PackJSON(bundleHash)
	if err != nil {
		return fmt.Errorf("marshal packmux.json: %w", err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "packmux.json"), packJSON, 0o644); err != nil {
		return fmt.Errorf("write packmux.json: %w", err)
	}

	libDir := filepath.Join(decodedDir, "lib", cfg.Runtime.Arch)
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		return fmt.Errorf("create lib dir: %w", err)
	}
	if cfg.Runtime.Mode == "alpine" {
		for _, name := range template.ProotLibNames {
			if err := copyFile(filepath.Join(prootDir, name), filepath.Join(libDir, name), 0o755); err != nil {
				return fmt.Errorf("copy proot asset %s: %w", name, err)
			}
		}
	} else {
		entryDst := filepath.Join(libDir, "libpackmux_entry.so")
		if err := copyFile(cfg.Runtime.Entry, entryDst, 0o755); err != nil {
			return fmt.Errorf("copy runtime entry: %w", err)
		}
	}
	if err := copyLibs(cfg.Runtime.Libs, libDir, cfg.Runtime.Mode == "alpine"); err != nil {
		return err
	}

	if cfg.App.Icon != "" {
		iconDir := filepath.Join(decodedDir, "res", "mipmap-xxhdpi")
		if err := os.MkdirAll(iconDir, 0o755); err != nil {
			return fmt.Errorf("create icon dir: %w", err)
		}
		if err := copyFile(cfg.App.Icon, filepath.Join(iconDir, "ic_launcher.png"), 0o644); err != nil {
			return fmt.Errorf("copy app icon: %w", err)
		}
	}

	unsignedAPK := filepath.Join(workDir, "unsigned.apk")
	if err := runCmd(apktool, "b", "-o", unsignedAPK, decodedDir); err != nil {
		return fmt.Errorf("apktool build failed: %w", err)
	}

	return signer.AlignAndSign(unsignedAPK, outputAPK, signOpts)
}

func copyBundleFiles(files []config.FileSpec, bundleDir string) error {
	for _, spec := range files {
		info, err := os.Stat(spec.Src)
		if err != nil {
			return fmt.Errorf("stat bundle src %s: %w", spec.Src, err)
		}
		dst := filepath.Join(bundleDir, filepath.FromSlash(spec.Dest))
		if info.IsDir() {
			if err := copyDir(spec.Src, dst); err != nil {
				return fmt.Errorf("copy bundle dir %s: %w", spec.Src, err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("create bundle parent dir: %w", err)
		}
		if err := copyFile(spec.Src, dst, info.Mode().Perm()); err != nil {
			return fmt.Errorf("copy bundle file %s: %w", spec.Src, err)
		}
	}
	return nil
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if skipCopyDirNames[name] {
				return filepath.SkipDir
			}
			rel, err := filepath.Rel(src, p)
			if err != nil {
				return err
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if name == ".DS_Store" || strings.EqualFold(filepath.Ext(name), ".pyc") {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlinks are not supported in runtime.files: %s", p)
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return copyFile(p, target, info.Mode().Perm())
	})
}

func hashDir(root string) (string, error) {
	var paths []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(paths)

	h := sha256.New()
	var lenBuf [8]byte
	for _, rel := range paths {
		full := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Stat(full)
		if err != nil {
			return "", err
		}
		h.Write([]byte(rel))
		h.Write([]byte{0})
		binary.LittleEndian.PutUint64(lenBuf[:], uint64(info.Size()))
		h.Write(lenBuf[:])
		f, err := os.Open(full)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(h, f); err != nil {
			f.Close()
			return "", err
		}
		f.Close()
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyLibs(libs []string, libDir string, alpine bool) error {
	reserved := make(map[string]bool, len(reservedLibs)+len(template.ProotLibNames))
	for k, v := range reservedLibs {
		reserved[k] = v
	}
	if alpine {
		for _, name := range template.ProotLibNames {
			reserved[name] = true
		}
	}

	seen := make(map[string]bool, len(libs))
	for _, lib := range libs {
		base := filepath.Base(lib)
		if reserved[base] {
			return fmt.Errorf("runtime.libs %q collides with reserved library", base)
		}
		if seen[base] {
			return fmt.Errorf("runtime.libs contains duplicate library %q", base)
		}
		seen[base] = true
		if err := copyFile(lib, filepath.Join(libDir, base), 0o755); err != nil {
			return fmt.Errorf("copy runtime lib %s: %w", base, err)
		}
	}
	return nil
}

func patchManifest(path string, cfg *config.Config) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read AndroidManifest.xml: %w", err)
	}
	content := string(raw)

	oldPkgAttr := fmt.Sprintf(`package="%s"`, templatePackage)
	if !strings.Contains(content, oldPkgAttr) {
		return fmt.Errorf("AndroidManifest.xml missing expected %s", oldPkgAttr)
	}
	if !strings.Contains(content, fmt.Sprintf(`android:name="%s.MainActivity"`, templatePackage)) {
		return fmt.Errorf("AndroidManifest.xml must declare fully-qualified android:name=\"%s.MainActivity\"", templatePackage)
	}

	newPkgAttr := fmt.Sprintf(`package="%s"`, cfg.App.ID)
	content = strings.Replace(content, oldPkgAttr, newPkgAttr, 1)

	escapedLabel, err := escapeXMLAttr(cfg.App.Name)
	if err != nil {
		return fmt.Errorf("escape app.name: %w", err)
	}

	loc := appTagRe.FindStringIndex(content)
	if loc == nil {
		return errors.New("AndroidManifest.xml missing <application> element")
	}
	appTag := content[loc[0]:loc[1]]

	newLabelAttr := fmt.Sprintf(`android:label="%s"`, escapedLabel)
	if labelAttrRe.MatchString(appTag) {
		appTag = labelAttrRe.ReplaceAllStringFunc(appTag, func(string) string { return newLabelAttr })
	} else {
		appTag = strings.TrimPrefix(appTag, "<application")
		appTag = "<application " + newLabelAttr + appTag
	}

	if cfg.App.Icon != "" {
		newIconAttr := `android:icon="@mipmap/ic_launcher"`
		if iconAttrRe.MatchString(appTag) {
			appTag = iconAttrRe.ReplaceAllString(appTag, newIconAttr)
		} else {
			appTag = strings.TrimPrefix(appTag, "<application")
			appTag = "<application " + newIconAttr + appTag
		}
	}

	permPrefix := ""
	if cfg.Runtime.NeedsInternet() && !strings.Contains(content, internetPermission) {
		permPrefix = fmt.Sprintf("    <uses-permission android:name=\"%s\"/>\n", internetPermission)
	}

	content = content[:loc[0]] + permPrefix + appTag + content[loc[1]:]

	if cfg.Runtime.ShareText && !strings.Contains(content, "android.intent.action.SEND") {
		actLoc := mainActivityRe.FindStringIndex(content)
		if actLoc == nil {
			return fmt.Errorf("AndroidManifest.xml missing MainActivity element for share_text")
		}
		actTag := content[actLoc[0]:actLoc[1]]
		filter := "\n            <intent-filter>\n" +
			"                <action android:name=\"android.intent.action.SEND\"/>\n" +
			"                <category android:name=\"android.intent.category.DEFAULT\"/>\n" +
			"                <data android:mimeType=\"text/plain\"/>\n" +
			"            </intent-filter>"
		if strings.HasSuffix(actTag, "/>") {
			actTag = strings.TrimSuffix(actTag, "/>") + ">" + filter + "\n        </activity>"
		} else {
			actTag += filter
		}
		content = content[:actLoc[0]] + actTag + content[actLoc[1]:]
	}

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write AndroidManifest.xml: %w", err)
	}
	return nil
}

func patchApktoolYML(path string, cfg *config.Config) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read apktool.yml: %w", err)
	}
	content := string(raw)

	if !versionNameRe.MatchString(content) {
		return errors.New("apktool.yml missing versionName field")
	}
	if !versionCodeRe.MatchString(content) {
		return errors.New("apktool.yml missing versionCode field")
	}
	codeStr := strconv.Itoa(cfg.App.EffectiveVersionCode())
	content = versionCodeRe.ReplaceAllStringFunc(content, func(line string) string {
		idx := strings.Index(line, ":")
		return line[:idx+1] + " " + codeStr
	})
	quotedVersion := fmt.Sprintf("%q", cfg.App.Version)
	content = versionNameRe.ReplaceAllStringFunc(content, func(line string) string {
		idx := strings.Index(line, ":")
		return line[:idx+1] + " " + quotedVersion
	})

	if cfg.Runtime.Mode == "alpine" {
		if !targetSDKRe.MatchString(content) {
			return errors.New("apktool.yml missing targetSdkVersion field")
		}
		// Target API 28 for alpine mode so SELinux allows proot to exec guest binaries in $HOME/rootfs.
		content = targetSDKRe.ReplaceAllStringFunc(content, func(line string) string {
			idx := strings.Index(line, ":")
			return line[:idx+1] + " '" + alpineTargetSDK + "'"
		})
	}

	if renamePkgLineRe.MatchString(content) {
		content = renamePkgLineRe.ReplaceAllStringFunc(content, func(line string) string {
			idx := strings.Index(line, ":")
			return line[:idx+1] + " " + cfg.App.ID
		})
	}

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write apktool.yml: %w", err)
	}
	return nil
}

func escapeXMLAttr(s string) (string, error) {
	var buf bytes.Buffer
	if err := xml.EscapeText(&buf, []byte(s)); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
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

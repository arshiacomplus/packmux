package builder

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/arshiacomplus/packmux/internal/config"
	"github.com/arshiacomplus/packmux/internal/signer"
)

const templatePackage = "dev.packmux"

var (
	appTagRe        = regexp.MustCompile(`<application\b[^>]*>`)
	labelAttrRe     = regexp.MustCompile(`\bandroid:label="[^"]*"`)
	iconAttrRe      = regexp.MustCompile(`\bandroid:icon="[^"]*"`)
	versionNameRe   = regexp.MustCompile(`(?m)^(\s*versionName:\s*).*$`)
	renamePkgLineRe = regexp.MustCompile(`(?m)^(\s*renameManifestPackage:\s*).*$`)
)

func Build(cfg *config.Config, templateAPK, outputAPK string, signOpts signer.Options) error {
	apktool, err := exec.LookPath("apktool")
	if err != nil {
		return errors.New("apktool not found in PATH")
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

	packJSON, err := cfg.PackJSON()
	if err != nil {
		return fmt.Errorf("marshal packmux.json: %w", err)
	}
	assetsDir := filepath.Join(decodedDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return fmt.Errorf("create assets dir: %w", err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "packmux.json"), packJSON, 0o644); err != nil {
		return fmt.Errorf("write packmux.json: %w", err)
	}

	libDir := filepath.Join(decodedDir, "lib", cfg.Runtime.Arch)
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		return fmt.Errorf("create lib dir: %w", err)
	}
	entryDst := filepath.Join(libDir, "libpackmux_entry.so")
	if err := copyFile(cfg.Runtime.Entry, entryDst, 0o755); err != nil {
		return fmt.Errorf("copy runtime entry: %w", err)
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

	content = content[:loc[0]] + appTag + content[loc[1]:]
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
	quotedVersion := fmt.Sprintf("%q", cfg.App.Version)
	content = versionNameRe.ReplaceAllStringFunc(content, func(line string) string {
		idx := strings.Index(line, ":")
		return line[:idx+1] + " " + quotedVersion
	})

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

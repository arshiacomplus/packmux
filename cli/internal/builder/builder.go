package builder

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/arshiacomplus/packmux/internal/apkzip"
	"github.com/arshiacomplus/packmux/internal/axml"
	"github.com/arshiacomplus/packmux/internal/config"
	"github.com/arshiacomplus/packmux/internal/signer"
	"github.com/arshiacomplus/packmux/internal/template"
)

const (
	alpineTargetSDK  = 28
	bundledTargetSDK = 33
)

var (
	reservedLibs = map[string]bool{
		"libpackmux_entry.so": true,
		"libtermux.so":        true,
	}
	skipCopyDirNames = map[string]bool{
		".git": true, "__pycache__": true, ".venv": true, "venv": true,
	}
)

func Build(cfg *config.Config, templateAPK, outputAPK, version string, signOpts signer.Options) error {
	var prootDir string
	var err error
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

	alignedAPK := filepath.Join(workDir, "aligned.apk")
	if err := AssembleUnsigned(cfg, templateAPK, alignedAPK, prootDir); err != nil {
		return err
	}
	return signer.SignAPK(alignedAPK, outputAPK, signOpts)
}

func AssembleUnsigned(cfg *config.Config, templateAPK, unsignedAPK, prootDir string) error {
	manifestRaw, hasMipmap, err := readTemplateMetadata(templateAPK)
	if err != nil {
		return err
	}

	doc, err := axml.Parse(manifestRaw)
	if err != nil {
		return fmt.Errorf("parse binary AndroidManifest.xml: %w", err)
	}

	targetSDK := uint32(bundledTargetSDK)
	if cfg.Runtime.Mode == "alpine" {
		// Target API 28 for alpine mode so SELinux allows proot to exec guest binaries in $HOME/rootfs.
		targetSDK = alpineTargetSDK
	}
	if err := doc.PatchManifest(axml.ManifestPatch{
		PackageID:   cfg.App.ID,
		VersionCode: uint32(cfg.App.EffectiveVersionCode()),
		VersionName: cfg.App.Version,
		Label:       cfg.App.Name,
		TargetSDK:   targetSDK,
		Internet:    cfg.Runtime.NeedsInternet(),
		ShareText:   cfg.Runtime.ShareText,
		Activity:    "dev.packmux.MainActivity",
	}); err != nil {
		return fmt.Errorf("patch AndroidManifest.xml: %w", err)
	}

	replacements := map[string][]byte{
		"AndroidManifest.xml": doc.Bytes(),
	}

	if cfg.App.Icon != "" {
		if len(hasMipmap) == 0 {
			return fmt.Errorf("app.icon requires a template APK with res/mipmap-* icon resources (not present in %s)", templateAPK)
		}
		iconData, err := os.ReadFile(cfg.App.Icon)
		if err != nil {
			return fmt.Errorf("read app.icon %s: %w", cfg.App.Icon, err)
		}
		for _, entryName := range hasMipmap {
			replacements[entryName] = iconData
		}
	}

	var extras []apkzip.Entry
	var bundleHash string
	if len(cfg.Runtime.Files) > 0 {
		bundleEntries, hash, err := collectBundleEntries(cfg.Runtime.Files)
		if err != nil {
			return err
		}
		extras = append(extras, bundleEntries...)
		bundleHash = hash
	}

	packJSON, err := cfg.PackJSON(bundleHash)
	if err != nil {
		return fmt.Errorf("marshal packmux.json: %w", err)
	}
	replacements["assets/packmux.json"] = packJSON

	if cfg.Runtime.Mode == "alpine" {
		for _, name := range template.ProotLibNames {
			data, err := os.ReadFile(filepath.Join(prootDir, name))
			if err != nil {
				return fmt.Errorf("read proot asset %s: %w", name, err)
			}
			extras = append(extras, apkzip.Entry{
				Name:  path.Join("lib", cfg.Runtime.Arch, name),
				Data:  data,
				Store: true,
				Align: 4096,
			})
		}
	} else {
		data, err := os.ReadFile(cfg.Runtime.Entry)
		if err != nil {
			return fmt.Errorf("read runtime entry: %w", err)
		}
		extras = append(extras, apkzip.Entry{
			Name:  path.Join("lib", cfg.Runtime.Arch, "libpackmux_entry.so"),
			Data:  data,
			Store: true,
			Align: 4096,
		})
	}

	libEntries, err := collectLibEntries(cfg.Runtime.Libs, cfg.Runtime.Arch, cfg.Runtime.Mode == "alpine")
	if err != nil {
		return err
	}
	extras = append(extras, libEntries...)

	return apkzip.Repackage(templateAPK, unsignedAPK, replacements, extras)
}

func readTemplateMetadata(templateAPK string) (manifest []byte, mipmapEntries []string, err error) {
	zr, err := zip.OpenReader(templateAPK)
	if err != nil {
		return nil, nil, fmt.Errorf("open template APK %s: %w", templateAPK, err)
	}
	defer zr.Close()

	for _, f := range zr.File {
		if f.Name == "AndroidManifest.xml" {
			rc, err := f.Open()
			if err != nil {
				return nil, nil, fmt.Errorf("open AndroidManifest.xml: %w", err)
			}
			manifest, err = io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return nil, nil, fmt.Errorf("read AndroidManifest.xml: %w", err)
			}
		}
		if strings.HasPrefix(f.Name, "res/mipmap-") && strings.HasSuffix(strings.ToLower(f.Name), ".png") {
			mipmapEntries = append(mipmapEntries, f.Name)
		}
	}
	if len(manifest) == 0 {
		return nil, nil, fmt.Errorf("template APK %s missing AndroidManifest.xml", templateAPK)
	}
	return manifest, mipmapEntries, nil
}

func collectBundleEntries(files []config.FileSpec) ([]apkzip.Entry, string, error) {
	byRel := make(map[string][]byte)
	for _, spec := range files {
		info, err := os.Stat(spec.Src)
		if err != nil {
			return nil, "", fmt.Errorf("stat bundle src %s: %w", spec.Src, err)
		}
		if !info.IsDir() {
			data, err := os.ReadFile(spec.Src)
			if err != nil {
				return nil, "", fmt.Errorf("read bundle file %s: %w", spec.Src, err)
			}
			byRel[filepath.ToSlash(spec.Dest)] = data
			continue
		}
		err = filepath.WalkDir(spec.Src, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				if skipCopyDirNames[name] {
					return filepath.SkipDir
				}
				return nil
			}
			if name == ".DS_Store" || strings.EqualFold(filepath.Ext(name), ".pyc") {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("symlinks are not supported in runtime.files: %s", p)
			}
			rel, err := filepath.Rel(spec.Src, p)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			byRel[path.Join(filepath.ToSlash(spec.Dest), filepath.ToSlash(rel))] = data
			return nil
		})
		if err != nil {
			return nil, "", fmt.Errorf("walk bundle dir %s: %w", spec.Src, err)
		}
	}

	paths := make([]string, 0, len(byRel))
	for rel := range byRel {
		paths = append(paths, rel)
	}
	sort.Strings(paths)

	h := sha256.New()
	var lenBuf [8]byte
	entries := make([]apkzip.Entry, 0, len(paths))
	for _, rel := range paths {
		data := byRel[rel]
		h.Write([]byte(rel))
		h.Write([]byte{0})
		binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(data)))
		h.Write(lenBuf[:])
		h.Write(data)
		entries = append(entries, apkzip.Entry{
			Name: path.Join("assets/bundle", rel),
			Data: data,
		})
	}
	return entries, hex.EncodeToString(h.Sum(nil)), nil
}

func collectLibEntries(libs []string, arch string, alpine bool) ([]apkzip.Entry, error) {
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
	entries := make([]apkzip.Entry, 0, len(libs))
	for _, lib := range libs {
		base := filepath.Base(lib)
		if reserved[base] {
			return nil, fmt.Errorf("runtime.libs %q collides with reserved library", base)
		}
		if seen[base] {
			return nil, fmt.Errorf("runtime.libs contains duplicate library %q", base)
		}
		seen[base] = true
		data, err := os.ReadFile(lib)
		if err != nil {
			return nil, fmt.Errorf("read runtime lib %s: %w", base, err)
		}
		entries = append(entries, apkzip.Entry{
			Name:  path.Join("lib", arch, base),
			Data:  data,
			Store: true,
			Align: 4096,
		})
	}
	return entries, nil
}

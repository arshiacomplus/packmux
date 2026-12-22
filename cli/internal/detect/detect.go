package detect

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/arshiacomplus/packmux/internal/config"
)

const elfMachineARM = 0x00B7

var (
	defaultKeys      = []string{"UP", "DOWN", "LEFT", "RIGHT", "ENTER", "ESC", "TAB", "CTRL+C"}
	majorVerSuffixRe = regexp.MustCompile(`^v\d+$`)
	pyImportRe       = regexp.MustCompile(`^\s*(?:import\s+([A-Za-z_][A-Za-z0-9_]*)|from\s+([A-Za-z_][A-Za-z0-9_]*)(?:\.[A-Za-z_][A-Za-z0-9_]*)*\s+import\b)`)
	pyMainGuardRe    = regexp.MustCompile(`if\s+__name__\s*==\s*["']__main__["']\s*:`)
	reqSplitRe       = regexp.MustCompile(`[<>=!~;\[\s]`)
	tomlStringRe     = regexp.MustCompile(`"([^"]+)"|'([^']+)'`)
	pingCmdRe        = regexp.MustCompile(`(?i)(?:^|[\s"'(\[])ping\s+-[a-z0-9]|["']ping\s+`)
	pkgNameRe        = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
	pipPkgRe         = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	shellTools       = []string{"curl", "wget", "jq", "openssl", "git", "unzip"}
	skipBundleNames  = map[string]bool{
		".git": true, "__pycache__": true, ".venv": true, "venv": true,
		"node_modules": true, "dist": true, "packmux.yaml": true, "packmux.yml": true,
	}
	skipPlatformDirs = map[string]bool{
		"windows": true, "win32": true, "win64": true,
		"macos": true, "darwin": true, "osx": true,
	}
	skipTestDirs = map[string]bool{
		"test": true, "tests": true,
	}
	lintExtensions = map[string]bool{
		".go": true, ".rs": true, ".py": true, ".sh": true,
		".js": true, ".ts": true, ".mjs": true, ".cjs": true,
	}
)

type Warning struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

type Result struct {
	Stack          string        `json:"stack"`
	Config         config.Config `json:"config"`
	AlpinePackages []string      `json:"alpine_packages,omitempty"`
	PipPackages    []string      `json:"pip_packages,omitempty"`
	Warnings       []Warning     `json:"warnings,omitempty"`
	NextSteps      []string      `json:"next_steps,omitempty"`
}

func Detect(dir string) (*Result, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve dir %s: %w", dir, err)
	}

	var res *Result
	switch {
	case isFile(filepath.Join(absDir, "go.mod")):
		res, err = detectGo(absDir)
	case isFile(filepath.Join(absDir, "Cargo.toml")):
		res, err = detectRust(absDir)
	case isFile(filepath.Join(absDir, "requirements.txt")) || isFile(filepath.Join(absDir, "pyproject.toml")):
		res, err = detectPython(absDir)
	case isFile(filepath.Join(absDir, "package.json")):
		res, err = detectNode(absDir)
	case len(topLevelByExt(absDir, ".py")) > 0:
		res, err = detectPython(absDir)
	case len(topLevelByExt(absDir, ".sh")) > 0:
		res, err = detectShell(absDir)
	case len(topLevelByExt(absDir, ".go")) > 0:
		res, err = detectGo(absDir)
	default:
		return nil, fmt.Errorf("no supported project detected in %s", absDir)
	}
	if err != nil {
		return nil, err
	}

	res.Warnings = scanWarnings(absDir)
	return res, nil
}

func baseConfig(name, id, version string) config.Config {
	return config.Config{
		App: config.AppConfig{
			Name:    name,
			ID:      id,
			Version: version,
		},
		Runtime: config.RuntimeConfig{
			Arch: "arm64-v8a",
			Args: []string{},
			Env:  map[string]string{"TERM": "xterm-256color"},
		},
		UI: config.UIConfig{
			Bg:     "#1C1B1A",
			Fg:     "#ECE6DC",
			Accent: "#D89A7A",
			Keys:   append([]string(nil), defaultKeys...),
		},
	}
}

func detectGo(dir string) (*Result, error) {
	module := ""
	if raw, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[0] == "module" {
				module = strings.Trim(fields[1], `"`)
				break
			}
		}
	}

	name := filepath.Base(dir)
	if module != "" {
		parts := strings.Split(module, "/")
		last := parts[len(parts)-1]
		if majorVerSuffixRe.MatchString(last) && len(parts) > 1 {
			last = parts[len(parts)-2]
		}
		if last != "" {
			name = last
		}
	}
	slug := SanitizeSlug(name)
	id := moduleToPackageID(module, slug)

	cfg := baseConfig(name, id, "0.1.0")
	cfg.Runtime.Mode = "bundled"

	var next []string
	if existing := findAArch64ELF(dir); existing != "" {
		cfg.Runtime.Entry = "./" + existing
	} else {
		entryName := slug + "-arm64"
		cfg.Runtime.Entry = "./" + entryName
		next = append(next, fmt.Sprintf("GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags=\"-s -w\" -o %s .", entryName))
	}
	next = append(next, "packmux build")

	return &Result{Stack: "go", Config: cfg, NextSteps: next}, nil
}

func detectRust(dir string) (*Result, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "Cargo.toml"))
	if err != nil {
		return nil, err
	}
	name := filepath.Base(dir)
	version := "0.1.0"
	inPackage := false
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inPackage = trimmed == "[package]"
			continue
		}
		if !inPackage {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k == "name" && v != "" {
			name = v
		} else if k == "version" && v != "" {
			version = v
		}
	}

	slug := SanitizeSlug(name)
	cfg := baseConfig(name, "io.packmux."+slug, version)
	cfg.Runtime.Mode = "bundled"

	var next []string
	muslRel := filepath.Join("target", "aarch64-unknown-linux-musl", "release", name)
	switch {
	case isAArch64ELF(filepath.Join(dir, muslRel)):
		cfg.Runtime.Entry = "./" + filepath.ToSlash(muslRel)
	case findAArch64ELF(dir) != "":
		cfg.Runtime.Entry = "./" + findAArch64ELF(dir)
	default:
		cfg.Runtime.Entry = "./" + filepath.ToSlash(muslRel)
		next = append(next, "cargo build --release --target aarch64-unknown-linux-musl")
	}
	next = append(next, "packmux build")

	return &Result{Stack: "rust", Config: cfg, NextSteps: next}, nil
}

func detectPython(dir string) (*Result, error) {
	entryRel, err := detectPythonEntry(dir)
	if err != nil {
		return nil, err
	}
	localMods := collectLocalPythonModules(dir)
	deps := collectPythonDeps(dir, localMods)

	apkSet := map[string]bool{
		"python3":         true,
		"ca-certificates": true,
	}
	pipSet := map[string]bool{}
	for _, dep := range deps {
		norm := normalizePyName(dep)
		if norm == "" || localMods[strings.ReplaceAll(norm, "-", "_")] || pyStdlib[strings.ReplaceAll(norm, "-", "_")] {
			continue
		}
		if apkPkg, ok := alpinePyMap[norm]; ok {
			apkSet[apkPkg] = true
			continue
		}
		pipSet[dep] = true
	}

	pipPkgs := sortedKeys(pipSet)
	var validPip []string
	for _, pkg := range pipPkgs {
		if pipPkgRe.MatchString(pkg) {
			validPip = append(validPip, pkg)
		}
	}
	pipPkgs = validPip
	var setup []string
	if len(pipPkgs) > 0 {
		apkSet["py3-pip"] = true
		setup = append(setup, "pip3 install --no-cache-dir --break-system-packages "+strings.Join(pipPkgs, " "))
	}
	alpinePkgs := sortedKeys(apkSet)

	name := filepath.Base(dir)
	cfg := baseConfig(name, "io.packmux."+SanitizeSlug(name), "0.1.0")
	cfg.Runtime.Mode = "alpine"
	cfg.Runtime.Files = collectBundleFiles(dir)
	cfg.Runtime.Alpine = &config.AlpineConfig{
		Packages: alpinePkgs,
		Setup:    setup,
		Cmd:      []string{"python3", "/app/" + entryRel},
	}

	return &Result{
		Stack:          "python",
		Config:         cfg,
		AlpinePackages: alpinePkgs,
		PipPackages:    pipPkgs,
		NextSteps:      []string{"packmux build"},
	}, nil
}

func detectPythonEntry(dir string) (string, error) {
	for _, preferred := range []string{"main.py", "app.py", "cli.py"} {
		if isFile(filepath.Join(dir, preferred)) {
			return preferred, nil
		}
	}
	topPy := topLevelByExt(dir, ".py")
	if len(topPy) == 1 {
		return topPy[0], nil
	}
	for _, rel := range topPy {
		if fileMatches(filepath.Join(dir, rel), pyMainGuardRe) {
			return rel, nil
		}
	}
	if len(topPy) > 0 {
		return topPy[0], nil
	}
	var fallback string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && shouldSkipPyImportDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(d.Name()) != ".py" {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if fallback == "" {
			fallback = rel
		}
		if fileMatches(p, pyMainGuardRe) {
			fallback = rel
			return fs.SkipAll
		}
		return nil
	})
	if fallback == "" {
		return "", errors.New("python project detected but no .py entrypoint found")
	}
	return fallback, nil
}

func collectLocalPythonModules(dir string) map[string]bool {
	mods := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return mods
	}
	for _, e := range entries {
		name := e.Name()
		if skipBundleNames[name] {
			continue
		}
		if e.IsDir() {
			if isFile(filepath.Join(dir, name, "__init__.py")) {
				mods[strings.ToLower(name)] = true
			}
		} else if filepath.Ext(name) == ".py" {
			mods[strings.ToLower(strings.TrimSuffix(name, ".py"))] = true
		}
	}
	return mods
}

func collectPythonDeps(dir string, localMods map[string]bool) []string {
	depSet := map[string]bool{}

	if raw, err := os.ReadFile(filepath.Join(dir, "requirements.txt")); err == nil {
		for _, dep := range parseRequirements(string(raw)) {
			depSet[dep] = true
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "pyproject.toml")); err == nil {
		for _, dep := range parsePyprojectDeps(string(raw)) {
			depSet[dep] = true
		}
	}

	// Scan imports across .py files as fallback or supplement when manifests omit runtime deps.
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if shouldSkipPyImportDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(d.Name()) != ".py" {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			m := pyImportRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			mod := m[1]
			if mod == "" {
				mod = m[2]
			}
			low := strings.ToLower(mod)
			if pyStdlib[low] || localMods[low] {
				continue
			}
			depSet[low] = true
		}
		return nil
	})

	return sortedKeys(depSet)
}

func parseRequirements(content string) []string {
	var deps []string
	for _, line := range strings.Split(content, "\n") {
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-") {
			continue
		}
		name := reqSplitRe.Split(line, 2)[0]
		if name != "" {
			deps = append(deps, strings.ToLower(name))
		}
	}
	return deps
}

func parsePyprojectDeps(content string) []string {
	var deps []string
	inProject := false
	inDeps := false
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if idx := strings.IndexByte(trimmed, '#'); idx >= 0 {
			trimmed = strings.TrimSpace(trimmed[:idx])
		}
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") && !inDeps {
			inProject = trimmed == "[project]"
			continue
		}
		if !inProject {
			continue
		}
		if !inDeps {
			k, v, ok := strings.Cut(trimmed, "=")
			if ok && strings.TrimSpace(k) == "dependencies" {
				inDeps = true
				trimmed = strings.TrimSpace(v)
			} else {
				continue
			}
		}
		if inDeps {
			for _, m := range tomlStringRe.FindAllStringSubmatch(trimmed, -1) {
				spec := m[1]
				if spec == "" {
					spec = m[2]
				}
				name := reqSplitRe.Split(strings.TrimSpace(spec), 2)[0]
				if name != "" {
					deps = append(deps, strings.ToLower(name))
				}
			}
			if strings.Contains(trimmed, "]") {
				inDeps = false
			}
		}
	}
	return deps
}

func detectNode(dir string) (*Result, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, err
	}
	var pkg struct {
		Name         string            `json:"name"`
		Version      string            `json:"version"`
		Main         string            `json:"main"`
		Bin          json.RawMessage   `json:"bin"`
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return nil, fmt.Errorf("parse package.json: %w", err)
	}

	name := strings.TrimSpace(pkg.Name)
	if name == "" {
		name = filepath.Base(dir)
	} else if idx := strings.LastIndex(name, "/"); idx >= 0 {
		name = name[idx+1:]
	}
	version := strings.TrimSpace(pkg.Version)
	if version == "" {
		version = "0.1.0"
	}

	entry := strings.TrimPrefix(strings.TrimSpace(pkg.Main), "./")
	if len(pkg.Bin) > 0 {
		var binStr string
		if json.Unmarshal(pkg.Bin, &binStr) == nil && binStr != "" {
			entry = strings.TrimPrefix(binStr, "./")
		} else {
			var binMap map[string]string
			if json.Unmarshal(pkg.Bin, &binMap) == nil && len(binMap) > 0 {
				var keys []string
				for k := range binMap {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				entry = strings.TrimPrefix(binMap[keys[0]], "./")
			}
		}
	}
	if entry == "" {
		entry = "index.js"
	}

	alpinePkgs := []string{"ca-certificates", "nodejs", "npm"}
	var setup []string
	if len(pkg.Dependencies) > 0 {
		setup = append(setup, "npm install --omit=dev")
	}

	cfg := baseConfig(name, "io.packmux."+SanitizeSlug(name), version)
	cfg.Runtime.Mode = "alpine"
	cfg.Runtime.Files = collectBundleFiles(dir)
	cfg.Runtime.Alpine = &config.AlpineConfig{
		Packages: alpinePkgs,
		Setup:    setup,
		Cmd:      []string{"node", "/app/" + filepath.ToSlash(entry)},
	}

	return &Result{
		Stack:          "node",
		Config:         cfg,
		AlpinePackages: alpinePkgs,
		NextSteps:      []string{"packmux build"},
	}, nil
}

func detectShell(dir string) (*Result, error) {
	scripts := topLevelByExt(dir, ".sh")
	entry := scripts[0]
	for _, preferred := range []string{"main.sh", "run.sh", "start.sh"} {
		if isFile(filepath.Join(dir, preferred)) {
			entry = preferred
			break
		}
	}

	apkSet := map[string]bool{"bash": true}
	for _, rel := range scripts {
		data, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			continue
		}
		text := string(data)
		for _, tool := range shellTools {
			re := regexp.MustCompile(`\b` + regexp.QuoteMeta(tool) + `\b`)
			if re.MatchString(text) {
				apkSet[tool] = true
			}
		}
	}
	if apkSet["curl"] || apkSet["wget"] || apkSet["git"] {
		apkSet["ca-certificates"] = true
	}
	alpinePkgs := sortedKeys(apkSet)

	name := filepath.Base(dir)
	cfg := baseConfig(name, "io.packmux."+SanitizeSlug(name), "0.1.0")
	cfg.Runtime.Mode = "alpine"
	cfg.Runtime.Files = collectBundleFiles(dir)
	cfg.Runtime.Alpine = &config.AlpineConfig{
		Packages: alpinePkgs,
		Cmd:      []string{"bash", "/app/" + entry},
	}

	return &Result{
		Stack:          "shell",
		Config:         cfg,
		AlpinePackages: alpinePkgs,
		NextSteps:      []string{"packmux build"},
	}, nil
}

func collectBundleFiles(dir string) []config.FileSpec {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []config.FileSpec
	for _, e := range entries {
		name := e.Name()
		if skipBundleNames[name] || (e.IsDir() && skipPlatformDirs[strings.ToLower(name)]) || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext == ".apk" || ext == ".idsig" || ext == ".keystore" || ext == ".pyc" {
			continue
		}
		files = append(files, config.FileSpec{
			Src:  "./" + name,
			Dest: name,
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Dest < files[j].Dest })
	return files
}

func scanWarnings(dir string) []Warning {
	var warnings []Warning
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if shouldSkipBundleDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !lintExtensions[strings.ToLower(filepath.Ext(d.Name()))] {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 2*1024*1024 {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			rel = p
		}
		rel = filepath.ToSlash(rel)

		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()

		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		lineNo := 0
		for scanner.Scan() {
			lineNo++
			line := scanner.Text()
			switch {
			case strings.Contains(line, "/data/data/com.termux"):
				warnings = append(warnings, Warning{rel, lineNo, "termux-path", "hardcoded Termux path; use $HOME or a relative path"})
			case strings.Contains(line, "pkg install"):
				warnings = append(warnings, Warning{rel, lineNo, "termux-pkg", "Termux pkg install command; move dependencies to runtime.alpine.packages"})
			case strings.Contains(line, "/sdcard") || strings.Contains(line, "/storage/emulated/0"):
				warnings = append(warnings, Warning{rel, lineNo, "external-storage", "hardcoded external storage path; fallback to $HOME or cwd (/app in alpine mode)"})
			case pingCmdRe.MatchString(line):
				warnings = append(warnings, Warning{rel, lineNo, "raw-ping", "raw ping command may fail without root; prefer unprivileged ICMP or TCP/UDP probes"})
			}
		}
		return nil
	})
	return warnings
}

func shouldSkipBundleDir(name string) bool {
	return skipBundleNames[name] || skipPlatformDirs[strings.ToLower(name)]
}

func shouldSkipPyImportDir(name string) bool {
	return shouldSkipBundleDir(name) || skipTestDirs[strings.ToLower(name)]
}

func SanitizeSlug(raw string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range strings.ToLower(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevUnderscore = false
		default:
			if b.Len() > 0 && !prevUnderscore {
				b.WriteByte('_')
				prevUnderscore = true
			}
		}
	}
	slug := strings.Trim(b.String(), "_")
	if slug == "" {
		return "app"
	}
	if slug[0] >= '0' && slug[0] <= '9' {
		return "app_" + slug
	}
	return slug
}

func moduleToPackageID(module, fallbackSlug string) string {
	parts := strings.Split(module, "/")
	if len(parts) >= 2 && strings.Contains(parts[0], ".") {
		hostParts := strings.Split(parts[0], ".")
		var segs []string
		for i := len(hostParts) - 1; i >= 0; i-- {
			segs = append(segs, SanitizeSlug(hostParts[i]))
		}
		for _, p := range parts[1:] {
			if majorVerSuffixRe.MatchString(p) {
				continue
			}
			segs = append(segs, SanitizeSlug(p))
		}
		candidate := strings.Join(segs, ".")
		if pkgNameRe.MatchString(candidate) {
			return candidate
		}
	}
	return "io.packmux." + fallbackSlug
}

func normalizePyName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	return strings.ReplaceAll(s, "_", "-")
}

func findAArch64ELF(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if isAArch64ELF(filepath.Join(dir, e.Name())) {
			return e.Name()
		}
	}
	return ""
}

func isAArch64ELF(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [20]byte
	if n, err := f.Read(hdr[:]); err != nil || n < len(hdr) {
		return false
	}
	return string(hdr[0:4]) == "\x7fELF" && hdr[4] == 2 && hdr[5] == 1 && binary.LittleEndian.Uint16(hdr[18:20]) == elfMachineARM
}

func topLevelByExt(dir, ext string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.ToLower(filepath.Ext(e.Name())) == ext {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func fileMatches(path string, re *regexp.Regexp) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return re.Match(data)
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

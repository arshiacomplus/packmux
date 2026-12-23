package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/arshiacomplus/packmux/internal/builder"
	"github.com/arshiacomplus/packmux/internal/config"
	"github.com/arshiacomplus/packmux/internal/detect"
	"github.com/arshiacomplus/packmux/internal/signer"
	"github.com/arshiacomplus/packmux/internal/template"
	"gopkg.in/yaml.v3"
)

const schemaHeader = "# yaml-language-server: $schema=https://raw.githubusercontent.com/arshiacomplus/packmux/main/schema/packmux.schema.json\n"

var version = "dev"

type initJSONOutput struct {
	Stack          string           `json:"stack,omitempty"`
	Written        bool             `json:"written"`
	ConfigPath     string           `json:"config_path"`
	YAML           string           `json:"yaml"`
	AlpinePackages []string         `json:"alpine_packages,omitempty"`
	PipPackages    []string         `json:"pip_packages,omitempty"`
	Warnings       []detect.Warning `json:"warnings,omitempty"`
	NextSteps      []string         `json:"next_steps,omitempty"`
}

type doctorToolStatus struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Optional bool   `json:"optional,omitempty"`
	Path     string `json:"path,omitempty"`
	Note     string `json:"note,omitempty"`
}

type doctorTemplateStatus struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Path   string `json:"path,omitempty"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type doctorJSONOutput struct {
	OK       bool                 `json:"ok"`
	Tools    []doctorToolStatus   `json:"tools"`
	Template doctorTemplateStatus `json:"template"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "packmux: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: packmux <init|build|keygen|doctor|version> [options]")
	}
	switch args[0] {
	case "version":
		fmt.Println(version)
		return nil
	case "init":
		return runInit(args[1:])
	case "build":
		return runBuild(args[1:])
	case "keygen":
		return runKeygen(args[1:])
	case "doctor":
		return runDoctor(args[1:])
	default:
		return fmt.Errorf("unknown command %q (expected init, build, keygen, doctor, or version)", args[0])
	}
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	nameFlag := fs.String("name", "", "app launcher name (default: directory name)")
	idFlag := fs.String("id", "", "Android package ID (default: io.packmux.<dir>)")
	entryFlag := fs.String("entry", "", "path to arm64-v8a ELF binary (default: ./<dir>-arm64)")
	auto := fs.Bool("auto", false, "detect project stack and generate packmux.yaml")
	dryRun := fs.Bool("dry-run", false, "print generated config without writing packmux.yaml")
	force := fs.Bool("force", false, "overwrite existing packmux.yaml")
	jsonOut := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	outPath := "packmux.yaml"
	if !*dryRun && !*force {
		if _, err := os.Stat(outPath); err == nil {
			return errors.New("packmux.yaml already exists (pass --force to overwrite)")
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stat %s: %w", outPath, err)
		}
	}

	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}

	var cfg config.Config
	var det *detect.Result
	if *auto {
		det, err = detect.Detect(cwd)
		if err != nil {
			return err
		}
		cfg = det.Config
		if v := strings.TrimSpace(*nameFlag); v != "" {
			cfg.App.Name = v
		}
		if v := strings.TrimSpace(*idFlag); v != "" {
			cfg.App.ID = v
		}
		if v := strings.TrimSpace(*entryFlag); v != "" {
			if cfg.Runtime.Mode == "alpine" {
				return errors.New("--entry cannot be used with detected alpine mode")
			}
			cfg.Runtime.Entry = v
		}
	} else {
		dirName := strings.TrimSpace(filepath.Base(cwd))
		if dirName == "" || dirName == "." || dirName == string(filepath.Separator) {
			dirName = "app"
		}
		slug := detect.SanitizeSlug(dirName)

		name := strings.TrimSpace(*nameFlag)
		if name == "" {
			name = dirName
		}
		id := strings.TrimSpace(*idFlag)
		if id == "" {
			id = "io.packmux." + slug
		}
		entry := strings.TrimSpace(*entryFlag)
		if entry == "" {
			entry = "./" + slug + "-arm64"
		}

		cfg = config.Config{
			App: config.AppConfig{
				Name:    name,
				ID:      id,
				Version: "0.1.0",
			},
			Runtime: config.RuntimeConfig{
				Mode:  "bundled",
				Arch:  "arm64-v8a",
				Entry: entry,
				Args:  []string{},
				Env:   map[string]string{"TERM": "xterm-256color"},
			},
			UI: config.UIConfig{
				Bg:     "#1C1B1A",
				Fg:     "#ECE6DC",
				Accent: "#D89A7A",
				Keys:   []string{"UP", "DOWN", "LEFT", "RIGHT", "ENTER", "ESC", "TAB", "CTRL+C"},
			},
		}
	}

	rawYAML, err := yaml.Marshal(&cfg)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", outPath, err)
	}
	fullYAML := schemaHeader + string(rawYAML)

	// Strictly round-trip parse generated YAML so unknown fields are never emitted.
	var checkCfg config.Config
	dec := yaml.NewDecoder(strings.NewReader(fullYAML))
	dec.KnownFields(true)
	if err := dec.Decode(&checkCfg); err != nil {
		return fmt.Errorf("generated config failed YAML validation: %w", err)
	}

	written := false
	if !*dryRun {
		if err := os.WriteFile(outPath, []byte(fullYAML), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", outPath, err)
		}
		written = true
		// Run full config.Load validation when all required files already exist on disk.
		if cfg.Runtime.Mode == "alpine" || fileExists(cfg.Runtime.Entry) {
			if _, err := config.Load(outPath); err != nil {
				return fmt.Errorf("generated %s failed validation: %w", outPath, err)
			}
		}
	}

	if *jsonOut {
		payload := initJSONOutput{
			Written:    written,
			ConfigPath: outPath,
			YAML:       fullYAML,
		}
		if det != nil {
			payload.Stack = det.Stack
			payload.AlpinePackages = det.AlpinePackages
			payload.PipPackages = det.PipPackages
			payload.Warnings = det.Warnings
			payload.NextSteps = det.NextSteps
		}
		return printJSON(payload)
	}

	if det != nil {
		fmt.Printf("detected: %s (mode: %s)\n", det.Stack, cfg.Runtime.Mode)
		if len(det.AlpinePackages) > 0 {
			fmt.Printf("alpine packages: %s\n", strings.Join(det.AlpinePackages, " "))
		}
		if len(det.PipPackages) > 0 {
			fmt.Printf("pip fallback: %s\n", strings.Join(det.PipPackages, " "))
		}
		for _, w := range det.Warnings {
			fmt.Printf("warn %s:%d [%s] %s\n", w.File, w.Line, w.Rule, w.Message)
		}
	}
	if written {
		fmt.Printf("created %s (%s)\n", outPath, cfg.App.ID)
	} else {
		fmt.Print(fullYAML)
	}
	if det != nil && len(det.NextSteps) > 0 {
		fmt.Println("next steps:")
		for _, step := range det.NextSteps {
			fmt.Printf("  %s\n", step)
		}
	}
	return nil
}

func runBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	cfgPath := fs.String("c", "packmux.yaml", "path to packmux.yaml")
	templatePath := fs.String("t", "", "path to template APK")
	outputPath := fs.String("o", "", "output APK path (default: <app.id>.apk)")
	ksPath := fs.String("keystore", "", "path to signing keystore (env: PACKMUX_KEYSTORE or PACKMUX_KEYSTORE_B64)")
	ksPass := fs.String("ks-pass", "", "keystore password (env: PACKMUX_KEYSTORE_PASS)")
	ksAlias := fs.String("ks-alias", "", "keystore key alias (env: PACKMUX_KEY_ALIAS)")
	ksKeyPass := fs.String("ks-key-pass", "", "key password (env: PACKMUX_KEY_PASS, defaults to keystore password)")

	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}

	tpl := *templatePath
	if tpl == "" {
		tpl, err = template.Resolve(version)
		if err != nil {
			return err
		}
	} else if _, err := os.Stat(tpl); err != nil {
		return fmt.Errorf("template APK %s: %w", tpl, err)
	}

	out := *outputPath
	if out == "" {
		out = cfg.App.ID + ".apk"
	}
	absOut, err := filepath.Abs(out)
	if err != nil {
		return fmt.Errorf("resolve output path: %w", err)
	}

	signOpts := signer.Options{
		Keystore: *ksPath,
		Pass:     *ksPass,
		Alias:    *ksAlias,
		KeyPass:  *ksKeyPass,
	}

	if err := builder.Build(cfg, tpl, absOut, version, signOpts); err != nil {
		return err
	}

	fmt.Printf("built %s (%s %s, %s)\n", out, cfg.App.ID, cfg.App.Version, cfg.Runtime.Arch)
	return nil
}

func runKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	outPath := fs.String("out", "release.pem", "output key path (.pem for pure-Go, or .keystore/.jks for legacy keytool)")
	keyType := fs.String("type", "rsa", "key type for .pem output: rsa or ecdsa")
	alias := fs.String("alias", "packmux", "keystore key alias (legacy .keystore/.jks only)")
	pass := fs.String("pass", "", "keystore password (legacy .keystore/.jks only; random if omitted)")
	dname := fs.String("dname", "CN=Packmux App,O=Packmux,C=US", "certificate distinguished name")
	printCI := fs.Bool("print-ci", false, "print base64 key and GitHub Secrets names")
	force := fs.Bool("force", false, "overwrite existing key")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ext := strings.ToLower(filepath.Ext(*outPath))
	if ext == ".keystore" || ext == ".jks" {
		generatedPass := false
		ksPass := *pass
		if ksPass == "" {
			var err error
			ksPass, err = signer.RandomPassword(24)
			if err != nil {
				return err
			}
			generatedPass = true
		}

		if err := signer.GenerateKeystore(*outPath, *alias, ksPass, *dname, *force); err != nil {
			return err
		}

		fmt.Printf("created keystore %s (alias: %s)\n", *outPath, *alias)
		if generatedPass {
			fmt.Printf("password: %s\n", ksPass)
		}
		if *printCI {
			raw, err := os.ReadFile(*outPath)
			if err != nil {
				return fmt.Errorf("read keystore %s: %w", *outPath, err)
			}
			fmt.Println("GitHub Secrets:")
			fmt.Printf("PACKMUX_KEYSTORE_B64=%s\n", base64.StdEncoding.EncodeToString(raw))
			fmt.Printf("PACKMUX_KEYSTORE_PASS=%s\n", ksPass)
			fmt.Printf("PACKMUX_KEY_ALIAS=%s\n", *alias)
			fmt.Printf("PACKMUX_KEY_PASS=%s\n", ksPass)
		}
		return nil
	}

	if err := signer.GeneratePEM(*outPath, *dname, *keyType, *force); err != nil {
		return err
	}
	fmt.Printf("created PEM key %s (%s)\n", *outPath, strings.ToLower(*keyType))
	if *printCI {
		raw, err := os.ReadFile(*outPath)
		if err != nil {
			return fmt.Errorf("read key %s: %w", *outPath, err)
		}
		fmt.Println("GitHub Secrets:")
		fmt.Printf("PACKMUX_KEYSTORE_B64=%s\n", base64.StdEncoding.EncodeToString(raw))
	}
	return nil
}

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	tools := []doctorToolStatus{
		{Name: "axml", OK: true, Path: "built-in", Note: "binary AndroidManifest.xml patcher"},
		{Name: "apkzip", OK: true, Path: "built-in", Note: "4-byte / 4096-byte aligned ZIP packager"},
		{Name: "apksig", OK: true, Path: "built-in", Note: "APK Signature Scheme v2 signer (RSA/ECDSA)"},
		{Name: "keygen", OK: true, Path: "built-in", Note: "PEM RSA-2048 / ECDSA P-256 generator"},
	}

	optional := []struct {
		name   string
		note   string
		lookup func() (string, error)
	}{
		{"adb", "optional (device install/testing)", func() (string, error) { return exec.LookPath("adb") }},
		{"apksigner", "optional (legacy .keystore/.jks/.p12 fallback)", func() (string, error) { return signer.FindBuildTool("apksigner") }},
		{"keytool", "optional (legacy .keystore/.jks generation)", func() (string, error) { return exec.LookPath("keytool") }},
	}
	for _, c := range optional {
		p, err := c.lookup()
		if err != nil {
			tools = append(tools, doctorToolStatus{Name: c.name, OK: false, Optional: true, Note: c.note})
			continue
		}
		tools = append(tools, doctorToolStatus{Name: c.name, OK: true, Optional: true, Path: p, Note: c.note})
	}
	tplStatus := checkTemplateStatus()

	if *jsonOut {
		return printJSON(doctorJSONOutput{
			OK:       true,
			Tools:    tools,
			Template: tplStatus,
		})
	}

	for _, t := range tools {
		switch {
		case t.OK && !t.Optional:
			fmt.Printf("[ok]       %-10s %s (%s)\n", t.Name, t.Path, t.Note)
		case t.OK && t.Optional:
			fmt.Printf("[ok]       %-10s %s (%s)\n", t.Name, t.Path, t.Note)
		default:
			fmt.Printf("[optional] %-10s not found — %s\n", t.Name, t.Note)
		}
	}
	switch tplStatus.Status {
	case "env":
		fmt.Printf("[ok]       %-10s %s (PACKMUX_TEMPLATE)\n", tplStatus.Name, tplStatus.Path)
	case "local":
		fmt.Printf("[ok]       %-10s %s (local)\n", tplStatus.Name, tplStatus.Path)
	case "cached":
		fmt.Printf("[ok]       %-10s %s (cached)\n", tplStatus.Name, tplStatus.Path)
	case "missing":
		fmt.Printf("[missing]  %-10s %s\n", tplStatus.Name, tplStatus.Error)
	default:
		if tplStatus.Error != "" {
			fmt.Printf("[info]     %-10s %s\n", tplStatus.Name, tplStatus.Error)
		} else {
			fmt.Printf("[info]     %-10s not cached (%s; auto-downloads on build)\n", tplStatus.Name, tplStatus.Path)
		}
	}
	return nil
}

func checkTemplateStatus() doctorTemplateStatus {
	if envPath := os.Getenv("PACKMUX_TEMPLATE"); envPath != "" {
		if fileExists(envPath) {
			return doctorTemplateStatus{Name: "template", OK: true, Path: envPath, Status: "env"}
		}
		return doctorTemplateStatus{
			Name:   "template",
			OK:     false,
			Path:   envPath,
			Status: "missing",
			Error:  "PACKMUX_TEMPLATE invalid: " + envPath,
		}
	}
	if local := template.FindLocal(); local != "" {
		return doctorTemplateStatus{Name: "template", OK: true, Path: local, Status: "local"}
	}
	cachePath, err := template.CachePath(version)
	if err != nil {
		return doctorTemplateStatus{Name: "template", OK: false, Status: "error", Error: err.Error()}
	}
	if fileExists(cachePath) {
		return doctorTemplateStatus{Name: "template", OK: true, Path: cachePath, Status: "cached"}
	}
	return doctorTemplateStatus{Name: "template", OK: false, Path: cachePath, Status: "not_cached"}
}

func printJSON(v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	return nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

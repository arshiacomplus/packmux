package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/arshiacomplus/packmux/internal/builder"
	"github.com/arshiacomplus/packmux/internal/config"
	"github.com/arshiacomplus/packmux/internal/signer"
	"github.com/arshiacomplus/packmux/internal/template"
	"gopkg.in/yaml.v3"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "packmux: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: packmux <init|build|doctor|version> [options]")
	}
	switch args[0] {
	case "version":
		fmt.Println(version)
		return nil
	case "init":
		return runInit(args[1:])
	case "build":
		return runBuild(args[1:])
	case "doctor":
		return runDoctor()
	default:
		return fmt.Errorf("unknown command %q (expected init, build, doctor, or version)", args[0])
	}
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	nameFlag := fs.String("name", "", "app launcher name (default: directory name)")
	idFlag := fs.String("id", "", "Android package ID (default: io.packmux.<dir>)")
	entryFlag := fs.String("entry", "", "path to arm64-v8a ELF binary (default: ./<dir>-arm64)")
	force := fs.Bool("force", false, "overwrite existing packmux.yaml")
	if err := fs.Parse(args); err != nil {
		return err
	}

	outPath := "packmux.yaml"
	if !*force {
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
	dirName := strings.TrimSpace(filepath.Base(cwd))
	if dirName == "" || dirName == "." || dirName == string(filepath.Separator) {
		dirName = "app"
	}
	slug := sanitizeSlug(dirName)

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

	cfg := config.Config{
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

	data, err := yaml.Marshal(&cfg)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", outPath, err)
	}
	if err := os.WriteFile(outPath, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", outPath, err)
	}

	fmt.Printf("created %s (%s)\n", outPath, id)
	return nil
}

func runBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	cfgPath := fs.String("c", "packmux.yaml", "path to packmux.yaml")
	templatePath := fs.String("t", "", "path to template APK")
	outputPath := fs.String("o", "", "output APK path (default: <app.id>.apk)")
	ksPath := fs.String("keystore", "", "path to signing keystore")
	ksPass := fs.String("ks-pass", "", "keystore password")
	ksAlias := fs.String("ks-alias", "", "keystore key alias")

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
	}

	if err := builder.Build(cfg, tpl, absOut, version, signOpts); err != nil {
		return err
	}

	fmt.Printf("built %s (%s %s, %s)\n", out, cfg.App.ID, cfg.App.Version, cfg.Runtime.Arch)
	return nil
}

func runDoctor() error {
	checks := []struct {
		name   string
		lookup func() (string, error)
	}{
		{"apktool", func() (string, error) { return exec.LookPath("apktool") }},
		{"keytool", func() (string, error) { return exec.LookPath("keytool") }},
		{"zipalign", func() (string, error) { return signer.FindBuildTool("zipalign") }},
		{"apksigner", func() (string, error) { return signer.FindBuildTool("apksigner") }},
	}

	missing := 0
	for _, c := range checks {
		p, err := c.lookup()
		if err != nil {
			fmt.Printf("[missing] %-10s %v\n", c.name, err)
			missing++
			continue
		}
		fmt.Printf("[ok]      %-10s %s\n", c.name, p)
	}

	printTemplateStatus()

	if missing > 0 {
		return fmt.Errorf("%d required tool(s) missing", missing)
	}
	return nil
}

func printTemplateStatus() {
	if envPath := os.Getenv("PACKMUX_TEMPLATE"); envPath != "" {
		if info, err := os.Stat(envPath); err == nil && !info.IsDir() {
			fmt.Printf("[ok]      %-10s %s (PACKMUX_TEMPLATE)\n", "template", envPath)
		} else {
			fmt.Printf("[missing] %-10s PACKMUX_TEMPLATE invalid: %s\n", "template", envPath)
		}
		return
	}
	if local := template.FindLocal(); local != "" {
		fmt.Printf("[ok]      %-10s %s (local)\n", "template", local)
		return
	}
	cachePath, err := template.CachePath(version)
	if err != nil {
		fmt.Printf("[info]    %-10s %v\n", "template", err)
		return
	}
	if info, err := os.Stat(cachePath); err == nil && !info.IsDir() {
		fmt.Printf("[ok]      %-10s %s (cached)\n", "template", cachePath)
		return
	}
	fmt.Printf("[info]    %-10s not cached (%s; auto-downloads on build)\n", "template", cachePath)
}

func sanitizeSlug(raw string) string {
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

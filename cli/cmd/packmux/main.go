package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/arshiacomplus/packmux/internal/builder"
	"github.com/arshiacomplus/packmux/internal/config"
	"github.com/arshiacomplus/packmux/internal/signer"
)

var version = "dev"

var templateRelPaths = []string{
	"template-app/app/build/outputs/apk/release/app-release-unsigned.apk",
	"template-app/app/build/outputs/apk/debug/app-debug.apk",
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "packmux: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: packmux <build|version> [options]")
	}
	if args[0] == "version" {
		fmt.Println(version)
		return nil
	}
	if args[0] != "build" {
		return errors.New("usage: packmux build [-c packmux.yaml] [-t template.apk] [-o output.apk] [--keystore path --ks-pass pass --ks-alias alias]")
	}

	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	cfgPath := fs.String("c", "packmux.yaml", "path to packmux.yaml")
	templatePath := fs.String("t", "", "path to template APK")
	outputPath := fs.String("o", "", "output APK path (default: <app.id>.apk)")
	ksPath := fs.String("keystore", "", "path to signing keystore")
	ksPass := fs.String("ks-pass", "", "keystore password")
	ksAlias := fs.String("ks-alias", "", "keystore key alias")

	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}

	tpl := *templatePath
	if tpl == "" {
		tpl, err = findTemplateAPK()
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

	if err := builder.Build(cfg, tpl, absOut, signOpts); err != nil {
		return err
	}

	fmt.Printf("built %s (%s %s, %s)\n", out, cfg.App.ID, cfg.App.Version, cfg.Runtime.Arch)
	return nil
}

func findTemplateAPK() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get working directory: %w", err)
	}
	for {
		for _, rel := range templateRelPaths {
			candidate := filepath.Join(dir, rel)
			if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
				return candidate, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("template APK not found (%s or %s); pass -t <template.apk>", templateRelPaths[0], templateRelPaths[1])
}

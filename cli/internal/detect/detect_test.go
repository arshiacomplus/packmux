package detect

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeFakeAArch64ELF(t *testing.T, path string) {
	t.Helper()
	var hdr [64]byte
	copy(hdr[0:4], "\x7fELF")
	hdr[4] = 2
	hdr[5] = 1
	hdr[6] = 1
	binary.LittleEndian.PutUint16(hdr[16:18], 2)
	binary.LittleEndian.PutUint16(hdr[18:20], elfMachineARM)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, hdr[:], 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestDetectGo(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module github.com/acme/cool-cli\n\ngo 1.22\n")
	writeFile(t, filepath.Join(dir, "main.go"), "package main\nfunc main() {}\n")

	res, err := Detect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stack != "go" || res.Config.Runtime.Mode != "bundled" {
		t.Fatalf("unexpected stack/mode: %+v", res)
	}
	if res.Config.App.ID != "com.github.acme.cool_cli" || res.Config.App.Name != "cool-cli" {
		t.Fatalf("unexpected app identity: %+v", res.Config.App)
	}
	if res.Config.Runtime.Entry != "./cool_cli-arm64" {
		t.Fatalf("unexpected entry: %q", res.Config.Runtime.Entry)
	}
	if len(res.NextSteps) == 0 || !strings.Contains(res.NextSteps[0], "GOARCH=arm64") {
		t.Fatalf("expected cross-compile hint, got %v", res.NextSteps)
	}

	writeFakeAArch64ELF(t, filepath.Join(dir, "prebuilt-arm64"))
	res, err = Detect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Config.Runtime.Entry != "./prebuilt-arm64" {
		t.Fatalf("expected prebuilt ELF to be chosen, got %q", res.Config.Runtime.Entry)
	}
}

func TestDetectRust(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "Cargo.toml"), "[package]\nname = \"my-tui\"\nversion = \"1.2.3\"\n")
	writeFile(t, filepath.Join(dir, "src", "main.rs"), "fn main() {}\n")

	res, err := Detect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stack != "rust" || res.Config.Runtime.Mode != "bundled" {
		t.Fatalf("unexpected stack/mode: %+v", res)
	}
	if res.Config.App.Name != "my-tui" || res.Config.App.Version != "1.2.3" {
		t.Fatalf("unexpected app metadata: %+v", res.Config.App)
	}
	if res.Config.Runtime.Entry != "./target/aarch64-unknown-linux-musl/release/my-tui" {
		t.Fatalf("unexpected entry: %q", res.Config.Runtime.Entry)
	}
	if !strings.Contains(strings.Join(res.NextSteps, "\n"), "aarch64-unknown-linux-musl") {
		t.Fatalf("expected rust cross-compile hint, got %v", res.NextSteps)
	}
}

func TestDetectPythonRequirementsAndWarnings(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "requirements.txt"), "# comment\nrequests>=2.31\nPyYAML\nicmplib==0.4\n")
	writeFile(t, filepath.Join(dir, "helper.py"), "def ok(): pass\n")
	writeFile(t, filepath.Join(dir, "tool.py"), strings.Join([]string{
		"import os",
		"import helper",
		"from alive_progress import alive_bar",
		"os.system('pkg install python')",
		"open('/storage/emulated/0/out.csv', 'w')",
		"open('/data/data/com.termux/files/usr/etc/bash.bashrc')",
		"os.system('ping -c 1 1.1.1.1')",
		"if __name__ == '__main__':",
		"    pass",
	}, "\n"))

	res, err := Detect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stack != "python" || res.Config.Runtime.Mode != "alpine" {
		t.Fatalf("unexpected stack/mode: %+v", res)
	}
	if !slices.Equal(res.Config.Runtime.Alpine.Cmd, []string{"python3", "/app/tool.py"}) {
		t.Fatalf("unexpected cmd: %v", res.Config.Runtime.Alpine.Cmd)
	}
	for _, want := range []string{"python3", "ca-certificates", "py3-requests", "py3-yaml", "py3-alive-progress", "py3-pip"} {
		if !slices.Contains(res.AlpinePackages, want) {
			t.Errorf("expected alpine package %q in %v", want, res.AlpinePackages)
		}
	}
	if !slices.Equal(res.PipPackages, []string{"icmplib"}) {
		t.Fatalf("unexpected pip fallback packages: %v", res.PipPackages)
	}
	if len(res.Config.Runtime.Alpine.Setup) != 1 || !strings.Contains(res.Config.Runtime.Alpine.Setup[0], "pip3 install --no-cache-dir --break-system-packages icmplib") {
		t.Fatalf("unexpected setup: %v", res.Config.Runtime.Alpine.Setup)
	}

	rules := map[string]bool{}
	for _, w := range res.Warnings {
		rules[w.Rule] = true
	}
	for _, r := range []string{"termux-pkg", "external-storage", "termux-path", "raw-ping"} {
		if !rules[r] {
			t.Errorf("expected warning rule %q, got %+v", r, res.Warnings)
		}
	}
}

func TestDetectPythonImportsOnlyFallback(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.py"), "import json\nimport rich\nfrom bs4 import BeautifulSoup\nfrom cryptography.hazmat import primitives\n")

	res, err := Detect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.PipPackages) != 0 {
		t.Fatalf("expected zero pip packages, got %v", res.PipPackages)
	}
	if slices.Contains(res.AlpinePackages, "py3-pip") {
		t.Fatalf("did not expect py3-pip when all deps map to py3-*: %v", res.AlpinePackages)
	}
	for _, want := range []string{"py3-rich", "py3-beautifulsoup4", "py3-cryptography"} {
		if !slices.Contains(res.AlpinePackages, want) {
			t.Errorf("missing %q in %v", want, res.AlpinePackages)
		}
	}
}

func TestDetectPythonSkipsPlatformAndTestDirs(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.py"), "import requests\n")
	writeFile(t, filepath.Join(dir, "windows", "gui.py"), "import customtkinter\nimport pyperclip\nopen('/sdcard/x')\n")
	writeFile(t, filepath.Join(dir, "MacOS", "helper.py"), "import pyobjc\n")
	writeFile(t, filepath.Join(dir, "tests", "test_app.py"), "import pytest\n")
	writeFile(t, filepath.Join(dir, "Test", "test_extra.py"), "import hypothesis\n")

	res, err := Detect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.PipPackages) != 0 {
		t.Fatalf("expected no pip fallback packages, got %v", res.PipPackages)
	}
	if !slices.Contains(res.AlpinePackages, "py3-requests") || slices.Contains(res.AlpinePackages, "py3-pip") {
		t.Fatalf("unexpected alpine packages: %v", res.AlpinePackages)
	}
	for _, f := range res.Config.Runtime.Files {
		low := strings.ToLower(f.Dest)
		if low == "windows" || low == "macos" {
			t.Fatalf("expected desktop dir %q excluded from runtime.files: %+v", f.Dest, res.Config.Runtime.Files)
		}
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("expected warnings inside windows/ to be ignored, got %+v", res.Warnings)
	}
}

func TestDetectNode(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"name":"@scope/cli-app","version":"2.0.0","bin":{"cli":"./bin/cli.js"},"dependencies":{"chalk":"^5.0.0"}}`)
	writeFile(t, filepath.Join(dir, "bin", "cli.js"), "console.log('hi')\n")

	res, err := Detect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stack != "node" || res.Config.App.Name != "cli-app" || res.Config.App.Version != "2.0.0" {
		t.Fatalf("unexpected node result: %+v", res)
	}
	if !slices.Equal(res.Config.Runtime.Alpine.Cmd, []string{"node", "/app/bin/cli.js"}) {
		t.Fatalf("unexpected cmd: %v", res.Config.Runtime.Alpine.Cmd)
	}
	if !slices.Equal(res.Config.Runtime.Alpine.Setup, []string{"npm install --omit=dev"}) {
		t.Fatalf("unexpected setup: %v", res.Config.Runtime.Alpine.Setup)
	}
}

func TestDetectShell(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "run.sh"), "#!/usr/bin/env bash\ncurl -s example.com | jq .\n")

	res, err := Detect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stack != "shell" || !slices.Equal(res.Config.Runtime.Alpine.Cmd, []string{"bash", "/app/run.sh"}) {
		t.Fatalf("unexpected shell result: %+v", res)
	}
	for _, want := range []string{"bash", "ca-certificates", "curl", "jq"} {
		if !slices.Contains(res.AlpinePackages, want) {
			t.Errorf("missing %q in %v", want, res.AlpinePackages)
		}
	}
}

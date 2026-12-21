# packmux

Package an `arm64-v8a` CLI or TUI binary—or an Alpine/Python app—into a standalone Android APK backed by Termux's `terminal-view`, without Gradle at pack time.

[![Release](https://img.shields.io/github/v/release/arshiacomplus/packmux?color=D89A7A&labelColor=272523)](https://github.com/arshiacomplus/packmux/releases)
[![CI](https://img.shields.io/github/actions/workflow/status/arshiacomplus/packmux/ci.yml?branch=main&color=9BB395&labelColor=272523)](https://github.com/arshiacomplus/packmux/actions/workflows/ci.yml)
[![License: GPLv3](https://img.shields.io/badge/license-GPLv3-E3C08D?labelColor=272523)](https://www.gnu.org/licenses/gpl-3.0)

<table>
  <tr>
    <td><img src="docs/demo.gif" alt="packmux build workflow" width="560"></td>
    <td><img src="docs/screenshot.png" alt="SysDash running on Android via packmux" width="210"></td>
  </tr>
</table>

## Modes

| | `bundled` (default) | `alpine` |
| --- | --- | --- |
| Best for | Static/native `arm64-v8a` binaries (Go, Rust, C) | Interpreted or packaged apps (Python, Node, shell) |
| `targetSdk` | `33` | `28` (required for `proot` exec in `$HOME/rootfs`) |
| Permissions | None | `android.permission.INTERNET` |
| Typical APK size | ~0.7–2 MB (template + binary) | ~0.85 MB + first-boot Alpine rootfs (~3.8 MB) |
| Runtime | Extracts `libpackmux_entry.so` and runs directly | Runs `proot` + Alpine 3.21; installs `packages` once on first boot |

## Quickstart

```bash
curl -fsSL https://raw.githubusercontent.com/arshiacomplus/packmux/main/install.sh | sh
packmux init
packmux build
```

Run `packmux doctor` to check required tools and template cache status. On first build outside the repo, `packmux` downloads `packmux-template.apk` (and `packmux-proot-arm64-v8a.tar.gz` for `alpine` mode) from GitHub Releases, verifies SHA-256 against `SHA256SUMS.txt`, and caches them under `<os.UserCacheDir()>/packmux/`.

## Commands

```text
packmux init [--auto] [--dry-run] [--json] [--name NAME] [--id ID] [--entry PATH] [--force]
packmux build [-c packmux.yaml] [-t template.apk] [-o output.apk] [--keystore path --ks-pass pass --ks-alias alias]
packmux doctor [--json]
packmux version
```

`packmux init --auto` detects Go, Rust, Python, Node.js, or shell projects offline, maps Python dependencies to native Alpine `py3-*` packages (falling back to `pip3` only for unmapped packages), emits read-only Android compatibility warnings, and writes a schema-validated `packmux.yaml`.

Template resolution when `-t` is omitted: `PACKMUX_TEMPLATE` → local `template-app/` build → `<cache>/packmux/<tag>/packmux-template.apk` → GitHub Release download.
`proot` resolution for `alpine`: `PACKMUX_PROOT_DIR` → `<cache>/packmux/proot-<arch>` → local `dist/proot-<arch>` → GitHub Release download.

## `packmux.yaml`

`bundled` mode:

```yaml
app:
  name: SysDash
  id: io.packmux.sysdash
  version: 0.2.0
  icon: ./icon.png         # optional; copied to mipmap-xxhdpi/ic_launcher.png

runtime:
  mode: bundled
  arch: arm64-v8a
  entry: ./sysdash-arm64   # ELF64 little-endian (EM_AARCH64)
  args: []                 # optional
  env:                     # HOME, TMPDIR, and LD_LIBRARY_PATH are set at runtime
    TERM: xterm-256color
  files:                   # optional; extracted into $HOME when bundle_hash changes
    - src: ./motd.txt
      dest: motd.txt       # optional; relative path under $HOME (defaults to basename)
  libs: []                 # optional; aarch64 lib*.so copied to nativeLibraryDir (0755)

ui:
  bg: "#1C1B1A"
  fg: "#ECE6DC"
  accent: "#D89A7A"
  keys: [UP, DOWN, LEFT, RIGHT, ENTER, ESC, TAB, CTRL+C]
```

`alpine` mode (omit `runtime.entry`):

```yaml
runtime:
  mode: alpine
  arch: arm64-v8a
  files:
    - src: ./main.py
      dest: main.py        # mounted at /app/main.py
  alpine:
    packages: [python3]    # optional; apk add --no-cache on first boot
    setup: []              # optional; shell commands run once on first boot
    cmd: [python3, /app/main.py]
```

Relative paths (`entry`, `files[].src`, `libs[]`, `icon`) are resolved relative to the directory containing `packmux.yaml`.

## Requirements

- `apktool` (in `PATH`)
- `zipalign` and `apksigner` (in `PATH` or `$ANDROID_HOME/build-tools/<latest>/`)
- `keytool` (in `PATH`; creates `~/.config/packmux/debug.keystore` once if `--keystore` is omitted)

## Editor & AI Agent Support

- Add `# yaml-language-server: $schema=https://raw.githubusercontent.com/arshiacomplus/packmux/main/schema/packmux.schema.json` to `packmux.yaml` for validation and autocompletion in VS Code, Neovim, and Zed.
- See [llms.txt](llms.txt) for a compact CLI/schema reference and [skills/packmux/SKILL.md](skills/packmux/SKILL.md) for a portable coding-agent skill.

## License

`packmux` and `template-app` are licensed under **GPLv3** (linking Termux's `terminal-emulator` and `terminal-view`). Binaries and scripts you package with `packmux` retain their own licenses.

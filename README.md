# packmux

Package an `arm64-v8a` CLI or TUI binary—or an Alpine/Python app—into a standalone Android APK backed by Termux's `terminal-view`. Single zero-dependency binary: no Java, no Gradle, no `apktool`, and no Android SDK required.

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
| Runtime | Extracts `libpackmux_entry.so` and runs directly | Runs `proot` + Alpine 3.21 (retry + configurable `alpine.mirror`); installs `packages` once on first boot |

Current target architecture support is `arm64-v8a` only.

## Quickstart

```bash
curl -fsSL https://raw.githubusercontent.com/arshiacomplus/packmux/main/install.sh | sh
packmux init --auto
packmux build
```

`packmux init --auto` detects Go, Rust, Python, Node.js, or shell projects offline, maps Python dependencies to native Alpine `py3-*` packages (falling back to `pip3` only for unmapped packages), emits read-only Android unrooted compatibility warnings, and writes a schema-headed `packmux.yaml`. Use `packmux init` without `--auto` for a blank template, or `packmux doctor` to check required tools and cache status.

On first build outside the repo, `packmux` downloads `packmux-template.apk` (and `packmux-proot-arm64-v8a.tar.gz` for `alpine` mode) from GitHub Releases, verifies SHA-256 against `SHA256SUMS.txt`, and caches them under `<os.UserCacheDir()>/packmux/`.

## Commands

```text
packmux init [--auto] [--dry-run] [--json] [--name NAME] [--id ID] [--entry PATH] [--force]
packmux build [-c packmux.yaml] [-t template.apk] [-o output.apk] [--keystore path --ks-pass pass --ks-alias alias --ks-key-pass pass]
packmux keygen [--out release.pem] [--type rsa|ecdsa] [--dname dn] [--print-ci] [--force]
packmux doctor [--json]
packmux version
```

Template resolution when `-t` is omitted: `PACKMUX_TEMPLATE` → local `template-app/` build → `<cache>/packmux/<tag>/packmux-template.apk` → GitHub Release download.
`proot` resolution for `alpine`: `PACKMUX_PROOT_DIR` → `<cache>/packmux/proot-<arch>` → local `dist/proot-<arch>` → GitHub Release download.

## `packmux.yaml`

`bundled` mode:

```yaml
app:
  name: SysDash
  id: io.packmux.sysdash
  version: 0.2.0
  version_code: 200        # optional int >= 1; auto-derived from semver app.version if omitted
  icon: ./icon.png         # optional; copied to mipmap-xxhdpi/ic_launcher.png

runtime:
  mode: bundled
  arch: arm64-v8a
  entry: ./sysdash-arm64   # ELF64 little-endian (EM_AARCH64)
  args: []                 # optional
  network: false           # optional; true grants INTERNET (defaults: false bundled, true alpine)
  share_text: false        # optional; true adds text/plain Share Sheet handler -> PACKMUX_SHARED_TEXT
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
  keys: [UP, DOWN, LEFT, RIGHT, ENTER, ESC, TAB, CTRL+C] # also supports CTRL, ALT (sticky), HOME, END, PGUP, PGDN, PASTE
```

When a session exits, a `Restart` / `Close` bar appears above the key bar. On Alpine bootstrap failure, `Retry` and `Reset Alpine` buttons let users recover without clearing app data.

`alpine` mode (omit `runtime.entry`):

```yaml
runtime:
  mode: alpine
  arch: arm64-v8a
  files:
    - src: ./main.py
      dest: main.py        # mounted at /app/main.py
  alpine:
    mirror: https://dl-cdn.alpinelinux.org/alpine # optional; used for /etc/apk/repositories and default rootfs_url
    packages: [python3]    # optional; apk add --no-cache on first boot (3 retries)
    setup: []              # optional; shell commands run once on first boot
    cmd: [python3, /app/main.py]
```

In `alpine` mode, `/.packmux_ready` stores a SHA-256 digest of `mirror + packages + setup`, so in-place APK upgrades automatically re-run `apk` and `setup` when those fields change.

Because `alpine` mode targets API `28` for SELinux `proot` compatibility, some OEM installers (such as Samsung OneUI) may warn that the app was built for an older version of Android. Tap **More details -> Install anyway** to proceed.

Relative paths (`entry`, `files[].src`, `libs[]`, `icon`) are resolved relative to the directory containing `packmux.yaml`.

## Release Signing

Generate a release PEM key in pure Go (no password or Java required; never commit private keys or put passwords in `packmux.yaml`):

```bash
packmux keygen --out release.pem --type ecdsa --print-ci
```

`packmux build` signs using APK Signature Scheme v2 in pure Go (RSA-2048 or ECDSA P-256), auto-generating `<cache>/packmux/debug.pem` when no release key is set. Checks flags first, then env vars (`PACKMUX_KEYSTORE` or `PACKMUX_KEYSTORE_B64`). Legacy `.keystore`/`.jks`/`.p12` files remain supported via optional `apksigner` / `keytool` fallback when `PACKMUX_KEYSTORE_PASS` (and optional `PACKMUX_KEY_ALIAS` / `PACKMUX_KEY_PASS`) are provided.

## GitHub Actions

No Java, `apktool`, or Android SDK setup is needed for PEM signing:

```yaml
- uses: arshiacomplus/packmux@v0.7.0
  id: pack
  env:
    PACKMUX_KEYSTORE_B64: ${{ secrets.PACKMUX_KEYSTORE_B64 }}
- run: ls -lh "${{ steps.pack.outputs.apk-path }}"
```

## Requirements

None for `packmux build` or `packmux keygen` (pure-Go AXML patcher, aligned ZIP packager, APK v2 signer, and PEM key generator).

Optional tools:
- `adb` (device install and testing)
- `apksigner` / `keytool` (only for legacy `.keystore`/`.jks`/`.p12` release keystores)

## Editor & AI Agent Support

- Add `# yaml-language-server: $schema=https://raw.githubusercontent.com/arshiacomplus/packmux/main/schema/packmux.schema.json` to `packmux.yaml` for validation and autocompletion in VS Code, Neovim, and Zed.
- See [llms.txt](llms.txt) for a compact CLI/schema reference, [skills/packmux/SKILL.md](skills/packmux/SKILL.md) for a portable coding-agent skill, and `--json` output on `packmux doctor` / `packmux init --auto`.

## License

`packmux` and `template-app` are licensed under **GPLv3** (linking Termux's `terminal-emulator` and `terminal-view`). Binaries and scripts you package with `packmux` retain their own licenses.

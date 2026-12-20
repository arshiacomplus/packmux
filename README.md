# packmux

Package an `arm64-v8a` CLI or TUI binary into a standalone Android APK backed by Termux's `terminal-view`, without invoking Gradle at pack time.

<img src="docs/screenshot.png" alt="SysDash running on Android via packmux" width="320">

## Requirements

- `apktool` (in `PATH`)
- `zipalign` and `apksigner` (in `PATH` or under `$ANDROID_HOME/build-tools/<latest>/`)
- `keytool` (in `PATH`, used once to create `~/.config/packmux/debug.keystore` if no `--keystore` is passed)

Run `packmux doctor` to verify all required tools and template cache status.

## Quickstart

```bash
curl -fsSL https://raw.githubusercontent.com/arshiacomplus/packmux/main/install.sh | sh
packmux init
packmux build
```

On first `packmux build` outside the repo, the matching `packmux-template.apk` is downloaded from GitHub Releases, verified against `SHA256SUMS.txt`, and cached at `<os.UserCacheDir()>/packmux/<tag>/packmux-template.apk` (`~/.cache/packmux/<tag>/packmux-template.apk` on Linux).

## Commands

```text
packmux init [--name NAME] [--id ID] [--entry PATH] [--force]
packmux build [-c packmux.yaml] [-t template.apk] [-o output.apk] [--keystore path --ks-pass pass --ks-alias alias]
packmux doctor
packmux version
```

Template resolution order when `-t` is omitted:
1. `PACKMUX_TEMPLATE` environment variable
2. Local repo build (`template-app/app/build/outputs/apk/release/app-release-unsigned.apk`, then `app-debug.apk`)
3. Cached APK at `<os.UserCacheDir()>/packmux/<tag>/packmux-template.apk`
4. Auto-download from GitHub Releases (using `latest` when `version == "dev"`) with SHA-256 verification

## `packmux.yaml`

```yaml
app:
  name: SysDash          # required; launcher label
  id: io.packmux.sysdash # required; reverse-DNS Android package ID
  version: 0.1.0         # required; versionName
  icon: ./icon.png       # optional; PNG copied to mipmap-xxhdpi/ic_launcher.png

runtime:
  mode: bundled          # bundled | alpine (default: bundled)
  arch: arm64-v8a        # default: arm64-v8a
  entry: ./sysdash-arm64 # required for bundled; verified as ELF64 LE (EM_AARCH64)
  args: []               # optional
  env:                   # optional; HOME, TMPDIR, and LD_LIBRARY_PATH are set at runtime
    TERM: xterm-256color
  files:                 # optional; extracted into $HOME when bundle_hash changes
    - src: ./motd.txt
      dest: motd.txt     # optional; relative path under $HOME (defaults to basename)
  libs: []               # optional; aarch64 lib*.so copied to nativeLibraryDir (0755)
  alpine:                # used when mode: alpine (omit runtime.entry)
    packages: [python3]  # optional; installed once via apk add --no-cache
    setup: []            # optional; shell commands run once inside Alpine on first boot
    cmd: [python3, /app/main.py] # required for alpine

ui:
  bg: "#1C1B1A"
  fg: "#ECE6DC"
  accent: "#D89A7A"
  keys: [UP, DOWN, LEFT, RIGHT, ENTER, ESC, TAB, CTRL+C]
```

Relative `entry`, `files[].src`, `libs[]`, and `icon` paths are resolved relative to the directory containing `packmux.yaml`.

### Runtime Modes

- **`bundled`** (default): targets SDK `33`, packages a native `arm64-v8a` binary as `libpackmux_entry.so`, and requires no extra permissions.
- **`alpine`**: targets SDK `28` and adds `android.permission.INTERNET` so `proot` can execute Alpine guest binaries in `$HOME/rootfs` and install packages on first boot. On first build, `packmux` auto-downloads and SHA-256 verifies `packmux-proot-arm64-v8a.tar.gz` into `<os.UserCacheDir()>/packmux/proot-arm64-v8a/` (override with `PACKMUX_PROOT_DIR`).

## Scope

- **v0.1–v0.3**: `arm64-v8a`, `bundled` mode (`runtime.files`, `runtime.libs`, `LD_LIBRARY_PATH`), and `alpine` mode (`proot` + Alpine 3.21 minirootfs).

## License

`packmux` and `template-app` are licensed under **GPLv3** (linking Termux's `terminal-emulator` and `terminal-view`). Binaries you bundle with `packmux` retain their own licenses.

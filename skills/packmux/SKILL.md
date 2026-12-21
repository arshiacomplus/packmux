---
name: packmux
description: Convert an existing CLI or TUI repository into a standalone Android APK using packmux v0.3.0 (bundled native arm64-v8a binary or proot Alpine runtime).
---

# Packaging a CLI/TUI App with `packmux`

Follow these four steps when packaging a repository into an Android APK with `packmux` v0.3.0. Do not modify `packmux` itself; write `packmux.yaml` in the target project directory.

## 1. Audit the Target Repository

Choose `runtime.mode` based on the project stack:

- **`go.mod`, `Cargo.toml`, `Makefile`/C/C++** → `runtime.mode: bundled`
  - Cross-compile a static `arm64-v8a` (`linux/arm64`) ELF64 little-endian binary (`EM_AARCH64`), e.g.:
    - Go: `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags="-s -w" -o app-arm64 .`
    - Rust: `cargo build --release --target aarch64-linux-musl`
  - Dynamically linked libraries (if any) must be named `lib*.so`, be `aarch64` ELF, and be listed in `runtime.libs`.
  - Keep `bundled` mode when possible: `targetSdk 33`, smaller APK, no extra permissions.
- **Python, Node.js, shell scripts, or Termux `install.sh` installers** → `runtime.mode: alpine`
  - List all required runtime files/directories in `runtime.files` (extracted into `$HOME`, bound as `/app` inside Alpine).
  - Do not set `runtime.entry` in `alpine` mode; set `runtime.alpine.cmd` instead.
  - Note: `alpine` mode targets SDK `28` and adds `android.permission.INTERNET` for first-boot Alpine 3.21 rootfs download and `apk add`.

## 2. Fix Unrooted Android Incompatibilities

Check the target source before building:

- **Dependencies (`alpine` mode)**: Check Alpine 3.21 `aarch64` packages first and prefer native `py3-*` / system packages in `alpine.packages` (e.g., `py3-cryptography`, `py3-psutil`, `py3-requests`, `py3-rich`, `py3-yaml`). Only use `alpine.setup` with `pip3 install --no-cache-dir --break-system-packages <pkg>` for pure-Python packages missing from Alpine repos.
- **Termux paths**: Replace or avoid `/data/data/com.termux/...`, `pkg install`, `termux-open-url`, and `termux-setup-storage`.
- **Storage writes**: Replace hardcoded `/sdcard/...` or `/storage/emulated/0/...` paths with a writable directory fallback such as `os.getcwd()` or `$HOME` (`/app` in `alpine` mode).
- **Network probes**: Raw ICMP sockets (`SOCK_RAW`) fail on unrooted Android. Use unprivileged ICMP (`SOCK_DGRAM` / `privileged=False`) or TCP/UDP probes.
- **Symlinks**: Avoid symlinks inside directories referenced by `runtime.files` (rejected by `packmux`).

## 3. Generate `packmux.yaml`

Place the schema header at line 1 and only use fields supported by `packmux` v0.3.0 (`ui` uses `bg`, `fg`, `accent`, `keys`; unknown keys fail fast):

### `bundled` template

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/arshiacomplus/packmux/main/schema/packmux.schema.json
app:
  name: My App
  id: io.example.myapp
  version: "0.1.0"

runtime:
  mode: bundled
  arch: arm64-v8a
  entry: ./app-arm64
  args: []
  env:
    TERM: xterm-256color

ui:
  bg: "#1C1B1A"
  fg: "#ECE6DC"
  accent: "#D89A7A"
  keys: [UP, DOWN, LEFT, RIGHT, ENTER, ESC, TAB, CTRL+C]
```

### `alpine` template

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/arshiacomplus/packmux/main/schema/packmux.schema.json
app:
  name: My Py App
  id: io.example.mypyapp
  version: "0.1.0"

runtime:
  mode: alpine
  arch: arm64-v8a
  files:
    - src: ./main.py
      dest: main.py
  alpine:
    packages:
      - python3
      - ca-certificates
    cmd:
      - python3
      - /app/main.py

ui:
  bg: "#1C1B1A"
  fg: "#ECE6DC"
  accent: "#D89A7A"
  keys: [UP, DOWN, ENTER, ESC, CTRL+C]
```

## 4. Build and Verify

```sh
packmux doctor
packmux build
```

Verify the generated `<app.id>.apk`:

```sh
aapt dump badging <app.id>.apk
apksigner verify <app.id>.apk
```

Confirm `targetSdkVersion` (`33` for `bundled`, `28` for `alpine`) and `INTERNET` permission (for `alpine`). If an Android device is connected via `adb`:

```sh
adb install -r <app.id>.apk
adb shell pm clear <app.id>
adb shell am start -W -n <app.id>/dev.packmux.MainActivity
adb logcat -d -s AndroidRuntime:E packmux:E
```

For `alpine` apps, clearing app data verifies first-boot rootfs download, package installation, and clean startup.

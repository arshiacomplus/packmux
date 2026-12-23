# Changelog

## v0.7.0

### Pure-Go APK Builder (`internal/axml` + `internal/apkzip`)
- Replaced `apktool` and `zipalign` with direct binary `AndroidManifest.xml` patching and 4-byte/4096-byte page-aligned ZIP repackaging.

### Pure-Go APK Signature Scheme v2 (`internal/apksig`) & PEM Keygen
- Replaced `apksigner` and `keytool` with built-in APK Signature Scheme v2 signing (RSA-2048 and ECDSA P-256).
- `packmux keygen` now defaults to `--out release.pem` (`--type rsa|ecdsa`) with zero external tools; auto-generated debug keys are stored at `<cache>/packmux/debug.pem`.
- Legacy `.keystore`/`.jks`/`.p12` files remain supported via optional `apksigner` / `keytool` fallback.

### Zero-Dependency CLI & Faster CI
- Warm builds drop from ~2s to ~40–65ms with no Java, `apktool`, or Android SDK required.
- Simplified `packmux doctor` to report built-in pure-Go components and treat `adb`, `apksigner`, and `keytool` as optional.
- Removed Java, `apktool`, and Android SDK setup steps from `action.yml`.

## v0.6.0

### Added
- Sticky `CTRL` and `ALT` modifiers in `ExtraKeysBar`, plus `HOME`, `END`, `PGUP`, `PGDN`, and `PASTE` keys in `ui.keys`.
- Compact `Restart` and `Close` bar above `ExtraKeysBar` when a terminal session exits.
- Android Share Sheet integration via `runtime.share_text: true`, registering a `text/plain` `ACTION_SEND` intent filter and passing shared text/URLs via `PACKMUX_SHARED_TEXT`.
- `Retry` and `Reset Alpine` recovery buttons on the Alpine bootstrap error screen.

### Docs
- Updated `README.md`, `llms.txt`, `skills/packmux/SKILL.md`, `action.yml`, and `schema/packmux.schema.json` for `v0.6.0`.
- Added a note explaining that `alpine` mode targets API `28` for SELinux `proot` compatibility, so OEM installers such as Samsung OneUI may prompt **More details -> Install anyway**.

## v0.5.1

### Fixed
- Pass keystore and key passwords to `apksigner` and `keytool` via environment variables instead of CLI arguments, and fail if signing options are set without a keystore.
- Track a SHA-256 digest of Alpine `mirror + packages + setup` in `/.packmux_ready` so in-place APK upgrades re-run changed packages or setup steps.
- Set `TMPDIR=/tmp` inside Alpine `proot` and guard `bootstrapAlpine` against concurrent Activity recreation.
- Patch `versionCode` in `apktool.yml` (with optional `app.version_code`, auto-derived from semver `app.version`).
- Skip `.git`, `__pycache__`, `.venv`, `venv`, `*.pyc`, and `.DS_Store` when copying nested `runtime.files` directories.
- Version the `proot` cache directory by release tag.

### Added
- Optional `runtime.network` boolean to request `android.permission.INTERNET` in `bundled` mode.

## v0.5.0

### Added
- `packmux keygen` (including `--print-ci`) and release keystore env var support (`PACKMUX_KEYSTORE`, `PACKMUX_KEYSTORE_B64`, `PACKMUX_KEYSTORE_PASS`, `PACKMUX_KEY_ALIAS`, `PACKMUX_KEY_PASS`).
- Configurable `runtime.alpine.mirror` and 3-attempt retry logic for Alpine rootfs downloads, `apk`, and `setup`.
- Reusable composite GitHub Action (`action.yml`).

## v0.4.0

### Added
- Deterministic offline project detection via `packmux init --auto` for Go, Rust, Python, Node.js, and shell projects, with native Alpine `py3-*` mapping and read-only Android compatibility warnings.
- Structured `--json` output for `packmux init` and `packmux doctor`.

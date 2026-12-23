# Changelog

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

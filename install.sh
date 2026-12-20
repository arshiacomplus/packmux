#!/bin/sh
set -eu

REPO="arshiacomplus/packmux"
BASE_URL="https://github.com/${REPO}/releases/latest/download"
INSTALL_DIR="${PACKMUX_INSTALL_DIR:-$HOME/.local/bin}"

detect_os() {
  case "$(uname -s)" in
    Linux) echo "linux" ;;
    Darwin) echo "darwin" ;;
    *)
      echo "packmux: unsupported OS: $(uname -s)" >&2
      exit 1
      ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    *)
      echo "packmux: unsupported architecture: $(uname -m)" >&2
      exit 1
      ;;
  esac
}

download() {
  url="$1"
  dest="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL -o "$dest" "$url"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$dest" "$url"
  else
    echo "packmux: curl or wget is required" >&2
    exit 1
  fi
}

sha256_file() {
  file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file" | awk '{print $1}'
  else
    echo "packmux: sha256sum or shasum is required" >&2
    exit 1
  fi
}

OS="$(detect_os)"
ARCH="$(detect_arch)"
ASSET="packmux-${OS}-${ARCH}"

if [ "$OS" = "darwin" ] && [ "$ARCH" = "amd64" ]; then
  echo "packmux: prebuilt binary not published for darwin/amd64; build from source" >&2
  exit 1
fi

TMPDIR_WORK="$(mktemp -d)"
trap 'rm -rf "$TMPDIR_WORK"' EXIT

echo "downloading ${ASSET}..."
download "${BASE_URL}/SHA256SUMS.txt" "${TMPDIR_WORK}/SHA256SUMS.txt"
download "${BASE_URL}/${ASSET}" "${TMPDIR_WORK}/${ASSET}"

EXPECTED="$(awk -v name="$ASSET" '$2 == name || $2 == "*"name {print $1; exit}' "${TMPDIR_WORK}/SHA256SUMS.txt")"
if [ -z "$EXPECTED" ]; then
  echo "packmux: ${ASSET} not found in SHA256SUMS.txt" >&2
  exit 1
fi

ACTUAL="$(sha256_file "${TMPDIR_WORK}/${ASSET}")"
if [ "$ACTUAL" != "$EXPECTED" ]; then
  echo "packmux: checksum mismatch for ${ASSET} (got ${ACTUAL}, expected ${EXPECTED})" >&2
  exit 1
fi

mkdir -p "$INSTALL_DIR"
chmod 755 "${TMPDIR_WORK}/${ASSET}"
mv -f "${TMPDIR_WORK}/${ASSET}" "${INSTALL_DIR}/packmux"

echo "installed ${INSTALL_DIR}/packmux"

case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *)
    echo "note: add ${INSTALL_DIR} to your PATH to run packmux directly" >&2
    ;;
esac

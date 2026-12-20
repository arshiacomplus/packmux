#!/usr/bin/env bash
set -euo pipefail

OUT_DIR="${1:-${XDG_CACHE_HOME:-$HOME/.cache}/packmux/proot-arm64-v8a}"
REPO_BASE="https://packages-cf.termux.dev/apt/termux-main"

PROOT_FILE="pool/main/p/proot/proot_5.1.107.105_aarch64.deb"
PROOT_SHA256="da329490a50b9708d3be17357013cb3cd1c20b84c1849b51d437cb19ea2b1439"

TALLOC_FILE="pool/main/libt/libtalloc/libtalloc_2.6.0_aarch64.deb"
TALLOC_SHA256="9e1a28ccd53d96cf3f45ee51275f006f642cada4ee551dc38a1a96d4978d753d"

SHMEM_FILE="pool/main/liba/libandroid-shmem/libandroid-shmem_0.7_aarch64.deb"
SHMEM_SHA256="0da3a24d558b93c92bcf8d611e0826a99ff96e396b148e6cdf33b47c47c57ff6"

for cmd in curl sha256sum ar tar python3 readelf; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "fetch-proot: missing required tool '$cmd'" >&2; exit 1; }
done

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

fetch_and_verify() {
  local rel="$1" expected="$2" dest="$3"
  curl -fsSL -o "$dest" "${REPO_BASE}/${rel}"
  local actual
  actual="$(sha256sum "$dest" | awk '{print $1}')"
  if [ "$actual" != "$expected" ]; then
    echo "fetch-proot: sha256 mismatch for ${rel} (got ${actual}, expected ${expected})" >&2
    exit 1
  fi
}

echo "fetching pinned Termux aarch64 proot runtime..."
fetch_and_verify "$PROOT_FILE" "$PROOT_SHA256" "$TMP/proot.deb"
fetch_and_verify "$TALLOC_FILE" "$TALLOC_SHA256" "$TMP/talloc.deb"
fetch_and_verify "$SHMEM_FILE" "$SHMEM_SHA256" "$TMP/shmem.deb"

mkdir -p "$TMP/p" "$TMP/t" "$TMP/s"
(cd "$TMP/p" && ar x "$TMP/proot.deb" && tar -xf data.tar.*)
(cd "$TMP/t" && ar x "$TMP/talloc.deb" && tar -xf data.tar.*)
(cd "$TMP/s" && ar x "$TMP/shmem.deb" && tar -xf data.tar.*)

mkdir -p "$OUT_DIR"
cp "$TMP/p/data/data/com.termux/files/usr/bin/proot" "$OUT_DIR/libproot.so"
cp "$TMP/p/data/data/com.termux/files/usr/libexec/proot/loader" "$OUT_DIR/libproot_loader.so"
cp "$TMP/t/data/data/com.termux/files/usr/lib/libtalloc.so.2.6.0" "$OUT_DIR/libtalloc.so"
cp "$TMP/s/data/data/com.termux/files/usr/lib/libandroid-shmem.so" "$OUT_DIR/libandroid-shmem.so"

# Patch DT_NEEDED/DT_SONAME "libtalloc.so.2" -> "libtalloc.so" inside .dynstr
# so Android PackageManager extracts and bionic loads libtalloc.so without versioned suffixes.
patch_dynstr() {
  local elf="$1"
  if command -v patchelf >/dev/null 2>&1; then
    case "$(basename "$elf")" in
      libtalloc.so) patchelf --set-soname libtalloc.so "$elf" ;;
      libproot.so) patchelf --replace-needed libtalloc.so.2 libtalloc.so "$elf" ;;
    esac
    return
  fi
  python3 - "$elf" <<'PY'
import struct, sys

path = sys.argv[1]
old = b"libtalloc.so.2\x00"
new = b"libtalloc.so\x00\x00\x00"
assert len(old) == len(new)

with open(path, "r+b") as f:
    data = bytearray(f.read())
    if data[:4] != b"\x7fELF" or data[4] != 2 or data[5] != 1:
        raise SystemExit(f"{path}: expected 64-bit little-endian ELF")
    e_shoff = struct.unpack_from("<Q", data, 40)[0]
    e_shentsize, e_shnum, e_shstrndx = struct.unpack_from("<HHH", data, 58)
    shstr_off = struct.unpack_from("<Q", data, e_shoff + e_shstrndx * e_shentsize + 24)[0]

    patched = False
    for i in range(e_shnum):
        ent = e_shoff + i * e_shentsize
        sh_name = struct.unpack_from("<I", data, ent)[0]
        sh_offset, sh_size = struct.unpack_from("<QQ", data, ent + 24)
        end = data.index(b"\x00", shstr_off + sh_name)
        name = bytes(data[shstr_off + sh_name:end])
        if name == b".dynstr":
            sec = bytes(data[sh_offset:sh_offset + sh_size])
            pos = sec.find(old)
            if pos != -1:
                data[sh_offset + pos:sh_offset + pos + len(old)] = new
                patched = True
            break
    if not patched:
        raise SystemExit(f"{path}: {old!r} not found in .dynstr")
    f.seek(0)
    f.write(data)
    f.truncate()
PY
}

patch_dynstr "$OUT_DIR/libproot.so"
patch_dynstr "$OUT_DIR/libtalloc.so"
chmod 755 "$OUT_DIR"/lib*.so

echo "verifying ELF dynamic entries..."
readelf -d "$OUT_DIR/libproot.so" | grep -E "NEEDED|SONAME"
readelf -d "$OUT_DIR/libtalloc.so" | grep -E "NEEDED|SONAME"
readelf -d "$OUT_DIR/libandroid-shmem.so" | grep -E "NEEDED|SONAME"
echo "proot runtime ready in $OUT_DIR"

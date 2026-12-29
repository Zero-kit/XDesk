#!/usr/bin/env bash
# Regenerate on artwork changes only. Builds check committed outputs without Pillow.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
ROOT_DIR="$PWD"
ICON_DIR="$ROOT_DIR/client/src-tauri/icons"
ICON_SRC="$ICON_DIR/icon.png"
MANIFEST=config/icons.sha256

icon_hashes() {
  python3 - client/src-tauri/icons/{icon.png,32x32.png,128x128.png,icon.ico,icon.icns} \
    web/public/favicon.png server/internal/viewer/icon_32.png \
    mobile/android/app/src/main/res/drawable-nodpi/ic_launcher_foreground_img.png <<'PY'
import hashlib, sys
from pathlib import Path

for path in sys.argv[1:]:
    print(f"{hashlib.sha256(Path(path).read_bytes()).hexdigest()}  {path}")
PY
}

case "${1:-}" in
  --check)
    icon_hashes | diff -u "$MANIFEST" - || {
      echo "Icon assets changed. Run bash scripts/sync-icons.sh from the master PNG." >&2
      exit 1
    }
    exit 0 ;;
  "") python3 -c 'from importlib.metadata import version; raise SystemExit(version("Pillow") != "12.2.0" or version("zopfli") != "0.4.3")' || {
    echo "Install the icon tools: python3 -m pip install Pillow==12.2.0 zopfli==0.4.3" >&2
    exit 1
  } ;;
  *) echo "Usage: $0 [--check]" >&2; exit 2 ;;
esac

if [[ ! -f "$ICON_SRC" ]]; then
  echo "Missing master icon: $ICON_SRC" >&2
  exit 1
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

python3 - "$ICON_SRC" "$TMP_DIR" \
  "$ROOT_DIR/mobile/android/app/src/main/res/drawable-nodpi" <<'PY'
from pathlib import Path
import struct
import sys
from zlib import crc32

from PIL import Image
from zopfli.zlib import compress


def write_png(image, path):
    # Explicit PNG filters and a pinned encoder keep PNG bytes independent
    # of the zlib implementations bundled with Python or Pillow.
    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", crc32(kind + data))

    width, height = image.size
    pixels = image.tobytes()
    stride = width * 4
    filtered = bytearray()
    for start in range(0, len(pixels), stride):
        row = pixels[start:start + stride]
        filtered.append(1)  # PNG Sub filter, with a 4-byte RGBA pixel stride.
        filtered.extend(row[:4])
        filtered.extend((current - previous) & 0xFF for previous, current in zip(row, row[4:]))

    header = struct.pack(">IIBBBBB", width, height, 8, 6, 0, 0, 0)
    path.write_bytes(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
                     + chunk(b"IDAT", compress(bytes(filtered), numiterations=5)) + chunk(b"IEND", b""))


source, tmp, android = map(Path, sys.argv[1:])
with Image.open(source) as original:
    icon = original.convert("RGBA")

for size in (16, 32, 48, 64, 128, 256, 512, 1024):
    write_png(icon.resize((size, size), Image.Resampling.LANCZOS), tmp / f"{size}.png")

# Android masks the adaptive icon. Keep the mark inside the central safe circle.
android.mkdir(parents=True, exist_ok=True)
foreground = Image.new("RGBA", (432, 432))
foreground.paste(icon.resize((216, 216), Image.Resampling.LANCZOS), (108, 108))
write_png(foreground, android / "ic_launcher_foreground_img.png")
PY

cp "$TMP_DIR/32.png" "$ICON_DIR/32x32.png"
cp "$TMP_DIR/128.png" "$ICON_DIR/128x128.png"
cp "$TMP_DIR/128.png" "$ROOT_DIR/web/public/favicon.png"
cp "$TMP_DIR/32.png" "$ROOT_DIR/server/internal/viewer/icon_32.png"

python3 - "$TMP_DIR" "$ICON_DIR/icon.icns" "$ICON_DIR/icon.ico" <<'PY'
import struct, sys

tmp_dir, icns_path, ico_path = sys.argv[1], sys.argv[2], sys.argv[3]

# 1. Build multi-size macOS ICNS
icns_map = [
    (b"icp4", 16),
    (b"icp5", 32),
    (b"icp6", 64),
    (b"ic07", 128),
    (b"ic08", 256),
    (b"ic09", 512),
    (b"ic10", 1024),
    (b"ic11", 32),
    (b"ic12", 64),
    (b"ic13", 256),
    (b"ic14", 512),
]
icns_chunks = bytearray()
for tag, sz in icns_map:
    blob = open(f"{tmp_dir}/{sz}.png", "rb").read()
    icns_chunks += tag + struct.pack(">I", 8 + len(blob)) + blob
with open(icns_path, "wb") as f:
    f.write(b"icns" + struct.pack(">I", 8 + len(icns_chunks)) + icns_chunks)

# 2. Build multi-size Windows ICO (PNG-compressed entries, supported since Vista+)
ico_sizes = [16, 32, 48, 64, 128, 256]
blobs = [(sz, open(f"{tmp_dir}/{sz}.png", "rb").read()) for sz in ico_sizes]
header = struct.pack("<HHH", 0, 1, len(blobs))
offset = 6 + 16 * len(blobs)
entries = bytearray()
payload = bytearray()
for sz, blob in blobs:
    dim = 0 if sz >= 256 else sz
    entries += struct.pack("<BBBBHHII", dim, dim, 0, 0, 1, 32, len(blob), offset)
    payload += blob
    offset += len(blob)
with open(ico_path, "wb") as f:
    f.write(header + entries + payload)
PY

python3 scripts/generate-installer-assets.py
icon_hashes > "$TMP_DIR/icons.sha256"
mv "$TMP_DIR/icons.sha256" "$MANIFEST"
echo "==> Synced icons from $ICON_SRC -> Desktop, installers, Web, Linux viewer, Android"

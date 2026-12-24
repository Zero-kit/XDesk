#!/usr/bin/env bash
# Regenerate on artwork changes only. Builds check committed outputs without Pillow.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
ROOT_DIR="$PWD"
ICON_DIR="$ROOT_DIR/client/src-tauri/icons"
ICON_SRC="$ICON_DIR/icon.png"
MANIFEST=config/icons.sha256

icon_hashes() {
  shasum -a 256 client/src-tauri/icons/{icon.png,32x32.png,128x128.png,icon.ico,icon.icns} \
    web/public/favicon.png server/internal/viewer/icon_32.png \
    mobile/android/app/src/main/res/drawable-nodpi/ic_launcher_foreground_img.png \
    mobile/android/app/src/main/res/mipmap-{m,h,xh,xxh,xxxh}dpi/ic_launcher{,_round}.png
}

case "${1:-}" in
  --check)
    icon_hashes | diff -u "$MANIFEST" - || {
      echo "Icon assets changed. Run bash scripts/sync-icons.sh from the master PNG." >&2
      exit 1
    }
    exit 0 ;;
  "") python3 -c 'import PIL' || { echo "Install Pillow to generate icons." >&2; exit 1; } ;;
  *) echo "Usage: $0 [--check]" >&2; exit 2 ;;
esac

if [[ ! -f "$ICON_SRC" ]]; then
  echo "Missing master icon: $ICON_SRC" >&2
  exit 1
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

resize_png() {
  local sz="$1"
  local out="$2"
  if command -v sips >/dev/null 2>&1; then
    sips -s format png -z "$sz" "$sz" "$ICON_SRC" --out "$out" >/dev/null
  else
    python3 - "$ICON_SRC" "$out" "$sz" <<'PY'
import sys
from PIL import Image
src, dst, sz = sys.argv[1], sys.argv[2], int(sys.argv[3])
Image.open(src).convert("RGBA").resize((sz, sz), Image.LANCZOS).save(dst, "PNG")
PY
  fi
}

for sz in 16 32 48 64 128 256 512 1024; do
  resize_png "$sz" "$TMP_DIR/${sz}.png"
done

cp "$TMP_DIR/32.png" "$ICON_DIR/32x32.png"
cp "$TMP_DIR/128.png" "$ICON_DIR/128x128.png"
cp "$TMP_DIR/128.png" "$ROOT_DIR/web/public/favicon.png"
cp "$TMP_DIR/32.png" "$ROOT_DIR/server/internal/viewer/icon_32.png"

# 0. Sync Android launcher icons (legacy mipmap + adaptive foreground)
ANDROID_RES="$ROOT_DIR/mobile/android/app/src/main/res"
python3 - "$ICON_SRC" "$ANDROID_RES" <<'PY'
import os, sys
from PIL import Image, ImageDraw

src_path, res_dir = sys.argv[1], sys.argv[2]
src = Image.open(src_path).convert("RGBA")

mipmaps = {
    "mipmap-mdpi": 48,
    "mipmap-hdpi": 72,
    "mipmap-xhdpi": 96,
    "mipmap-xxhdpi": 144,
    "mipmap-xxxhdpi": 192,
}
for folder, sz in mipmaps.items():
    out_dir = os.path.join(res_dir, folder)
    os.makedirs(out_dir, exist_ok=True)
    resized = src.resize((sz, sz), Image.LANCZOS)
    resized.save(os.path.join(out_dir, "ic_launcher.png"), "PNG")
    # Round variant with circular mask
    mask = Image.new("L", (sz, sz), 0)
    ImageDraw.Draw(mask).ellipse((0, 0, sz - 1, sz - 1), fill=255)
    round_img = Image.new("RGBA", (sz, sz), (0, 0, 0, 0))
    round_img.paste(resized, (0, 0), mask)
    round_img.save(os.path.join(out_dir, "ic_launcher_round.png"), "PNG")

fg_dir = os.path.join(res_dir, "drawable-nodpi")
os.makedirs(fg_dir, exist_ok=True)
canvas_sz = 432
icon_sz = 216  # Keeps this mark inside Android's central 66 dp safe circle.
fg = Image.new("RGBA", (canvas_sz, canvas_sz), (0, 0, 0, 0))
offset = (canvas_sz - icon_sz) // 2
fg.paste(src.resize((icon_sz, icon_sz), Image.LANCZOS), (offset, offset))
fg.save(os.path.join(fg_dir, "ic_launcher_foreground_img.png"), "PNG")
PY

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

icon_hashes > "$TMP_DIR/icons.sha256"
mv "$TMP_DIR/icons.sha256" "$MANIFEST"
echo "==> Synced icons from $ICON_SRC -> Desktop (icns/ico/png), Web favicon.png, Linux viewer icon_32.png, Android mipmaps + adaptive foreground"

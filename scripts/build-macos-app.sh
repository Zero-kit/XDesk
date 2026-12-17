#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

VFOX_CARGO_BIN="/Users/zero/.version-fox/cache/rust/v-1.100.1/rust-1.100.1/cargo/bin"
VFOX_RUSTC_BIN="/Users/zero/.version-fox/cache/rust/v-1.100.1/rust-1.100.1/rustc/bin"
if [[ -d "$VFOX_CARGO_BIN" && -d "$VFOX_RUSTC_BIN" ]]; then
  export PATH="$VFOX_CARGO_BIN:$VFOX_RUSTC_BIN:$PATH"
fi

if [[ ! -f "$ROOT_DIR/server/internal/webui/dist/index.html" ]]; then
  echo "==> Building embedded web frontend..."
  npm --prefix "$ROOT_DIR/web" run build
  touch "$ROOT_DIR/server/internal/webui/dist/.gitkeep"
fi

if [[ ! -x "$ROOT_DIR/bin/xdesk-host" ]]; then
  echo "==> Building native macOS xdesk-host..."
  mkdir -p "$ROOT_DIR/bin"
  (cd "$ROOT_DIR/server" && CGO_ENABLED=1 go build -ldflags="-s -w" -o ../bin/xdesk-host ./cmd/xdesk-host)
fi

echo "==> Building native macOS xdesk-viewer..."
mkdir -p "$ROOT_DIR/bin"
(cd "$ROOT_DIR/server" && CGO_ENABLED=1 go build -ldflags="-s -w" -o ../bin/xdesk-viewer ./cmd/xdesk-viewer)

ICON_SRC="$ROOT_DIR/client/src-tauri/icons/icon.png"
ICON_ICNS="$ROOT_DIR/client/src-tauri/icons/icon.icns"
if [[ -f "$ICON_SRC" ]] && command -v sips >/dev/null 2>&1 && command -v python3 >/dev/null 2>&1; then
  TMP_ICONSET_PARENT="$(mktemp -d)"
  for sz in 16 32 64 128 256 512 1024; do
    sips -s format png -z "$sz" "$sz" "$ICON_SRC" --out "$TMP_ICONSET_PARENT/${sz}.png" >/dev/null
  done
  python3 - "$TMP_ICONSET_PARENT" "$ICON_ICNS" <<'PY'
import struct, sys
tmp_dir, out_path = sys.argv[1], sys.argv[2]
mapping = [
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
chunks = bytearray()
for tag, sz in mapping:
    blob = open(f"{tmp_dir}/{sz}.png", "rb").read()
    chunks += tag + struct.pack(">I", 8 + len(blob)) + blob
with open(out_path, "wb") as f:
    f.write(b"icns" + struct.pack(">I", 8 + len(chunks)) + chunks)
PY
  rm -rf "$TMP_ICONSET_PARENT"
fi

export XDESK_SERVER_URL="${XDESK_SERVER_URL:-http://localhost:8080}"
echo "==> Building XDesk desktop binary (XDESK_SERVER_URL=$XDESK_SERVER_URL)..."
(cd "$ROOT_DIR/client/src-tauri" && cargo build --release --features custom-protocol ${CARGO_FLAGS:-})

APP_DIR="$ROOT_DIR/bin/XDesk.app"
rm -rf "$APP_DIR"
mkdir -p "$APP_DIR/Contents/MacOS" "$APP_DIR/Contents/Resources"

cp "$ROOT_DIR/client/src-tauri/target/release/xdesk-client" "$APP_DIR/Contents/MacOS/xdesk-client"
chmod +x "$APP_DIR/Contents/MacOS/xdesk-client"

cp "$ROOT_DIR/bin/xdesk-host" "$APP_DIR/Contents/Resources/xdesk-host"
chmod +x "$APP_DIR/Contents/Resources/xdesk-host"

cp "$ROOT_DIR/bin/xdesk-viewer" "$APP_DIR/Contents/Resources/xdesk-viewer"
chmod +x "$APP_DIR/Contents/Resources/xdesk-viewer"

if [[ -f "$ICON_ICNS" ]]; then
  cp "$ICON_ICNS" "$APP_DIR/Contents/Resources/icon.icns"
fi

cat > "$APP_DIR/Contents/Info.plist" <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key>
  <string>xdesk-client</string>
  <key>CFBundleIdentifier</key>
  <string>io.xdesk.client</string>
  <key>CFBundleName</key>
  <string>XDesk</string>
  <key>CFBundleDisplayName</key>
  <string>XDesk</string>
  <key>CFBundleVersion</key>
  <string>0.2.10</string>
  <key>CFBundleShortVersionString</key>
  <string>0.2.10</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleIconFile</key>
  <string>icon</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>LSMinimumSystemVersion</key>
  <string>12.3</string>
  <key>NSScreenCaptureUsageDescription</key>
  <string>XDesk 需要屏幕录制权限以向同账号控制端串流本机画面。</string>
</dict>
</plist>
EOF

SIGN_ID="${CODESIGN_IDENTITY:-}"
if [[ -z "$SIGN_ID" ]] && security find-identity -v -p codesigning 2>/dev/null | grep -q '"XDesk Local Dev"'; then
  SIGN_ID="XDesk Local Dev"
fi
if [[ -n "$SIGN_ID" ]]; then
  echo "==> Signing $APP_DIR with '$SIGN_ID'..."
  codesign --force --deep --sign "$SIGN_ID" "$APP_DIR"
else
  echo "==> Ad-hoc signing $APP_DIR..."
  codesign --force --deep --sign - "$APP_DIR"
fi
echo "==> Done: $APP_DIR"

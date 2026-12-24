#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

python3 "$ROOT_DIR/scripts/sync-config.py" --check
bash "$ROOT_DIR/scripts/sync-icons.sh" --check

export MACOSX_DEPLOYMENT_TARGET="$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["bundle"]["macOS"]["minimumSystemVersion"])' "$ROOT_DIR/client/src-tauri/tauri.conf.json")"
# Match the Go release line used by the packaging workflow for macOS 12 support.
export GOTOOLCHAIN="${GOTOOLCHAIN:-go1.24.13}"
export CGO_CFLAGS="${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
export CGO_LDFLAGS="${CGO_LDFLAGS:--O2 -g} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"

if [[ -n "${XDESK_SERVER_URL:-}" ]]; then
  export VITE_SERVER_URL="${VITE_SERVER_URL:-$XDESK_SERVER_URL}"
fi
echo "==> Building embedded web frontend..."
npm --prefix "$ROOT_DIR/web" run build
touch "$ROOT_DIR/server/internal/webui/dist/.gitkeep"

echo "==> Building native macOS xdesk-host..."
mkdir -p "$ROOT_DIR/bin"
(cd "$ROOT_DIR/server" && CGO_ENABLED=1 go build -ldflags="-s -w" -o ../bin/xdesk-host ./cmd/xdesk-host)

echo "==> Building native macOS xdesk-viewer..."
(cd "$ROOT_DIR/server" && CGO_ENABLED=1 go build -ldflags="-s -w" -o ../bin/xdesk-viewer ./cmd/xdesk-viewer)

ICON_ICNS="$ROOT_DIR/client/src-tauri/icons/icon.icns"

echo "==> Building XDesk desktop binary (XDESK_SERVER_URL=${XDESK_SERVER_URL:-config/release.json})..."
(cd "$ROOT_DIR/client/src-tauri" && cargo build --release --features custom-protocol ${CARGO_FLAGS:-})

APP_DIR="$ROOT_DIR/bin/XDesk.app"
rm -rf "$APP_DIR"
mkdir -p "$APP_DIR/Contents/MacOS" "$APP_DIR/Contents/Resources"

cp "$ROOT_DIR/client/src-tauri/target/release/xdesk-client" "$APP_DIR/Contents/MacOS/xdesk-client"
chmod +x "$APP_DIR/Contents/MacOS/xdesk-client"

for lang in en zh-Hans; do
  mkdir -p "$APP_DIR/Contents/Resources/$lang.lproj"
  cp "$ROOT_DIR/client/src-tauri/$lang.lproj/InfoPlist.strings" "$APP_DIR/Contents/Resources/$lang.lproj/"
done

cp "$ROOT_DIR/bin/xdesk-host" "$APP_DIR/Contents/Resources/xdesk-host"
chmod +x "$APP_DIR/Contents/Resources/xdesk-host"

cp "$ROOT_DIR/bin/xdesk-viewer" "$APP_DIR/Contents/Resources/xdesk-viewer"
chmod +x "$APP_DIR/Contents/Resources/xdesk-viewer"

if [[ -f "$ICON_ICNS" ]]; then
  cp "$ICON_ICNS" "$APP_DIR/Contents/Resources/icon.icns"
fi

python3 - "$ROOT_DIR/client/src-tauri/Info.plist" "$ROOT_DIR/client/src-tauri/tauri.conf.json" "$APP_DIR/Contents/Info.plist" <<'PY'
import json, plistlib, sys
base_plist, tauri_conf, out_plist = sys.argv[1:4]
with open(base_plist, "rb") as f:
    data = plistlib.load(f)
with open(tauri_conf, "r", encoding="utf-8") as f:
    conf = json.load(f)
version = conf["version"]
data.update({
    "CFBundleExecutable": "xdesk-client",
    "CFBundleIdentifier": conf.get("identifier", "io.xdesk.client"),
    "CFBundleName": conf.get("productName", "XDesk"),
    "CFBundleDisplayName": conf.get("productName", "XDesk"),
    "CFBundleVersion": version,
    "CFBundleShortVersionString": version,
    "CFBundlePackageType": "APPL",
    "CFBundleIconFile": "icon",
    "NSHighResolutionCapable": True,
    "LSMinimumSystemVersion": conf["bundle"]["macOS"]["minimumSystemVersion"],
})
with open(out_plist, "wb") as f:
    plistlib.dump(data, f)
PY

SIGN_ID="${CODESIGN_IDENTITY:-}"
if [[ -z "$SIGN_ID" ]]; then
  IDENTITIES="$(security find-identity -v -p codesigning 2>/dev/null || true)"
  if grep -q '"XDesk Local Sign"' <<<"$IDENTITIES"; then
    SIGN_ID="XDesk Local Sign"
  elif grep -q '"XDesk Local Dev"' <<<"$IDENTITIES"; then
    SIGN_ID="XDesk Local Dev"
  fi
fi
if [[ -n "$SIGN_ID" ]]; then
  echo "==> Signing $APP_DIR with '$SIGN_ID'..."
  codesign --force --deep --sign "$SIGN_ID" "$APP_DIR"
else
  echo "==> Ad-hoc signing $APP_DIR..."
  codesign --force --deep --sign - "$APP_DIR"
fi
echo "==> Done: $APP_DIR"

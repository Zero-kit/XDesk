#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

python3 "$ROOT_DIR/scripts/sync-config.py" --check
bash "$ROOT_DIR/scripts/sync-icons.sh" --check

export MACOSX_DEPLOYMENT_TARGET="$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["bundle"]["macOS"]["minimumSystemVersion"])' "$ROOT_DIR/client/src-tauri/tauri.conf.json")"
node "$ROOT_DIR/scripts/build-desktop.mjs"
SIDECARS="$ROOT_DIR/client/src-tauri/target/xdesk-sidecars"

ICON_ICNS="$ROOT_DIR/client/src-tauri/icons/icon.icns"

echo "==> Building XDesk desktop binary (XDESK_SERVER_URL=${XDESK_SERVER_URL:-config/release.json})..."
# Cargo target directories and target triples can be overridden by the
# environment or Cargo configuration. Only package this build's executable.
CLIENT_BIN="$(
  cd "$ROOT_DIR/client/src-tauri" && cargo build --release --features custom-protocol \
    --message-format=json-render-diagnostics ${CARGO_FLAGS:-} | python3 -c '
import json, pathlib, sys
binaries = set()
for line in sys.stdin:
    event = json.loads(line)
    if event.get("reason") != "compiler-artifact" or not event.get("executable"):
        continue
    target = event["target"]
    if target["name"] == "xdesk-client" and "bin" in target["kind"]:
        binaries.add(pathlib.Path(event["executable"]).resolve())
if len(binaries) != 1 or not next(iter(binaries)).is_file():
    sys.exit("Expected one xdesk-client executable from Cargo")
print(binaries.pop())
'
)"

OUTPUT="$ROOT_DIR/bin/XDesk.app"
mkdir -p "$ROOT_DIR/bin"
STAGE="$(mktemp -d "$ROOT_DIR/bin/.xdesk-app.XXXXXXXX")"
APP_DIR="$STAGE/XDesk.app"
cleanup() {
  if [[ -e "$STAGE/previous.app" && ! -e "$OUTPUT" ]]; then
    mv "$STAGE/previous.app" "$OUTPUT" || return 1
  fi
  rm -rf "$STAGE"
}
trap cleanup EXIT
mkdir -p "$APP_DIR/Contents/MacOS" "$APP_DIR/Contents/Resources"

cp "$CLIENT_BIN" "$APP_DIR/Contents/MacOS/xdesk-client"
chmod +x "$APP_DIR/Contents/MacOS/xdesk-client"

for lang in en zh-Hans; do
  mkdir -p "$APP_DIR/Contents/Resources/$lang.lproj"
  cp "$ROOT_DIR/client/src-tauri/$lang.lproj/InfoPlist.strings" "$APP_DIR/Contents/Resources/$lang.lproj/"
done

cp "$SIDECARS/xdesk-host" "$APP_DIR/Contents/Resources/xdesk-host"
chmod +x "$APP_DIR/Contents/Resources/xdesk-host"

cp "$SIDECARS/xdesk-viewer" "$APP_DIR/Contents/Resources/xdesk-viewer"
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
else
  echo "==> Ad-hoc signing $APP_DIR..."
fi
xattr -cr "$APP_DIR"
sign=(codesign --force --preserve-metadata=entitlements --sign "${SIGN_ID:--}")
host="$APP_DIR/Contents/Resources/xdesk-host"
viewer="$APP_DIR/Contents/Resources/xdesk-viewer"
"${sign[@]}" "$host"
"${sign[@]}" "$viewer"
"${sign[@]}" "$APP_DIR/Contents/MacOS/xdesk-client"
"${sign[@]}" "$APP_DIR"
codesign --verify --strict "$host" "$viewer"
codesign --verify --deep --strict "$APP_DIR"
# Keep the last working bundle until staging and signing succeed.
if [[ -e "$OUTPUT" || -L "$OUTPUT" ]]; then
  mv "$OUTPUT" "$STAGE/previous.app"
fi
mv "$APP_DIR" "$OUTPUT"
echo "==> Done: $OUTPUT"

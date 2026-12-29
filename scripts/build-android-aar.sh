#!/usr/bin/env bash
# Usage: bash scripts/build-android-aar.sh [output-directory]
# Requires Android SDK/NDK, a JDK and Go 1.26+ for the pinned mobile tools.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out="${1:-$root/mobile/android/app/libs}"
mobile_version=v0.0.0-20261210021432-8278c22f72ca
if (( $# > 1 )); then
  echo "Usage: $0 [output-directory]" >&2
  exit 2
fi

# go get -tool upgrades the module's Go version and several dependencies.
# Isolate those changes while binding the actual working-tree sources.
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp "$root/server/go.mod" "$root/server/go.sum" "$work/"
ln -s "$root/server/internal" "$work/internal"
ln -s "$root/server/pkg" "$work/pkg"
(
  cd "$work"
  GOTOOLCHAIN="${GOTOOLCHAIN:-$(awk '$1 == "toolchain" { print $2; exit }' go.mod)}"
  : "${GOTOOLCHAIN:?Missing release Go toolchain in server/go.mod}"
  export GOTOOLCHAIN
  export GOWORK=off GOBIN="$PWD/bin"
  export PATH="$GOBIN:$PATH"
  go get -tool "golang.org/x/mobile/cmd/gobind@$mobile_version"
  # gomobile init would replace the pinned gobind with @latest.
  go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
  gomobile bind \
    -target=android/arm64,android/amd64 \
    -androidapi=26 \
    -javapkg=com.xdesk.core \
    -ldflags="-s -w -checklinkname=0 -extldflags=-Wl,-z,max-page-size=16384" \
    -o xdeskcore.aar ./pkg/mobilecore
)

mkdir -p "$out"
mv "$work/xdeskcore-sources.jar" "$work/xdeskcore.aar" "$out/"
echo "Built $out/xdeskcore.aar"

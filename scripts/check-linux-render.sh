#!/bin/sh
# Optional Linux viewer comparison. No extra dependencies in the shipping client.
set -eu
cd "$(dirname "$0")/../server/internal/viewer"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
libs="sdl2 libavcodec libavutil libswscale"
case ${1:-} in
  --vulkan) libs="$libs libplacebo vulkan"; set -- -DCHECK_VULKAN ;;
  "") set -- ;;
  *) echo "usage: $0 [--vulkan]" >&2; exit 2 ;;
esac
pkg-config --print-errors --exists $libs
# Only retain the production pixel conversion, without the viewer event loop.
"${CC:-cc}" -O3 -ffunction-sections -fdata-sections -Wl,--gc-sections -pthread "$@" \
  testdata/linux_render.c $(pkg-config --cflags --libs $libs) -o "$tmp/render"
"$tmp/render"

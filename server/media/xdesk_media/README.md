# xdesk_media

This C11 prototype is built separately from the production host. Windows uses MFT and FFmpeg CLI. Linux uses FFmpeg CLI or Wayland GStreamer.

## Encoder validation (ABI 2)

1. `xdesk_enc_probe` lists registered candidates in the linked FFmpeg build. The catalog filters candidates by platform and requested configuration.
2. `xdesk_enc_open` opens a session with the selected backend. Unconsumed options and mismatched formats or dimensions fail initialization. Host memory accepts NV12. Hardware input requires a reference-counted `AVFrame` from the configured hardware pool.
3. `xdesk_enc_get_caps` returns `XDESK_ERR_AGAIN` until a non-empty packet is received. Results describe only the current session. Validate sustained FPS, output color and latency separately on the target hardware.

The requested VBV size is one frame of target bitrate rounded up, with a 64,000-bit minimum. A bitrate change returns `XDESK_ERR_UNSUPPORTED` and requires reopening. The optional reference invalidation hook is caller-provided.

## Building

Native CMake configuration checks the license strings reported by both loaded libraries. Encoder discovery and creation repeat this check at runtime, including for cross-compiled binaries. Verify the provenance and build options of release dependencies separately.

### Linux

With an LGPL shared build installed under `/opt/ffmpeg-lgpl`, run

```bash
export LD_LIBRARY_PATH="/opt/ffmpeg-lgpl/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
cmake -S server/media/xdesk_media -B build/xdesk_media -DCMAKE_BUILD_TYPE=Release -DFFMPEG_ROOT=/opt/ffmpeg-lgpl
cmake --build build/xdesk_media -j
```

Output: `build/xdesk_media/libxdesk_media.so`

### Windows (MSVC + LGPL FFmpeg)

Use an LGPL-licensed FFmpeg shared build (e.g. BtbN `ffmpeg-master-latest-win64-lgpl-shared` or vcpkg `ffmpeg[core,nvcodec,amf,qsv,openh264]`) and pass `-DFFMPEG_ROOT`:

```powershell
$env:Path = "C:\ffmpeg-lgpl\bin;$env:Path"
cmake -S server/media/xdesk_media -B build/xdesk_media `
  -G "Visual Studio 17 2022" -A x64 `
  -DFFMPEG_ROOT="C:/ffmpeg-lgpl"
cmake --build build/xdesk_media --config Release
```

Output: `build/xdesk_media/Release/xdesk_media.dll`

Place `xdesk_media.dll` alongside `avcodec-*.dll` and `avutil-*.dll` in the `xdesk-host` binary directory.

## Linux CI

The workflow builds a digest-pinned, minimal FFmpeg with the distribution's OpenH264 development package. Set `-DXDESK_TEST_OPENH264=ON` at configure time, build and run `ctest --test-dir build/xdesk_media --output-on-failure --no-tests=error`. The test checks candidate enumeration, rejected configurations, first packet gating, bitrate handling and VBV sizing. Hardware sessions require separate device tests.

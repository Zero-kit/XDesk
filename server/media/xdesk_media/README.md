# xdesk_media

This C11 library is optional. Default builds retain their existing capture paths. Windows uses MFT and FFmpeg CLI. Linux uses FFmpeg CLI or Wayland GStreamer.

## Encoder validation (ABI 2)

1. `xdesk_enc_probe` lists registered candidates in the linked FFmpeg build. The catalog filters candidates by platform and requested configuration.
2. `xdesk_enc_open` opens a session with the selected backend. Unconsumed options and mismatched formats or dimensions fail initialization. Host memory accepts NV12. Hardware input requires a reference-counted `AVFrame` from the configured hardware pool.
3. `xdesk_enc_get_caps` returns `XDESK_ERR_AGAIN` until a non-empty packet is received. Results describe only the current session. Validate sustained FPS, output color and latency separately on the target hardware.

The requested VBV size is one frame of target bitrate rounded up, with a 64,000-bit minimum. A bitrate change opens a replacement encoder on the same backend before swapping it in. Failure leaves the old encoder intact. Successful replacement resets caps until the first packet and requests a keyframe. Caller-supplied hardware frame pools keep their own reference across replacements. Sessions with invalidation hooks return `XDESK_ERR_UNSUPPORTED` for a changed target. The optional reference invalidation hook is caller-provided.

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

For an experimental X11 Host built from the repository root with the library above and OpenH264 enabled, run

```bash
export CGO_LDFLAGS="-L$PWD/build/xdesk_media"
export LD_LIBRARY_PATH="$PWD/build/xdesk_media:$LD_LIBRARY_PATH"
(cd server && go build -tags xdesk_media -o ../build/xdesk-host ./cmd/xdesk-host)
```

Set `XDESK_MEDIA_X11=1` when launching this binary. The loader needs both shared libraries even with the switch off. This path captures the X11 root with GetImage, converts BGRX to NV12 on CPU and requests AVC in catalog order (NVENC, QSV, VAAPI, then OpenH264 on Linux). VAAPI uses a hardware frame pool with one upload per captured frame. This X11 path still has CPU capture and conversion. The reported backend comes from the first encoded packet. The minimal CI build only includes OpenH264. Use an LGPL FFmpeg build with the target encoder and the corresponding device driver for hardware tests. It declines remote cursor, Wayland, AV1, HDR and 4:4:4. OpenH264 may skip frames for rate control. Live targets are coalesced to at most one reopen per second. Reopening can interrupt output. Verify actual received bitrate and stalls on a moving scene before rollout.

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

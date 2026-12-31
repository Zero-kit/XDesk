# xdesk_media

The standard 64-bit Windows Host and Linux CGO Host include optional runtime loaders. The shared library and its LGPL dependencies are installed separately. Default capture paths remain available without them.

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
export XDESK_MEDIA_LIBRARY="$PWD/build/xdesk_media/libxdesk_media.so"
export LD_LIBRARY_PATH="$PWD/build/xdesk_media:$LD_LIBRARY_PATH"
(cd server && go build -o ../build/xdesk-host ./cmd/xdesk-host)
```

Set `XDESK_MEDIA_X11=1` when launching this binary. The default path is libxdesk_media.so beside the executable. An explicit override must be absolute. For local displays such as `:0`, the Host tries MIT-SHM and falls back to ordinary GetImage on attachment or frame failure. Set `XDESK_X11_SHM=0` to force GetImage. CPU conversion from BGRX to NV12 uses libyuv when its BT.709 matrix API is available and falls back to the scalar converter. Set `XDESK_LINUX_LIBYUV=0` to force scalar conversion. The Host requests the negotiated AV1, HEVC or AVC codec in catalog order (NVENC, QSV, VAAPI, then OpenH264 on Linux). VAAPI uses a hardware frame pool with one upload per captured frame. This X11 path still has CPU capture and conversion. The reported backend comes from the first encoded packet. The CI build includes OpenH264 and h264_vaapi. Use an LGPL FFmpeg build with the target encoder and the corresponding device driver for hardware tests. It declines remote cursor, Wayland, HDR and 4:4:4. OpenH264 may skip frames for rate control. Live targets are coalesced to at most one reopen per second. Reopening can interrupt output. Verify actual received bitrate and stalls on a moving scene before rollout.

### Wayland DMA-BUF capture

Build the optional Linux module with the PipeWire, SPA, libdrm and libva development headers. The LGPL FFmpeg build needs VAAPI, DRM and `h264_vaapi`. For the CI test suite also enable OpenH264 and pass `-DXDESK_TEST_OPENH264=ON`.

```bash
export LD_LIBRARY_PATH="/opt/ffmpeg-lgpl/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
cmake -S server/media/xdesk_media -B build/xdesk_media \
  -DCMAKE_BUILD_TYPE=Release -DFFMPEG_ROOT=/opt/ffmpeg-lgpl -DXDESK_WAYLAND=ON
cmake --build build/xdesk_media -j
export XDESK_MEDIA_LIBRARY="$PWD/build/xdesk_media/libxdesk_media.so"
export XDESK_MEDIA_WAYLAND=1
```

Start the Linux CGO Host with that environment. This opt-in media path selects the Go D-Bus Portal client. Set `XDESK_WAYLAND_GODBUS=0` to use Python/Gio, or set it to `1` to select the Go client independently of the media path. GStreamer fallback still uses Python. On the receiving Linux machine, start the native Viewer with `XDESK_LINUX_DMABUF=1`. Each switch is independent. Unset either switch to restore the default on that machine.

The portal supplies a restricted PipeWire remote and the selected node. The Host imports single-plane BGRx, BGRA, RGBx or RGBA DMA-BUFs with explicit linear or implicit layout, even dimensions up to 8192 per axis, and no crop or rotation. VAAPI video processing writes a GPU NV12 surface and synchronizes before returning the input buffer. The H.264 SDR encoder reads from the same NV12 pool. Idle refresh and keyframe requests reuse the latest converted surface. Encoded packets still pass through CPU memory for transport.

Confirm the Host reports `Wayland + PipeWire DMA-BUF + xdesk_media (h264_vaapi)` and the Viewer logs `VAAPI DMA-BUF import active`. Check for subsequent fallback and verify actual GPU behavior separately. Unsupported layouts, encoder failure or a missing module can fall back to GStreamer through a fresh remote on the same portal session. Revocation ends capture. This path does not open a global PipeWire socket or capture a KMS display.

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

Place the trusted `xdesk_media.dll`, `avcodec-*.dll`, `avutil-*.dll` and dependencies in the Host binary directory. Set `XDESK_MEDIA_D3D11=1` before launching the Host. The loader checks ABI 2 and all required exports. The capture device supplies NV12 or P010 render targets to the D3D11 video processor. Intel uses a derived QSV context, AMD uses AMF and NVIDIA uses NVENC. The selected FFmpeg build must support the corresponding device and encoder. A missing DLL, unsupported device or failed codec startup returns to the existing MFT or CLI path. Native-only policy, separate cursor and 4:4:4 keep their existing routing.

On each target GPU verify the announced pipeline, actual codec and color metadata, keyframe after retune, display switches and memory use before rollout. Cross-compilation alone cannot confirm device interoperability.

## Linux CI

The workflow builds a digest-pinned, minimal FFmpeg with the distribution's OpenH264 development package. Set `-DXDESK_TEST_OPENH264=ON` at configure time, build and run `ctest --test-dir build/xdesk_media --output-on-failure --no-tests=error`. The test checks candidate enumeration, rejected configurations, first packet gating, bitrate handling and VBV sizing. Hardware sessions require separate device tests.

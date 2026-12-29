#ifndef XDESK_MEDIA_H
#define XDESK_MEDIA_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

#if defined(_WIN32) || defined(__CYGWIN__)
#  if defined(XDESK_MEDIA_EXPORTS)
#    define XDESK_MEDIA_API __declspec(dllexport)
#  elif defined(XDESK_MEDIA_STATIC)
#    define XDESK_MEDIA_API
#  else
#    define XDESK_MEDIA_API __declspec(dllimport)
#  endif
#else
#  if defined(__GNUC__) && __GNUC__ >= 4
#    define XDESK_MEDIA_API __attribute__((visibility("default")))
#  else
#    define XDESK_MEDIA_API
#  endif
#endif

#define XDESK_MEDIA_ABI_VERSION 2

typedef enum XDeskMediaStatus {
    XDESK_OK                =  0,
    XDESK_ERR_INVALID_ARG   = -1,
    XDESK_ERR_NO_ENCODER    = -2,
    XDESK_ERR_OPEN_FAILED   = -3,
    XDESK_ERR_ENCODE_FAILED = -4,
    XDESK_ERR_UNSUPPORTED   = -5,
    XDESK_ERR_NOMEM         = -6,
    XDESK_ERR_AGAIN         = -7
} XDeskMediaStatus;

typedef enum XDeskCodec {
    XDESK_CODEC_H264 = 0,
    XDESK_CODEC_HEVC = 1,
    XDESK_CODEC_AV1  = 2
} XDeskCodec;

typedef enum XDeskBackend {
    XDESK_BACKEND_AUTO     = 0,
    XDESK_BACKEND_NVENC    = 1,
    XDESK_BACKEND_AMF      = 2,
    XDESK_BACKEND_QSV      = 3,
    XDESK_BACKEND_VAAPI    = 4,
    XDESK_BACKEND_OPENH264 = 5
} XDeskBackend;

struct AVFrame;

typedef struct XDeskEncConfig {
    int32_t      width;
    int32_t      height;
    int32_t      fps;
    int32_t      bitrate_kbps;
    int32_t      gop_frames;
    XDeskCodec   codec;
    int32_t      chroma_444;
    int32_t      hdr10;
    int32_t      intra_refresh;
    XDeskBackend prefer_backend;
    /* Optional opaque AVBufferRef* (AVHWFramesContext) for zero-copy hwframe input. */
    void        *hw_frames_ctx;
} XDeskEncConfig;

/* Registration in libavcodec only. No hardware claim. */
typedef struct XDeskEncCandidate {
    char name[64];
    XDeskCodec codec;
    XDeskBackend backend;
} XDeskEncCandidate;

/* Configuration of one session that actually produced a packet. */
typedef struct XDeskEncCaps {
    XDeskEncCandidate encoder;
    int32_t width, height, fps;
    int32_t chroma_444, hdr10;
    int32_t vbv_bits;  /* Requested rate-control buffer, not measured latency. */
} XDeskEncCaps;

typedef struct XDeskEncodedPacket {
    const uint8_t *data;
    size_t         size;
    int64_t        pts;
    int32_t        is_keyframe;
    int32_t        hdr10;
} XDeskEncodedPacket;

typedef struct XDeskEncContext XDeskEncContext;

XDESK_MEDIA_API int xdesk_media_abi_version(void);

#if defined(_WIN32)
/* Same D3D11 device as capture. The returned texture is borrowed until submit
 * or close. Serialize acquire -> video processor blit -> submit with retunes. */
XDESK_MEDIA_API XDeskEncContext *xdesk_d3d11_open(const XDeskEncConfig *cfg, void *device);
XDESK_MEDIA_API int xdesk_d3d11_acquire(XDeskEncContext *ctx, void **texture);
XDESK_MEDIA_API int xdesk_d3d11_submit(XDeskEncContext *ctx, int64_t pts, XDeskEncodedPacket *out);
#endif

/*
 * Optional hook for NVIDIA MIT NvEncoderD3D11 Reference Frame Invalidation (RFI)
 * and Long-Term Reference (LTR) extensions. Stock LGPL libavcodec does not expose
 * NvEncInvalidateRefFrames directly; registering a hook lets native NVENC builds
 * intercept xdesk_enc_invalidate_ref() without breaking ABI compatibility.
 */
typedef int (*XDeskInvalidateRefHook)(void *user_data, uint64_t frame_id);

/*
 * Lists catalog entries registered in the linked libraries on this platform.
 * If out is NULL or max_count <= 0, returns the total count of available encoders.
 * Otherwise writes up to max_count entries and returns the number written.
 */
XDESK_MEDIA_API int xdesk_enc_probe(XDeskEncCandidate *out, int max_count);

/*
 * Opens a low-latency LGPL libavcodec encoder matching cfg.
 * Returns NULL if no suitable encoder is available or initialization fails.
 */
XDESK_MEDIA_API XDeskEncContext *xdesk_enc_open(const XDeskEncConfig *cfg);

/*
 * Returns XDESK_ERR_AGAIN and clears out until the first non-empty packet.
 * Describes the active input configuration only. FPS is the requested rate.
 */
XDESK_MEDIA_API int xdesk_enc_get_caps(const XDeskEncContext *ctx, XDeskEncCaps *out);

/*
 * Encodes a host-memory NV12 frame (8-bit Y + interleaved UV planes).
 * When the active encoder expects YUV420P (e.g. libopenh264), UV is deinterleaved
 * automatically. out_pkt->data remains valid until the next encode or close call.
 */
XDESK_MEDIA_API int xdesk_enc_encode_nv12(
    XDeskEncContext    *ctx,
    const uint8_t      *y_plane,
    int                 y_stride,
    const uint8_t      *uv_plane,
    int                 uv_stride,
    int64_t             pts,
    XDeskEncodedPacket *out_pkt
);

/*
 * Accepts a reference-counted hardware frame (e.g. D3D11 or VAAPI) from
 * the pool supplied to xdesk_enc_open. The caller retains its reference.
 * out_pkt->data remains valid until the next encode or close call.
 */
XDESK_MEDIA_API int xdesk_enc_encode_hwframe(
    XDeskEncContext      *ctx,
    const struct AVFrame *frame,
    int64_t               pts,
    XDeskEncodedPacket   *out_pkt
);

/*
 * Serialize with encode/close. A change opens a replacement on the same
 * backend before retiring the old encoder. Failure preserves the old session.
 * The next frame requests an IDR. Caller-supplied hardware pools are retained.
 * Custom reference hooks
 * require caller-managed reconfiguration (XDESK_ERR_UNSUPPORTED).
 */
XDESK_MEDIA_API int xdesk_enc_set_bitrate(XDeskEncContext *ctx, int32_t kbps);

/*
 * Schedules an IDR / keyframe on the next encoded frame.
 */
XDESK_MEDIA_API int xdesk_enc_request_keyframe(XDeskEncContext *ctx);

/*
 * Registers an optional RFI/LTR invalidation hook (e.g. NVIDIA MIT NvEncoderD3D11).
 */
XDESK_MEDIA_API int xdesk_enc_set_invalidate_ref_hook(
    XDeskEncContext       *ctx,
    XDeskInvalidateRefHook hook,
    void                  *user_data
);

/*
 * Invalidates a reference frame by frame_id when an RFI/LTR hook is installed.
 * Returns XDESK_ERR_UNSUPPORTED if the active LGPL libavcodec backend has no RFI hook.
 */
XDESK_MEDIA_API int xdesk_enc_invalidate_ref(XDeskEncContext *ctx, uint64_t frame_id);

/*
 * Releases all encoder resources. Safe to call with NULL.
 */
XDESK_MEDIA_API void xdesk_enc_close(XDeskEncContext *ctx);

#ifdef __cplusplus
}
#endif

#endif /* XDESK_MEDIA_H */

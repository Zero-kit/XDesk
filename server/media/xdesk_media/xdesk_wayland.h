#pragma once
#include "xdesk_media.h"

/* Optional Linux exports. The caller retains the portal fd. Only compressed
 * packets cross this boundary, with the same lifetime as xdesk_enc_encode_hwframe.
 * Width/height are supplied by PipeWire. Serialize all calls per session. */
typedef struct XDeskWayland XDeskWayland;
XDESK_MEDIA_API XDeskWayland *xdesk_wayland_open(int fd, uint32_t node, const XDeskEncConfig *cfg);
XDESK_MEDIA_API int xdesk_wayland_next(XDeskWayland *s, int64_t pts, int force, XDeskEncodedPacket *out);
XDESK_MEDIA_API int xdesk_wayland_retune(XDeskWayland *s, int32_t kbps);
XDESK_MEDIA_API void xdesk_wayland_close(XDeskWayland *s);

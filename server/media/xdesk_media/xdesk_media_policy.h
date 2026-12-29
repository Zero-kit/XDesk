#pragma once

#include <libavcodec/avcodec.h>
#include <libavutil/avutil.h>
#include <string.h>

static inline int xdesk_libav_allowed(void) {
    return strncmp(avcodec_license(), "LGPL", 4) == 0 &&
           strncmp(avutil_license(), "LGPL", 4) == 0;
}

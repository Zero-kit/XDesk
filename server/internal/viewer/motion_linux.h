#pragma once

#include "motion.h"
#include <stdint.h>

// SDL ticks wrap around. Subtract them as unsigned values and stop ticking
// once the panel has settled, including when no new video frames arrive.
typedef struct {
    uint32_t start;
    uint32_t last;
    int running;
} XDeskPanelMotion;

static inline float xdesk_panel_progress(XDeskPanelMotion *motion, uint32_t now, int *redraw) {
    if (!motion->running) return 1;
    uint32_t elapsed = now - motion->start;
    if (elapsed >= XD_PANEL_MS) {
        motion->running = 0;
        *redraw = 1;
        return 1;
    }
    if (now - motion->last >= 16) {
        motion->last = now;
        *redraw = 1;
    }
    static const float curve[] = XD_EASE_SAMPLES;
    float i = (float)elapsed * (sizeof(curve) / sizeof(curve[0]) - 1) / XD_PANEL_MS;
    int n = (int)i;
    return curve[n] + (curve[n + 1] - curve[n]) * (i - n);
}

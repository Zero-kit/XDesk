#ifndef XDESK_VIEWER_AUDIO_OUTPUT_DARWIN_H
#define XDESK_VIEWER_AUDIO_OUTPUT_DARWIN_H

#include <stdint.h>

int xdesk_played_audio(void);
void xdesk_viewer_pcm(const int16_t *samples, int frames);

#endif

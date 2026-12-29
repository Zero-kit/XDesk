#import "../audio_resample_darwin.h"
#include <assert.h>

int main(void) {
    @autoreleasepool {
        StereoResampler state = {0};
        const int rates[] = {44100, 48000, 96000};
        for (int i = 0; i < 3; i++) {
            int rate = rates[i];
            int frames = 0;
            for (int pos = 0; pos < rate; pos += 257) {
                int n = MIN(257, rate - pos);
                NSMutableData *pcm = [NSMutableData dataWithLength:n * 4];
                int16_t *p = pcm.mutableBytes;
                for (int i = 0; i < n; i++) p[i * 2] = 10000;
                NSData *out = stereo48k(&state, pcm, rate);
                assert(out && out.length % 4 == 0);
                const int16_t *samples = out.bytes;
                for (int i = 0; i < out.length / 4; i++, frames++) {
                    if (frames > 256) assert(abs(samples[2*i] - 10000) < 20);
                    assert(abs(samples[2*i+1]) < 10);
                }
            }
            printf("%d Hz -> %d frames\n", rate, frames);
            assert(frames <= 48001 && frames >= 47744);
        }
        resetResampler(&state);
    }
}

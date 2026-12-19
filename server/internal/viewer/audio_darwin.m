//go:build darwin && cgo

#import <AVFoundation/AVFoundation.h>
#import "ui_darwin.h"
#import <stdatomic.h>
#import <time.h>

static _Atomic uint64_t lastOutput;
int xdesk_played_audio(void) {
    uint64_t last = atomic_load(&lastOutput);
    return last && clock_gettime_nsec_np(CLOCK_UPTIME_RAW) - last < 1500000000ULL;
}

// Keep engine setup and device changes off the UI and transport threads.
// Bound outstanding 20 ms packets so a stalled output cannot accumulate a
// delayed soundtrack. Each scheduled buffer owns a copy of its PCM.
void xdesk_viewer_pcm(const int16_t *samples, int frames) {
    static dispatch_once_t once;
    static dispatch_queue_t queue;
    static dispatch_semaphore_t slots;
    static AVAudioEngine *engine;
    static AVAudioPlayerNode *player;
    static AVAudioFormat *format;
    dispatch_once(&once, ^{
        queue = dispatch_queue_create("io.xdesk.viewer.audio", DISPATCH_QUEUE_SERIAL);
        slots = dispatch_semaphore_create(6);
        format = [[AVAudioFormat alloc] initStandardFormatWithSampleRate:48000 channels:2];
    });
    if (!samples || frames <= 0) {
        dispatch_async(queue, ^{
            [player stop];
            atomic_store(&lastOutput, 0);
            [engine stop];
            player = nil;
            engine = nil;
        });
        return;
    }
    if (dispatch_semaphore_wait(slots, DISPATCH_TIME_NOW) != 0) return;
    @autoreleasepool {
        AVAudioPCMBuffer *buffer = [[AVAudioPCMBuffer alloc] initWithPCMFormat:format frameCapacity:frames];
        buffer.frameLength = frames;
        float *const *channels = buffer.floatChannelData;
        if (!channels) { dispatch_semaphore_signal(slots); return; }
        for (int i = 0; i < frames; ++i) {
            channels[0][i] = samples[2*i] / 32768.0f;
            channels[1][i] = samples[2*i+1] / 32768.0f;
        }
        dispatch_async(queue, ^{
            NSError *error = nil;
            if (!engine) {
                engine = [AVAudioEngine new];
                player = [AVAudioPlayerNode new];
                [engine attachNode:player];
#if __MAC_OS_X_VERSION_MAX_ALLOWED >= 270000
                if (@available(macOS 27.0, *)) {
                    if (![engine connect:player to:engine.mainMixerNode format:format error:&error]) {
                        NSLog(@"[viewer] audio mixer unavailable: %@", error);
                        player = nil;
                        engine = nil;
                        dispatch_semaphore_signal(slots);
                        return;
                    }
                } else
#endif
                {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
                    [engine connect:player to:engine.mainMixerNode format:format];
#pragma clang diagnostic pop
                }
            }
            if (!engine.running && ![engine startAndReturnError:&error]) {
                NSLog(@"[viewer] audio output unavailable: %@", error);
                dispatch_semaphore_signal(slots);
                return;
            }
            [player scheduleBuffer:buffer completionCallbackType:AVAudioPlayerNodeCompletionDataPlayedBack
                completionHandler:^(AVAudioPlayerNodeCompletionCallbackType type) {
                    if (type == AVAudioPlayerNodeCompletionDataPlayedBack)
                        atomic_store(&lastOutput, clock_gettime_nsec_np(CLOCK_UPTIME_RAW));
                    dispatch_semaphore_signal(slots);
                }];
            if (!player.playing) {
#if __MAC_OS_X_VERSION_MAX_ALLOWED >= 270000
                if (@available(macOS 27.0, *)) {
                    if (![player playAndReturnError:&error]) {
                        NSLog(@"[viewer] audio playback unavailable: %@", error);
                        [player stop];
                    }
                } else
#endif
                {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
                    [player play];
#pragma clang diagnostic pop
                }
            }
        });
    }
}

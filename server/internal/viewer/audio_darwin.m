//go:build darwin && cgo

#import <AudioToolbox/AudioToolbox.h>
#import <Foundation/Foundation.h>
#import "ui_darwin.h"
#import <stdatomic.h>
#import <string.h>
#import <time.h>

// Lock-free playback heartbeat + CoreAudio AudioQueue output.
// AudioQueue natively handles 48 kHz stereo PCM16, hardware sample-rate
// conversion, and live output device changes (AirPods / Bluetooth / HDMI)
// without AVAudioEngine graph invalidation or semaphore leaks.
static _Atomic uint64_t lastOutput;
static _Atomic int32_t queuedCount;
static _Atomic uint64_t queueGen;

int xdesk_played_audio(void) {
    uint64_t last = atomic_load(&lastOutput);
    return last && clock_gettime_nsec_np(CLOCK_UPTIME_RAW) - last < 1500000000ULL;
}

static AudioQueueRef gAudioQueue = NULL;
static BOOL gAudioStarted = NO;
static BOOL gLoggedStart = NO;

static void xdeskAudioQueueCallback(void *inUserData, AudioQueueRef inAQ, AudioQueueBufferRef inBuffer) {
    uint64_t bufGen = (uint64_t)(uintptr_t)inUserData;
    AudioQueueFreeBuffer(inAQ, inBuffer);
    if (bufGen == atomic_load(&queueGen)) {
        int32_t prev = atomic_fetch_sub(&queuedCount, 1);
        if (prev <= 0) {
            atomic_store(&queuedCount, 0);
        }
        atomic_store(&lastOutput, clock_gettime_nsec_np(CLOCK_UPTIME_RAW));
    }
}

static void xdeskAudioTeardownLocked(void) {
    atomic_fetch_add(&queueGen, 1);
    atomic_store(&queuedCount, 0);
    atomic_store(&lastOutput, 0);
    if (gAudioQueue != NULL) {
        AudioQueueStop(gAudioQueue, true);
        AudioQueueDispose(gAudioQueue, true);
        gAudioQueue = NULL;
    }
    gAudioStarted = NO;
}

static BOOL xdeskAudioEnsureLocked(void) {
    if (gAudioQueue != NULL) {
        return YES;
    }
    AudioStreamBasicDescription fmt;
    memset(&fmt, 0, sizeof(fmt));
    fmt.mSampleRate = 48000.0;
    fmt.mFormatID = kAudioFormatLinearPCM;
    fmt.mFormatFlags = kLinearPCMFormatFlagIsSignedInteger | kLinearPCMFormatFlagIsPacked;
    fmt.mFramesPerPacket = 1;
    fmt.mChannelsPerFrame = 2;
    fmt.mBitsPerChannel = 16;
    fmt.mBytesPerFrame = 4;
    fmt.mBytesPerPacket = 4;

    uint64_t gen = atomic_load(&queueGen);
    OSStatus st = AudioQueueNewOutput(&fmt, xdeskAudioQueueCallback, (void *)(uintptr_t)gen, NULL, NULL, 0, &gAudioQueue);
    if (st != noErr || gAudioQueue == NULL) {
        NSLog(@"[viewer] AudioQueueNewOutput failed: %d", (int)st);
        gAudioQueue = NULL;
        return NO;
    }
    AudioQueueSetParameter(gAudioQueue, kAudioQueueParam_Volume, 1.0f);
    gAudioStarted = NO;
    return YES;
}

void xdesk_viewer_pcm(const int16_t *samples, int frames) {
    static dispatch_once_t once;
    static dispatch_queue_t queue;
    dispatch_once(&once, ^{
        queue = dispatch_queue_create("io.xdesk.viewer.audio", DISPATCH_QUEUE_SERIAL);
    });

    if (!samples || frames <= 0) {
        dispatch_async(queue, ^{
            xdeskAudioTeardownLocked();
        });
        return;
    }

    // Drop excess packets if output stalls so latency stays bounded (~160 ms max).
    if (atomic_load(&queuedCount) >= 8) {
        return;
    }

    UInt32 byteSize = (UInt32)(frames * 2 * (int)sizeof(int16_t));
    NSData *pcmCopy = [NSData dataWithBytes:samples length:byteSize];
    if (!pcmCopy) {
        return;
    }

    dispatch_async(queue, ^{
        if (!xdeskAudioEnsureLocked()) {
            return;
        }
        AudioQueueBufferRef buf = NULL;
        OSStatus st = AudioQueueAllocateBuffer(gAudioQueue, byteSize, &buf);
        if (st != noErr || buf == NULL) {
            NSLog(@"[viewer] AudioQueueAllocateBuffer failed: %d", (int)st);
            xdeskAudioTeardownLocked();
            return;
        }
        memcpy(buf->mAudioData, pcmCopy.bytes, byteSize);
        buf->mAudioDataByteSize = byteSize;

        atomic_fetch_add(&queuedCount, 1);
        st = AudioQueueEnqueueBuffer(gAudioQueue, buf, 0, NULL);
        if (st != noErr) {
            NSLog(@"[viewer] AudioQueueEnqueueBuffer failed: %d", (int)st);
            AudioQueueFreeBuffer(gAudioQueue, buf);
            xdeskAudioTeardownLocked();
            return;
        }
        if (!gAudioStarted) {
            st = AudioQueueStart(gAudioQueue, NULL);
            if (st != noErr) {
                NSLog(@"[viewer] AudioQueueStart failed: %d", (int)st);
                xdeskAudioTeardownLocked();
                return;
            }
            gAudioStarted = YES;
            if (!gLoggedStart) {
                gLoggedStart = YES;
                NSLog(@"[viewer] macOS AudioQueue playback started (48 kHz stereo PCM16)");
            }
        }
    });
}

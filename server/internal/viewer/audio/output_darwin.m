//go:build darwin && cgo

#import <AudioToolbox/AudioToolbox.h>
#import <Foundation/Foundation.h>
#import "output_darwin.h"
#import <pthread.h>
#import <stdatomic.h>
#import <string.h>
#import <time.h>

// Lock-free playback heartbeat + CoreAudio AudioQueue output with a fixed
// pre-allocated buffer pool (zero per-packet AudioQueueAllocateBuffer/Free churn).
#define XDESK_AQ_POOL_SIZE 8
#define XDESK_AQ_BUF_CAP   16384

static _Atomic uint64_t lastOutput;


int xdesk_played_audio(void) {
    uint64_t last = atomic_load(&lastOutput);
    return last && clock_gettime_nsec_np(CLOCK_UPTIME_RAW) - last < 1500000000ULL;
}

static AudioQueueRef gAudioQueue = NULL;
static BOOL gAudioStarted = NO;
static BOOL gLoggedStart = NO;
static pthread_mutex_t gPoolMu = PTHREAD_MUTEX_INITIALIZER;
static AudioQueueBufferRef gFreeBufs[XDESK_AQ_POOL_SIZE];
static int gFreeCount = 0;
static uint64_t queueGen;
static int pendingCount;
static int queuedCount;

static void xdeskAudioQueueCallback(void *inUserData, AudioQueueRef inAQ, AudioQueueBufferRef inBuffer) {
    (void)inAQ;
    uint64_t bufGen = (uint64_t)(uintptr_t)inUserData;
    pthread_mutex_lock(&gPoolMu);
    if (bufGen == queueGen && queuedCount > 0) {
        gFreeBufs[gFreeCount++] = inBuffer;
        --queuedCount;
        atomic_store(&lastOutput, clock_gettime_nsec_np(CLOCK_UPTIME_RAW));
    }
    pthread_mutex_unlock(&gPoolMu);
}

static void xdeskAudioTeardownLocked(void) {
    pthread_mutex_lock(&gPoolMu);
    ++queueGen;
    queuedCount = 0;
    gFreeCount = 0;
    atomic_store(&lastOutput, 0);
    pthread_mutex_unlock(&gPoolMu);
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

    uint64_t gen = queueGen; // Only the serial dispatch queue changes the generation.
    OSStatus st = AudioQueueNewOutput(&fmt, xdeskAudioQueueCallback, (void *)(uintptr_t)gen, NULL, NULL, 0, &gAudioQueue);
    if (st != noErr || gAudioQueue == NULL) {
        NSLog(@"[viewer] AudioQueueNewOutput failed: %d", (int)st);
        gAudioQueue = NULL;
        return NO;
    }
    AudioQueueSetParameter(gAudioQueue, kAudioQueueParam_Volume, 1.0f);

    pthread_mutex_lock(&gPoolMu);
    gFreeCount = 0;
    for (int i = 0; i < XDESK_AQ_POOL_SIZE; i++) {
        AudioQueueBufferRef buf = NULL;
        if (AudioQueueAllocateBuffer(gAudioQueue, XDESK_AQ_BUF_CAP, &buf) == noErr && buf != NULL) {
            gFreeBufs[gFreeCount++] = buf;
        }
    }
    int allocated = gFreeCount;
    pthread_mutex_unlock(&gPoolMu);

    if (allocated == 0) {
        xdeskAudioTeardownLocked();
        return NO;
    }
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

    // Drop excess packets if output stalls so latency stays bounded (~120 ms max).
    pthread_mutex_lock(&gPoolMu);
    if (pendingCount + queuedCount >= XDESK_AQ_POOL_SIZE - 2) {
        pthread_mutex_unlock(&gPoolMu);
        return;
    }
    ++pendingCount;
    pthread_mutex_unlock(&gPoolMu);

    const int frameBytes = 2 * sizeof(int16_t);
    const int maxFrames = XDESK_AQ_BUF_CAP / frameBytes;
    UInt32 byteSize = (frames < maxFrames ? frames : maxFrames) * frameBytes;
    NSData *pcmCopy = [NSData dataWithBytes:samples length:byteSize];
    if (!pcmCopy) {
        pthread_mutex_lock(&gPoolMu);
        --pendingCount;
        pthread_mutex_unlock(&gPoolMu);
        return;
    }

    dispatch_async(queue, ^{
        BOOL ready = xdeskAudioEnsureLocked();
        AudioQueueBufferRef buf = NULL;
        pthread_mutex_lock(&gPoolMu);
        --pendingCount;
        if (ready && gFreeCount > 0) {
            buf = gFreeBufs[--gFreeCount];
            ++queuedCount;
        }
        pthread_mutex_unlock(&gPoolMu);
        if (buf == NULL) {
            return;
        }

        memcpy(buf->mAudioData, pcmCopy.bytes, byteSize);
        buf->mAudioDataByteSize = byteSize;

        OSStatus st = AudioQueueEnqueueBuffer(gAudioQueue, buf, 0, NULL);
        if (st != noErr) {
            NSLog(@"[viewer] AudioQueueEnqueueBuffer failed: %d", (int)st);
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
                NSLog(@"[viewer] macOS AudioQueue playback started (48 kHz stereo PCM16, pooled buffers)");
            }
        }
    });
}

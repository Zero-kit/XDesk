#import "audio_tap_darwin.h"
#import "audio_resample_darwin.h"

#import <CoreAudio/CoreAudio.h>
#import <Foundation/Foundation.h>
#include <dlfcn.h>
#include <math.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <time.h>
#include <unistd.h>
#include <stdlib.h>
#include <string.h>

#if defined(__has_include)
#if __has_include(<CoreAudio/AudioHardwareTaps.h>)
#import <CoreAudio/AudioHardwareTaps.h>
#endif
#if __has_include(<CoreAudio/CATapDescription.h>)
#import <CoreAudio/CATapDescription.h>
#endif
#endif

// Fallback constants for older CommandLineTools SDKs that do not ship AudioHardwareTaps.h.
#ifndef kAudioTapPropertyUID
#define kAudioTapPropertyUID 'tuid'
#endif
#ifndef kAudioTapPropertyFormat
#define kAudioTapPropertyFormat 'tfmt'
#endif
#ifndef kAudioAggregateDeviceTapListKey
#define kAudioAggregateDeviceTapListKey "taps"
#endif
#ifndef kAudioAggregateDeviceTapAutoStartKey
#define kAudioAggregateDeviceTapAutoStartKey "tapautostart"
#endif
#ifndef kAudioSubTapUIDKey
#define kAudioSubTapUIDKey "uid"
#endif
#ifndef kAudioSubTapDriftCompensationKey
#define kAudioSubTapDriftCompensationKey "drift"
#endif

@protocol XDeskCATapDescription <NSObject>
- (instancetype)initStereoGlobalTapButExcludeProcesses:(NSArray<NSNumber *> *)processes;
@property (nonatomic, copy) NSUUID *UUID;
@property (nonatomic, copy) NSString *name;
@property (nonatomic, assign) NSInteger muteBehavior;
@end

typedef OSStatus (*XDeskCreateProcessTapFn)(id description, AudioObjectID *outTapID);
typedef OSStatus (*XDeskDestroyProcessTapFn)(AudioObjectID inTapID);

static XDeskCreateProcessTapFn resolveCreateProcessTap(void) {
    static XDeskCreateProcessTapFn fn = NULL;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        fn = (XDeskCreateProcessTapFn)dlsym(RTLD_DEFAULT, "AudioHardwareCreateProcessTap");
    });
    return fn;
}

static XDeskDestroyProcessTapFn resolveDestroyProcessTap(void) {
    static XDeskDestroyProcessTapFn fn = NULL;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        fn = (XDeskDestroyProcessTapFn)dlsym(RTLD_DEFAULT, "AudioHardwareDestroyProcessTap");
    });
    return fn;
}

enum { TapSlots = 8, TapMaxFrames = 8192, TapPlaneBytes = TapMaxFrames * 2 * sizeof(float) };

typedef struct {
    UInt32 frames;
    UInt32 channels;
    bool separateRight;
    _Alignas(float) unsigned char left[TapPlaneBytes];
    _Alignas(float) unsigned char right[TapPlaneBytes];
} TapPacket;

typedef struct {
    _Atomic uint32_t readIndex;
    _Atomic uint32_t writeIndex;
    _Atomic bool started;
    _Atomic bool stopping;
    _Atomic bool workerWaiting;
    void *wake; // Retained dispatch semaphore for the experimental wake path.
    uint64_t handle;
    double sampleRate;
    UInt32 channels;
    bool floatingPoint;
    bool planar;
    StereoResampler resampler; // Used only by the worker after the ring is published.
    UInt32 outputCapacity;
    int16_t *converted;
    int16_t pcm[TapMaxFrames * 2];
    TapPacket packets[TapSlots];
} TapRing;

static void freeTapRing(TapRing *ring) {
    if (!ring) return;
    resetResampler(&ring->resampler);
    free(ring->converted);
    if (ring->wake) (void)CFBridgingRelease(ring->wake);
    free(ring);
}

static inline void wakeTapWorker(TapRing *ring) {
    if (ring->wake && atomic_exchange_explicit(&ring->workerWaiting, false, memory_order_acq_rel)) {
        dispatch_semaphore_signal((__bridge dispatch_semaphore_t)ring->wake);
    }
}

static void stopTapWorker(TapRing *ring) {
    atomic_store_explicit(&ring->stopping, true, memory_order_release);
    wakeTapWorker(ring);
}

@interface XDeskCoreAudioTapSession : NSObject {
@public
    TapRing *ring;
}
@property (nonatomic, assign) AudioObjectID tapID;
@property (nonatomic, assign) AudioObjectID aggID;
@property (nonatomic, assign) AudioDeviceIOProcID ioProcID;
@property (nonatomic, assign) pthread_t worker;
@end

@implementation XDeskCoreAudioTapSession
- (void)dealloc {
    freeTapRing(ring);
}
@end

static NSMutableDictionary<NSNumber *, XDeskCoreAudioTapSession *> *gTapSessions = nil;
static dispatch_queue_t gTapLockQueue = nil;

static void ensureTapGlobals(void) {
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        gTapSessions = [NSMutableDictionary dictionary];
        gTapLockQueue = dispatch_queue_create("xdesk.coreaudio.tap.lock", DISPATCH_QUEUE_SERIAL);
    });
}

int xdesk_mac_coreaudio_tap_supported(void) {
    if (@available(macOS 14.2, *)) {
        const char *disabled = getenv("XDESK_DISABLE_COREAUDIO_TAP");
        if (disabled && strcmp(disabled, "1") == 0) {
            return 0;
        }
        if (NSClassFromString(@"CATapDescription") == nil) {
            return 0;
        }
        return (resolveCreateProcessTap() != NULL && resolveDestroyProcessTap() != NULL) ? 1 : 0;
    }
    return 0;
}

// Single producer (device IOProc), single consumer (worker). The IOProc
// touches only preallocated storage and does not call Objective-C or Go.
static void queueTapAudio(TapRing *ring, const AudioBufferList *abl) {
    if (!abl || abl->mNumberBuffers == 0 || atomic_load_explicit(&ring->stopping, memory_order_relaxed)) return;
    uint32_t write = atomic_load_explicit(&ring->writeIndex, memory_order_relaxed);
    uint32_t read = atomic_load_explicit(&ring->readIndex, memory_order_acquire);
    if (write - read >= TapSlots) return;

    const AudioBuffer *left = &abl->mBuffers[0];
    const AudioBuffer *right = ring->planar && abl->mNumberBuffers > 1 ? &abl->mBuffers[1] : NULL;
    if (!left->mData || (right && !right->mData)) return;
    if (ring->planar && (left->mNumberChannels > 1 || (right && right->mNumberChannels > 1))) return;
    UInt32 channels = ring->planar ? 1 : (left->mNumberChannels ?: ring->channels);
    if (channels == 0 || channels > 32) return;
    UInt32 sampleBytes = ring->floatingPoint ? sizeof(float) : sizeof(int16_t);
    UInt32 stride = channels * sampleBytes;
    UInt32 frames = left->mDataByteSize / stride;
    if (right && right->mDataByteSize / sampleBytes < frames) frames = right->mDataByteSize / sampleBytes;
    if (frames == 0 || frames > TapMaxFrames || frames > TapPlaneBytes / stride) return;

    TapPacket *packet = &ring->packets[write % TapSlots];
    memcpy(packet->left, left->mData, frames * stride);
    if (right) memcpy(packet->right, right->mData, frames * sampleBytes);
    packet->frames = frames;
    packet->channels = channels;
    packet->separateRight = right != NULL;
    atomic_store_explicit(&ring->writeIndex, write + 1, memory_order_release);
    wakeTapWorker(ring);
}

static float tapSample(const TapRing *ring, const unsigned char *plane, size_t index) {
    // The source is a byte buffer, including on hosts that require aligned PCM.
    if (ring->floatingPoint) {
        float value;
        memcpy(&value, plane + index * sizeof(value), sizeof(value));
        return isfinite(value) ? value : 0;
    }
    int16_t value;
    memcpy(&value, plane + index * sizeof(value), sizeof(value));
    return (float)value / 32768.0f;
}

static float tapChannel(const TapRing *ring, const TapPacket *packet, UInt32 frame, bool right) {
    if (right && packet->separateRight) return tapSample(ring, packet->right, frame);
    size_t index = (size_t)frame * packet->channels + (right && packet->channels > 1);
    return tapSample(ring, packet->left, index);
}

static void dispatchTapPacket(TapRing *ring, const TapPacket *packet) {
    for (UInt32 i = 0; i < packet->frames; i++) {
        for (int right = 0; right < 2; right++) {
            float value = tapChannel(ring, packet, i, right != 0);
            ring->pcm[i * 2 + right] = (int16_t)(fmaxf(-1, fminf(1, value)) * 32767.0f);
        }
    }
    if (ring->sampleRate == 48000) {
        xdeskOnTapAudioPCM(ring->handle, ring->pcm, packet->frames * 4);
        return;
    }
    UInt32 frames = ring->outputCapacity;
    if (!prepareStereoResampler(&ring->resampler, ring->sampleRate) ||
        !convertStereo48k(&ring->resampler, ring->pcm, packet->frames, ring->converted, &frames)) {
        return;
    }
    if (frames) xdeskOnTapAudioPCM(ring->handle, ring->converted, frames * 4);
}

static void *consumeTapAudio(void *arg) {
    TapRing *ring = arg;
    const struct timespec pause = { .tv_nsec = 4000000 };
    while (!atomic_load_explicit(&ring->stopping, memory_order_acquire)) {
        uint32_t read = atomic_load_explicit(&ring->readIndex, memory_order_relaxed);
        uint32_t write = atomic_load_explicit(&ring->writeIndex, memory_order_acquire);
        if (read == write || !atomic_load_explicit(&ring->started, memory_order_acquire)) {
            if (!ring->wake) {
                nanosleep(&pause, NULL);
                continue;
            }
            // Arm before rechecking the ring so an enqueue or shutdown
            // cannot race the transition from an empty queue to sleep.
            atomic_exchange_explicit(&ring->workerWaiting, true, memory_order_acq_rel);
            bool shouldWait = !atomic_load_explicit(&ring->stopping, memory_order_acquire) &&
                (read == atomic_load_explicit(&ring->writeIndex, memory_order_acquire) ||
                 !atomic_load_explicit(&ring->started, memory_order_acquire));
            if (!shouldWait && atomic_exchange_explicit(&ring->workerWaiting, false, memory_order_acq_rel)) {
                continue;
            }
            // If the producer already claimed the wake, consume its signal
            // even when the recheck found work. This keeps the count bounded.
            dispatch_semaphore_wait((__bridge dispatch_semaphore_t)ring->wake, DISPATCH_TIME_FOREVER);
            continue;
        }
        dispatchTapPacket(ring, &ring->packets[read % TapSlots]);
        atomic_store_explicit(&ring->readIndex, read + 1, memory_order_release);
    }
    return NULL;
}

static TapRing *createTapRing(uint64_t handle, AudioStreamBasicDescription format) {
    bool floating = (format.mFormatFlags & kAudioFormatFlagIsFloat) != 0;
    bool planar = (format.mFormatFlags & kAudioFormatFlagIsNonInterleaved) != 0;
    if (format.mFormatID != kAudioFormatLinearPCM || !isfinite(format.mSampleRate) ||
        format.mSampleRate < 8000 || format.mSampleRate > 768000 ||
        format.mChannelsPerFrame == 0 || format.mChannelsPerFrame > 32 ||
        format.mBitsPerChannel != (floating ? 32 : 16) ||
        (!floating && !(format.mFormatFlags & kAudioFormatFlagIsSignedInteger)) ||
        (format.mFormatFlags & kAudioFormatFlagIsBigEndian) ||
        format.mBytesPerFrame != (floating ? sizeof(float) : sizeof(int16_t)) * (planar ? 1 : format.mChannelsPerFrame)) {
        return NULL;
    }
    TapRing *ring = calloc(1, sizeof(*ring));
    if (!ring) return NULL;
    // Fault in every packet page before installing the real-time producer.
    const size_t pageSize = (size_t)getpagesize();
    volatile unsigned char *pages = (volatile unsigned char *)ring;
    for (size_t offset = 0; offset < sizeof(*ring); offset += pageSize) pages[offset] = 0;
    pages[sizeof(*ring) - 1] = 0;
    atomic_init(&ring->readIndex, 0);
    atomic_init(&ring->writeIndex, 0);
    atomic_init(&ring->started, false);
    atomic_init(&ring->stopping, false);
    atomic_init(&ring->workerWaiting, false);
    const char *eventWake = getenv("XDESK_COREAUDIO_TAP_WAKE");
    if (eventWake && strcmp(eventWake, "1") == 0) {
        ring->wake = (__bridge_retained void *)dispatch_semaphore_create(0);
    }
    ring->handle = handle;
    ring->sampleRate = format.mSampleRate;
    ring->channels = format.mChannelsPerFrame;
    ring->floatingPoint = floating;
    ring->planar = planar;
    if (!prepareStereoResampler(&ring->resampler, ring->sampleRate)) {
        freeTapRing(ring);
        return NULL;
    }
    if (ring->resampler.converter) {
        ring->outputCapacity = stereo48kCapacity(TapMaxFrames, ring->sampleRate);
        ring->converted = malloc((size_t)ring->outputCapacity * 4);
        if (!ring->converted) {
            freeTapRing(ring);
            return NULL;
        }
    }
    return ring;
}

static void stopTapSession(XDeskCoreAudioTapSession *sess) {
    if (sess->ring) stopTapWorker(sess->ring);
    if (sess.ioProcID) {
        AudioDeviceStop(sess.aggID, sess.ioProcID);
        AudioDeviceDestroyIOProcID(sess.aggID, sess.ioProcID);
    }
    if (sess.worker) pthread_join(sess.worker, NULL);
    AudioHardwareDestroyAggregateDevice(sess.aggID);
    XDeskDestroyProcessTapFn destroyTap = resolveDestroyProcessTap();
    if (destroyTap) destroyTap(sess.tapID);
}

int xdesk_mac_coreaudio_tap_start(uint64_t handle) {
    if (!xdesk_mac_coreaudio_tap_supported()) {
        return -10;
    }
    XDeskCreateProcessTapFn createTap = resolveCreateProcessTap();
    XDeskDestroyProcessTapFn destroyTap = resolveDestroyProcessTap();
    Class tapDescCls = NSClassFromString(@"CATapDescription");
    if (!createTap || !destroyTap || tapDescCls == nil) {
        return -10;
    }

    ensureTapGlobals();
    @autoreleasepool {
        id<XDeskCATapDescription> desc = [(id<XDeskCATapDescription>)[tapDescCls alloc] initStereoGlobalTapButExcludeProcesses:@[]];
        if (!desc) {
            return -1;
        }
        desc.UUID = [NSUUID UUID];
        desc.name = @"XDesk System Audio Tap";
        desc.muteBehavior = 0; // CATapUnmuted

        AudioObjectID tapID = kAudioObjectUnknown;
        OSStatus st = createTap(desc, &tapID);
        if (st != noErr || tapID == kAudioObjectUnknown) {
            NSLog(@"[xdesk-mac] AudioHardwareCreateProcessTap failed: %d", (int)st);
            return (int)st != 0 ? (int)st : -2;
        }

        // Read tap UID string
        CFStringRef tapUIDRef = NULL;
        UInt32 uidSize = sizeof(CFStringRef);
        AudioObjectPropertyAddress uidAddr = {
            (AudioObjectPropertySelector)kAudioTapPropertyUID,
            kAudioObjectPropertyScopeGlobal,
            kAudioObjectPropertyElementMain
        };
        st = AudioObjectGetPropertyData(tapID, &uidAddr, 0, NULL, &uidSize, &tapUIDRef);
        NSString *tapUID = tapUIDRef ? CFBridgingRelease(tapUIDRef) : desc.UUID.UUIDString;
        if (st != noErr || !tapUID.length) {
            tapUID = desc.UUID.UUIDString;
        }

        NSString *aggUID = [NSString stringWithFormat:@"com.xdesk.audiotap.%llu.%@",
                            (unsigned long long)handle, [NSUUID UUID].UUIDString];
        NSDictionary *aggDesc = @{
            @(kAudioAggregateDeviceNameKey): @"XDesk Audio Tap Device",
            @(kAudioAggregateDeviceUIDKey): aggUID,
            @(kAudioAggregateDeviceIsPrivateKey): @YES,
            @(kAudioAggregateDeviceIsStackedKey): @NO,
            @(kAudioAggregateDeviceTapAutoStartKey): @YES,
            @(kAudioAggregateDeviceTapListKey): @[
                @{
                    @(kAudioSubTapUIDKey): tapUID,
                    @(kAudioSubTapDriftCompensationKey): @YES,
                }
            ],
        };

        AudioObjectID aggID = kAudioObjectUnknown;
        st = AudioHardwareCreateAggregateDevice((__bridge CFDictionaryRef)aggDesc, &aggID);
        if (st != noErr || aggID == kAudioObjectUnknown) {
            NSLog(@"[xdesk-mac] AudioHardwareCreateAggregateDevice failed: %d", (int)st);
            destroyTap(tapID);
            return (int)st != 0 ? (int)st : -3;
        }

        AudioStreamBasicDescription asbd;
        memset(&asbd, 0, sizeof(asbd));
        UInt32 asbdSize = sizeof(asbd);
        AudioObjectPropertyAddress fmtAddr = {
            kAudioDevicePropertyStreamFormat,
            kAudioObjectPropertyScopeInput,
            kAudioObjectPropertyElementMain
        };
        OSStatus fmtSt = AudioObjectGetPropertyData(aggID, &fmtAddr, 0, NULL, &asbdSize, &asbd);
        if (fmtSt != noErr || asbd.mSampleRate == 0) {
            fmtAddr.mSelector = kAudioTapPropertyFormat;
            fmtAddr.mScope = kAudioObjectPropertyScopeGlobal;
            asbdSize = sizeof(asbd);
            fmtSt = AudioObjectGetPropertyData(tapID, &fmtAddr, 0, NULL, &asbdSize, &asbd);
        }
        XDeskCoreAudioTapSession *sess = [XDeskCoreAudioTapSession new];
        sess.tapID = tapID;
        sess.aggID = aggID;
        if (fmtSt == noErr) sess->ring = createTapRing(handle, asbd);
        if (!sess->ring) {
            NSLog(@"[xdesk-mac] unsupported Core Audio Tap format (status=%d)", (int)fmtSt);
            stopTapSession(sess);
            return -6;
        }

        AudioDeviceIOProcID ioProcID = NULL;
        st = AudioDeviceCreateIOProcIDWithBlock(&ioProcID, aggID, NULL, ^(
            const AudioTimeStamp *inNow,
            const AudioBufferList *inInputData,
            const AudioTimeStamp *inInputTime,
            AudioBufferList *outOutputData,
            const AudioTimeStamp *inOutputTime
        ) {
            (void)inNow;
            (void)inInputTime;
            (void)outOutputData;
            (void)inOutputTime;
            queueTapAudio(sess->ring, inInputData);
        });
        sess.ioProcID = ioProcID;
        if (st != noErr || ioProcID == NULL) {
            NSLog(@"[xdesk-mac] AudioDeviceCreateIOProcIDWithBlock failed: %d", (int)st);
            stopTapSession(sess);
            return (int)st != 0 ? (int)st : -4;
        }

        pthread_t worker;
        int threadError = pthread_create(&worker, NULL, consumeTapAudio, sess->ring);
        if (threadError != 0) {
            NSLog(@"[xdesk-mac] Core Audio Tap worker creation failed: %d", threadError);
            stopTapSession(sess);
            return -7;
        }
        sess.worker = worker;

        __block OSStatus startStatus;
        dispatch_sync(gTapLockQueue, ^{
            gTapSessions[@(handle)] = sess;
            startStatus = AudioDeviceStart(aggID, ioProcID);
            if (startStatus == noErr) {
                atomic_store_explicit(&sess->ring->started, true, memory_order_release);
                wakeTapWorker(sess->ring);
            } else {
                [gTapSessions removeObjectForKey:@(handle)];
            }
        });
        if (startStatus != noErr) {
            NSLog(@"[xdesk-mac] AudioDeviceStart failed: %d", (int)startStatus);
            stopTapSession(sess);
            return (int)startStatus;
        }

        return 0;
    }
}

void xdesk_mac_coreaudio_tap_stop(uint64_t handle) {
    ensureTapGlobals();
    __block XDeskCoreAudioTapSession *sess = nil;
    dispatch_sync(gTapLockQueue, ^{
        sess = gTapSessions[@(handle)];
        [gTapSessions removeObjectForKey:@(handle)];
    });
    if (sess) stopTapSession(sess);
}

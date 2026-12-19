#import "audio_tap_darwin.h"

#import <CoreAudio/CoreAudio.h>
#import <Foundation/Foundation.h>
#include <dlfcn.h>
#include <math.h>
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

@interface XDeskCoreAudioTapSession : NSObject
@property (nonatomic, assign) uint64_t handle;
@property (nonatomic, assign) AudioObjectID tapID;
@property (nonatomic, assign) AudioObjectID aggID;
@property (nonatomic, assign) AudioDeviceIOProcID ioProcID;
@property (nonatomic, assign) double sampleRate;
@property (nonatomic, assign) UInt32 channels;
@property (nonatomic, assign) BOOL isFloat;
@property (nonatomic, assign) BOOL isNonInterleaved;
@property (nonatomic, assign) BOOL loggedFirst;
@end

@implementation XDeskCoreAudioTapSession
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

static void convertAndDispatchTapAudio(XDeskCoreAudioTapSession *sess, const AudioBufferList *abl) {
    if (!abl || abl->mNumberBuffers == 0) return;

    UInt32 numBufs = abl->mNumberBuffers;
    UInt32 ch = sess.channels > 0 ? sess.channels : 2;
    UInt32 bytesPerSample = sess.isFloat ? 4 : 2;
    UInt32 srcFrames = 0;

    if (sess.isNonInterleaved && numBufs >= 1) {
        srcFrames = abl->mBuffers[0].mDataByteSize / bytesPerSample;
    } else {
        UInt32 bufCh = abl->mBuffers[0].mNumberChannels > 0 ? abl->mBuffers[0].mNumberChannels : ch;
        srcFrames = abl->mBuffers[0].mDataByteSize / (bytesPerSample * bufCh);
        ch = bufCh;
    }
    if (srcFrames == 0) return;

    // Normalize into interleaved stereo Float32 [-1, 1]
    float *stereoF = (float *)malloc((size_t)srcFrames * 2 * sizeof(float));
    if (!stereoF) return;

    if (sess.isFloat) {
        if (sess.isNonInterleaved && numBufs >= 2) {
            const float *L = (const float *)abl->mBuffers[0].mData;
            const float *R = (const float *)abl->mBuffers[1].mData;
            if (!L || !R) { free(stereoF); return; }
            for (UInt32 i = 0; i < srcFrames; i++) {
                stereoF[i * 2] = L[i];
                stereoF[i * 2 + 1] = R[i];
            }
        } else if (sess.isNonInterleaved && numBufs == 1) {
            const float *M = (const float *)abl->mBuffers[0].mData;
            if (!M) { free(stereoF); return; }
            for (UInt32 i = 0; i < srcFrames; i++) {
                stereoF[i * 2] = M[i];
                stereoF[i * 2 + 1] = M[i];
            }
        } else {
            const float *in = (const float *)abl->mBuffers[0].mData;
            if (!in) { free(stereoF); return; }
            for (UInt32 i = 0; i < srcFrames; i++) {
                float l = in[i * ch];
                float r = ch >= 2 ? in[i * ch + 1] : l;
                stereoF[i * 2] = l;
                stereoF[i * 2 + 1] = r;
            }
        }
    } else {
        const float scale = 1.0f / 32768.0f;
        if (sess.isNonInterleaved && numBufs >= 2) {
            const int16_t *L = (const int16_t *)abl->mBuffers[0].mData;
            const int16_t *R = (const int16_t *)abl->mBuffers[1].mData;
            if (!L || !R) { free(stereoF); return; }
            for (UInt32 i = 0; i < srcFrames; i++) {
                stereoF[i * 2] = (float)L[i] * scale;
                stereoF[i * 2 + 1] = (float)R[i] * scale;
            }
        } else {
            const int16_t *in = (const int16_t *)abl->mBuffers[0].mData;
            if (!in) { free(stereoF); return; }
            for (UInt32 i = 0; i < srcFrames; i++) {
                float l = (float)in[i * ch] * scale;
                float r = ch >= 2 ? (float)in[i * ch + 1] * scale : l;
                stereoF[i * 2] = l;
                stereoF[i * 2 + 1] = r;
            }
        }
    }

    double sr = sess.sampleRate > 0 ? sess.sampleRate : 48000.0;
    UInt32 dstFrames = srcFrames;
    BOOL needResample = fabs(sr - 48000.0) > 1.0;
    if (needResample) {
        dstFrames = (UInt32)llround((double)srcFrames * 48000.0 / sr);
        if (dstFrames == 0) {
            free(stereoF);
            return;
        }
    }

    size_t pcmBytes = (size_t)dstFrames * 2 * sizeof(int16_t);
    int16_t *pcm = (int16_t *)malloc(pcmBytes);
    if (!pcm) {
        free(stereoF);
        return;
    }

    for (UInt32 i = 0; i < dstFrames; i++) {
        float fl, fr;
        if (!needResample) {
            fl = stereoF[i * 2];
            fr = stereoF[i * 2 + 1];
        } else {
            double pos = (double)i * sr / 48000.0;
            UInt32 idx0 = (UInt32)pos;
            UInt32 idx1 = idx0 + 1 < srcFrames ? idx0 + 1 : srcFrames - 1;
            float frac = (float)(pos - (double)idx0);
            fl = stereoF[idx0 * 2] * (1.0f - frac) + stereoF[idx1 * 2] * frac;
            fr = stereoF[idx0 * 2 + 1] * (1.0f - frac) + stereoF[idx1 * 2 + 1] * frac;
        }
        if (fl > 1.0f) fl = 1.0f; else if (fl < -1.0f) fl = -1.0f;
        if (fr > 1.0f) fr = 1.0f; else if (fr < -1.0f) fr = -1.0f;
        pcm[i * 2] = (int16_t)(fl * 32767.0f);
        pcm[i * 2 + 1] = (int16_t)(fr * 32767.0f);
    }
    free(stereoF);

    if (!sess.loggedFirst) {
        sess.loggedFirst = YES;
        NSLog(@"[xdesk-mac] Core Audio Process Tap active: %.0f Hz -> 48000 Hz, ch=%u, float=%d, nonInterleaved=%d, frames=%u",
              sr, (unsigned)ch, sess.isFloat, sess.isNonInterleaved, (unsigned)dstFrames);
    }
    xdeskOnTapAudioPCM(sess.handle, pcm, (int)pcmBytes);
    free(pcm);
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
        if (fmtSt != noErr || asbd.mSampleRate <= 0) {
            asbd.mSampleRate = 48000.0;
            asbd.mChannelsPerFrame = 2;
            asbd.mFormatFlags = kAudioFormatFlagIsFloat;
        }

        XDeskCoreAudioTapSession *sess = [XDeskCoreAudioTapSession new];
        sess.handle = handle;
        sess.tapID = tapID;
        sess.aggID = aggID;
        sess.sampleRate = asbd.mSampleRate;
        sess.channels = asbd.mChannelsPerFrame > 0 ? asbd.mChannelsPerFrame : 2;
        sess.isFloat = (asbd.mFormatFlags & kAudioFormatFlagIsFloat) != 0;
        sess.isNonInterleaved = (asbd.mFormatFlags & kAudioFormatFlagIsNonInterleaved) != 0;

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
            convertAndDispatchTapAudio(sess, inInputData);
        });
        if (st != noErr || ioProcID == NULL) {
            NSLog(@"[xdesk-mac] AudioDeviceCreateIOProcIDWithBlock failed: %d", (int)st);
            AudioHardwareDestroyAggregateDevice(aggID);
            destroyTap(tapID);
            return (int)st != 0 ? (int)st : -4;
        }
        sess.ioProcID = ioProcID;

        st = AudioDeviceStart(aggID, ioProcID);
        if (st != noErr) {
            NSLog(@"[xdesk-mac] AudioDeviceStart failed: %d", (int)st);
            AudioDeviceDestroyIOProcID(aggID, ioProcID);
            AudioHardwareDestroyAggregateDevice(aggID);
            destroyTap(tapID);
            return (int)st != 0 ? (int)st : -5;
        }

        dispatch_sync(gTapLockQueue, ^{
            gTapSessions[@(handle)] = sess;
        });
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
    if (!sess) return;
    if (sess.aggID != kAudioObjectUnknown && sess.ioProcID != NULL) {
        AudioDeviceStop(sess.aggID, sess.ioProcID);
        AudioDeviceDestroyIOProcID(sess.aggID, sess.ioProcID);
    }
    if (sess.aggID != kAudioObjectUnknown) {
        AudioHardwareDestroyAggregateDevice(sess.aggID);
    }
    if (sess.tapID != kAudioObjectUnknown) {
        XDeskDestroyProcessTapFn destroyTap = resolveDestroyProcessTap();
        if (destroyTap) {
            destroyTap(sess.tapID);
        }
    }
}

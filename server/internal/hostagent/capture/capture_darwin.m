#if defined(__APPLE__)

#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#import <Metal/Metal.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <VideoToolbox/VideoToolbox.h>
#import <CoreGraphics/CoreGraphics.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import "../audio_resample_darwin.h"
#import <IOKit/pwr_mgt/IOPMLib.h>
#include <limits.h>
#include <time.h>
#include <unistd.h>
#include "capture_darwin.h"
#if defined(__ARM_NEON)
#include <arm_neon.h>
#endif

@interface XDeskMacCapturer : NSObject <SCStreamOutput, SCStreamDelegate>
@property (nonatomic, assign) uint64_t handle;
@property (nonatomic, assign) VTCompressionSessionRef vtSession;
@property (atomic, strong) SCStream *stream;
@property (nonatomic, strong) SCStreamConfiguration *configuration;
@property (atomic, assign) BOOL audioEnabled;
@property (atomic, assign) BOOL captureReady;
@property (nonatomic, strong) dispatch_queue_t sampleQueue;
@property (nonatomic, strong) dispatch_source_t idleTimer;
@property (nonatomic, assign) BOOL needsSettleRefresh;
@property (nonatomic, strong) id lastImage;
@property (nonatomic, assign) CMTime lastPTS;
@property (nonatomic, strong) dispatch_queue_t audioQueue;
@property (nonatomic, assign) volatile int forceKeyframe;
@property (nonatomic, assign) BOOL isHEVC;
@property (nonatomic, assign) uint64_t encodedFrames;
@property (nonatomic, assign) uint64_t encodeErrCount;
@property (nonatomic, assign) uint64_t audioBuffersSeen;
@property (nonatomic, assign) uint64_t audioErrCount;
@end

static inline int16_t xdeskFloatToPCM16(float v) {
    if (v > 1.0f) v = 1.0f;
    else if (v < -1.0f) v = -1.0f;
    return (int16_t)(v * 32767.0f);
}

static void xdeskStereoFloatToPCM16(const float *src, int16_t *dst, UInt32 samples) {
    UInt32 i = 0;
#if defined(__ARM_NEON)
    // Preserve the scalar path's symmetric clipping and truncation toward zero.
    const float32x4_t low = vdupq_n_f32(-1.0f), high = vdupq_n_f32(1.0f);
    for (; samples - i >= 8; i += 8) {
        float32x4_t a = vminq_f32(high, vmaxq_f32(low, vld1q_f32(src + i)));
        float32x4_t b = vminq_f32(high, vmaxq_f32(low, vld1q_f32(src + i + 4)));
        int16x4_t first = vmovn_s32(vcvtq_s32_f32(vmulq_n_f32(a, 32767.0f)));
        int16x4_t second = vmovn_s32(vcvtq_s32_f32(vmulq_n_f32(b, 32767.0f)));
        vst1q_s16(dst + i, vcombine_s16(first, second));
    }
#endif
    for (; i < samples; i++) dst[i] = xdeskFloatToPCM16(src[i]);
}

static NSMutableDictionary<NSNumber *, XDeskMacCapturer *> *gCapturers = nil;
static NSLock *gCapturersLock = nil;
static void initCapturerRegistry(void) {
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        gCapturers = [NSMutableDictionary new];
        gCapturersLock = [NSLock new];
    });
}

static void appendAnnexBStartCode(NSMutableData *dst) {
    static const uint8_t sc[4] = {0x00, 0x00, 0x00, 0x01};
    [dst appendBytes:sc length:4];
}

static void vtOutputCallback(
    void *outputCallbackRefCon,
    void *sourceFrameRefCon,
    OSStatus status,
    VTEncodeInfoFlags infoFlags,
    CMSampleBufferRef sampleBuffer
) {
    @autoreleasepool {
    (void)infoFlags;
    XDeskMacCapturer *capturer = (__bridge XDeskMacCapturer *)outputCallbackRefCon;
    if (!capturer) {
        return;
    }
    if (sourceFrameRefCon != NULL) {
        uint64_t nowNs = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
        uint64_t submitNs = (uint64_t)(uintptr_t)sourceFrameRefCon;
        if (nowNs >= submitNs) {
            xdeskRecordEncodeLatency(capturer.handle, (int64_t)((nowNs - submitNs) / 1000));
        }
    }
    if (status != noErr || sampleBuffer == NULL || !CMSampleBufferDataIsReady(sampleBuffer)) {
        if (status != noErr && capturer.encodeErrCount++ < 5) {
            NSLog(@"[xdesk-mac] vtOutputCallback failed: status=%d", (int)status);
        }
        return;
    }

    BOOL isKeyframe = NO;
    CFArrayRef attachments = CMSampleBufferGetSampleAttachmentsArray(sampleBuffer, false);
    if (attachments != NULL && CFArrayGetCount(attachments) > 0) {
        CFDictionaryRef dict = (CFDictionaryRef)CFArrayGetValueAtIndex(attachments, 0);
        if (dict != NULL) {
            // VideoToolbox may set kCMSampleAttachmentKey_NotSync to kCFBooleanFalse on IDR frames.
            CFBooleanRef notSync = (CFBooleanRef)CFDictionaryGetValue(dict, kCMSampleAttachmentKey_NotSync);
            if (notSync == NULL || !CFBooleanGetValue(notSync)) {
                isKeyframe = YES;
            }
        }
    } else {
        isKeyframe = YES;
    }

    CMBlockBufferRef blockBuf = CMSampleBufferGetDataBuffer(sampleBuffer);
    if (blockBuf == NULL) {
        return;
    }
    size_t totalLen = 0;
    char *dataPtr = NULL;
    if (CMBlockBufferGetDataPointer(blockBuf, 0, NULL, &totalLen, &dataPtr) != kCMBlockBufferNoErr || dataPtr == NULL) {
        return;
    }

    NSMutableData *slices = [NSMutableData dataWithCapacity:totalLen + 64];
    BOOL isHEVC = capturer.isHEVC;
    BOOL hasVPS = !isHEVC;
    BOOL hasSPS = NO;
    BOOL hasPPS = NO;
    BOOL hasIDR = NO;
    size_t offset = 0;
    while (offset + 4 <= totalLen) {
        uint32_t naluLen = 0;
        memcpy(&naluLen, dataPtr + offset, 4);
        naluLen = CFSwapInt32BigToHost(naluLen);
        offset += 4;
        if (naluLen == 0 || offset + naluLen > totalLen) {
            break;
        }
        uint8_t b0 = ((const uint8_t *)dataPtr)[offset];
        if (isHEVC) {
            uint8_t nt = (b0 >> 1) & 0x3F;
            if (nt >= 16 && nt <= 21) hasIDR = YES;
            else if (nt == 32) hasVPS = YES;
            else if (nt == 33) hasSPS = YES;
            else if (nt == 34) hasPPS = YES;
        } else {
            uint8_t naluType = b0 & 0x1F;
            if (naluType == 5) hasIDR = YES;
            else if (naluType == 7) hasSPS = YES;
            else if (naluType == 8) hasPPS = YES;
        }
        appendAnnexBStartCode(slices);
        [slices appendBytes:(dataPtr + offset) length:naluLen];
        offset += naluLen;
    }
    if (slices.length == 0) {
        return;
    }
    if (hasIDR) {
        isKeyframe = YES;
    }

    NSMutableData *annexB = nil;
    if (isKeyframe && (!hasVPS || !hasSPS || !hasPPS)) {
        CMFormatDescriptionRef fmt = CMSampleBufferGetFormatDescription(sampleBuffer);
        if (fmt != NULL) {
            annexB = [NSMutableData dataWithCapacity:slices.length + 128];
            size_t paramCount = 0;
            if (isHEVC) {
                if (@available(macOS 10.13, *)) {
                    CMVideoFormatDescriptionGetHEVCParameterSetAtIndex(fmt, 0, NULL, NULL, &paramCount, NULL);
                    for (size_t i = 0; i < paramCount; i++) {
                        const uint8_t *ps = NULL;
                        size_t psLen = 0;
                        if (CMVideoFormatDescriptionGetHEVCParameterSetAtIndex(fmt, i, &ps, &psLen, NULL, NULL) == noErr && ps != NULL && psLen > 0) {
                            appendAnnexBStartCode(annexB);
                            [annexB appendBytes:ps length:psLen];
                        }
                    }
                }
            } else {
                CMVideoFormatDescriptionGetH264ParameterSetAtIndex(fmt, 0, NULL, NULL, &paramCount, NULL);
                for (size_t i = 0; i < paramCount; i++) {
                    const uint8_t *ps = NULL;
                    size_t psLen = 0;
                    if (CMVideoFormatDescriptionGetH264ParameterSetAtIndex(fmt, i, &ps, &psLen, NULL, NULL) == noErr && ps != NULL && psLen > 0) {
                        appendAnnexBStartCode(annexB);
                        [annexB appendBytes:ps length:psLen];
                    }
                }
            }
            [annexB appendData:slices];
        }
    }
    if (annexB == nil) {
        annexB = slices;
    }

    uint64_t frameNum = ++capturer.encodedFrames;
    if (frameNum == 1) {
        NSLog(@"[xdesk-mac] first %s frame encoded (%lu bytes, key=%d, idr=%d, sps=%d, pps=%d)",
              isHEVC ? "HEVC" : "H.264",
              (unsigned long)annexB.length, isKeyframe ? 1 : 0, hasIDR ? 1 : 0, hasSPS ? 1 : 0, hasPPS ? 1 : 0);
    }
    xdeskOnEncodedH264(capturer.handle, (void *)annexB.bytes, (int)annexB.length, isKeyframe ? 1 : 0, isHEVC ? 1 : 0);
    }
}

// Startup can be waiting on ReplayKit when a switch or shutdown cancels
// this capture. Keep the five-second deadline interruptible.
static BOOL waitForCapture(uint64_t handle, dispatch_semaphore_t sem) {
    for (int i = 0; i < 50; ++i) {
        if (xdeskCaptureCancelled(handle)) return NO;
        if (dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 100 * NSEC_PER_MSEC)) == 0) return YES;
    }
    return NO;
}

static void xdeskWakeDisplay(void) {
    IOPMAssertionID aid = kIOPMNullAssertionID;
    if (IOPMAssertionDeclareUserActivity(CFSTR("XDesk remote session"), kIOPMUserActiveLocal, &aid) == kIOReturnSuccess &&
        aid != kIOPMNullAssertionID) {
        IOPMAssertionRelease(aid);
    }
}

// AverageBitRate is the encoder setting reported to the viewer. Peak limits
// are a separate, optional property and must follow the accepted average.
static OSStatus applyEncoderBitrate(VTCompressionSessionRef session, int kbps) {
    if (kbps <= 0 || kbps > INT_MAX / 1000) return kVTParameterErr;
    int bps = kbps * 1000;
    OSStatus status = VTSessionSetProperty(session, kVTCompressionPropertyKey_AverageBitRate,
                                            (__bridge CFNumberRef)@(bps));
    if (status != noErr) return status;
    NSArray *limits = @[@((bps / 8) * 3 / 2), @1.0];
    OSStatus peak = VTSessionSetProperty(session, kVTCompressionPropertyKey_DataRateLimits,
                                         (__bridge CFArrayRef)limits);
    if (peak != noErr) {
        NSLog(@"[xdesk-mac] VideoToolbox rejected peak limit for %d kbps (status=%d)", kbps, (int)peak);
    }
    return noErr;
}

@implementation XDeskMacCapturer {
    StereoResampler _resampler;
}

- (void)dealloc {
    resetResampler(&_resampler);
}

- (int)startWithDisplayID:(uint32_t)displayID fps:(int)fps bitrateKbps:(int)bitrateKbps chroma444:(BOOL)chroma444 useHEVC:(BOOL)useHEVC maxLong:(int)maxLong gopSeconds:(int)gopSeconds sourceLong:(int *)sourceLong {
    if (@available(macOS 12.3, *)) {
        __block SCShareableContent *content = nil;
        __block NSError *contentErr = nil;
        dispatch_semaphore_t sem = dispatch_semaphore_create(0);

        [SCShareableContent getShareableContentExcludingDesktopWindows:NO
                                                  onScreenWindowsOnly:YES
                                                    completionHandler:^(SCShareableContent * _Nullable shareableContent, NSError * _Nullable error) {
            content = shareableContent;
            contentErr = error;
            dispatch_semaphore_signal(sem);
        }];

        if (!waitForCapture(self.handle, sem)) { return -7; }
        if (contentErr == nil && (content == nil || content.displays.count == 0)) {
            xdeskWakeDisplay();
            for (int i = 0; i < 7; i++) {
                if (xdeskCaptureCancelled(self.handle)) return -7;
                usleep(50 * 1000);
            }
            content = nil;
            contentErr = nil;
            dispatch_semaphore_t retrySem = dispatch_semaphore_create(0);
            [SCShareableContent getShareableContentExcludingDesktopWindows:NO
                                                      onScreenWindowsOnly:YES
                                                        completionHandler:^(SCShareableContent * _Nullable shareableContent, NSError * _Nullable error) {
                content = shareableContent;
                contentErr = error;
                dispatch_semaphore_signal(retrySem);
            }];
            if (!waitForCapture(self.handle, retrySem)) { return -7; }
            if (contentErr == nil && (content == nil || content.displays.count == 0)) {
                NSLog(@"[xdesk-mac] no active displays after wake attempt (display may be asleep or locked)");
                return -10;
            }
        }
        if (contentErr != nil || content == nil || content.displays.count == 0) {
            NSLog(@"[xdesk-mac] getShareableContent failed: %@", contentErr);
            return -1;
        }

        CGDirectDisplayID wantedID = displayID != 0 ? (CGDirectDisplayID)displayID : CGMainDisplayID();
        SCDisplay *targetDisplay = nil;
        for (SCDisplay *d in content.displays) {
            if (d.displayID == wantedID) {
                targetDisplay = d;
                break;
            }
        }
        if (targetDisplay == nil) {
            if (displayID != 0) return -1;
            CGDirectDisplayID mainID = CGMainDisplayID();
            targetDisplay = content.displays.firstObject;
            for (SCDisplay *d in content.displays) {
                if (d.displayID == mainID) {
                    targetDisplay = d;
                    break;
                }
            }
        }

        int width = (int)targetDisplay.width;
        int height = (int)targetDisplay.height;
        CGDisplayModeRef mode = CGDisplayCopyDisplayMode(targetDisplay.displayID);
        if (mode != NULL) {
            size_t pw = CGDisplayModeGetPixelWidth(mode);
            size_t ph = CGDisplayModeGetPixelHeight(mode);
            CGDisplayModeRelease(mode);
            if (pw > 0 && ph > 0) {
                width = (int)pw;
                height = (int)ph;
            }
        }
        if (width <= 0 || height <= 0) {
            width = 1920;
            height = 1080;
        }
        int longSide = width > height ? width : height;
        *sourceLong = longSide;
        if (longSide > maxLong) {
            double scale = (double)maxLong / (double)longSide;
            width = (int)llround((double)width * scale);
            height = (int)llround((double)height * scale);
        }
        // Ensure even dimensions for H.264 4:2:0
        width &= ~1;
        height &= ~1;

        VTCompressionSessionRef session = NULL;
        NSDictionary *encSpec = @{(__bridge NSString *)kVTVideoEncoderSpecification_RequireHardwareAcceleratedVideoEncoder: @YES};
        BOOL activeHEVC = NO;
        OSStatus vtStatus = -1;
        if (useHEVC && !chroma444) {
            vtStatus = VTCompressionSessionCreate(
                kCFAllocatorDefault,
                width,
                height,
                kCMVideoCodecType_HEVC,
                (__bridge CFDictionaryRef)encSpec,
                NULL,
                NULL,
                vtOutputCallback,
                (__bridge void *)self,
                &session
            );
            if (vtStatus == noErr && session != NULL) {
                activeHEVC = YES;
            } else {
                session = NULL;
            }
        }
        if (!activeHEVC) {
            vtStatus = VTCompressionSessionCreate(
                kCFAllocatorDefault,
                width,
                height,
                kCMVideoCodecType_H264,
                (__bridge CFDictionaryRef)encSpec,
                NULL,
                NULL,
                vtOutputCallback,
                (__bridge void *)self,
                &session
            );
        }
        if (vtStatus != noErr || session == NULL) {
            NSLog(@"[xdesk-mac] VTCompressionSessionCreate failed: %d", (int)vtStatus);
            return -2;
        }

        self.isHEVC = activeHEVC;
        self.vtSession = session;
        VTSessionSetProperty(session, kVTCompressionPropertyKey_RealTime, kCFBooleanTrue);
        VTSessionSetProperty(session, kVTCompressionPropertyKey_AllowFrameReordering, kCFBooleanFalse);
        if (@available(macOS 11.0, *)) {
            VTSessionSetProperty(session, kVTCompressionPropertyKey_PrioritizeEncodingSpeedOverQuality, kCFBooleanTrue);
        }
        int zeroDelay = 0;
        CFNumberRef zeroDelayNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberIntType, &zeroDelay);
        if (zeroDelayNum != NULL) {
            VTSessionSetProperty(session, kVTCompressionPropertyKey_MaxFrameDelayCount, zeroDelayNum);
            CFRelease(zeroDelayNum);
        }
        BOOL applied444 = NO;
        if (activeHEVC) {
            VTSessionSetProperty(session, kVTCompressionPropertyKey_ProfileLevel, kVTProfileLevel_HEVC_Main_AutoLevel);
        } else {
            if (chroma444) {
                if (VTSessionSetProperty(session, kVTCompressionPropertyKey_ProfileLevel, CFSTR("H264_High444Predictive_AutoLevel")) == noErr) {
                    applied444 = YES;
                }
            }
            if (!applied444) {
                VTSessionSetProperty(session, kVTCompressionPropertyKey_ProfileLevel, kVTProfileLevel_H264_High_AutoLevel);
            }
        }
        int clampedGopSec = gopSeconds < 1 ? 10 : gopSeconds;
        int maxKeyframeInterval = MAX(15, fps * clampedGopSec);
        CFNumberRef kfNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberIntType, &maxKeyframeInterval);
        VTSessionSetProperty(session, kVTCompressionPropertyKey_MaxKeyFrameInterval, kfNum);
        CFRelease(kfNum);
        double maxKfDur = (double)MAX(15, clampedGopSec + 5);
        CFNumberRef kfDurNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberDoubleType, &maxKfDur);
        VTSessionSetProperty(session, kVTCompressionPropertyKey_MaxKeyFrameIntervalDuration, kfDurNum);
        CFRelease(kfDurNum);
        CFNumberRef fpsNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberIntType, &fps);
        VTSessionSetProperty(session, kVTCompressionPropertyKey_ExpectedFrameRate, fpsNum);
        CFRelease(fpsNum);

        OSStatus rateStatus = applyEncoderBitrate(session, bitrateKbps);
        if (rateStatus != noErr) { [self stop]; return -6; }

        if (!applied444) {
            OSStatus primaries = VTSessionSetProperty(session, kVTCompressionPropertyKey_ColorPrimaries, kCVImageBufferColorPrimaries_ITU_R_709_2);
            OSStatus matrix = VTSessionSetProperty(session, kVTCompressionPropertyKey_YCbCrMatrix, kCVImageBufferYCbCrMatrix_ITU_R_709_2);
            OSStatus transfer = VTSessionSetProperty(session, kVTCompressionPropertyKey_TransferFunction, kCVImageBufferTransferFunction_sRGB);
            if (primaries || matrix || transfer) {
                NSLog(@"[xdesk-mac] SDR color properties rejected (primaries=%d matrix=%d transfer=%d)",
                      (int)primaries, (int)matrix, (int)transfer);
            }
        }
        VTCompressionSessionPrepareToEncodeFrames(session);

        SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:targetDisplay excludingWindows:@[]];
        SCStreamConfiguration *cfg = [SCStreamConfiguration new];
        cfg.width = (size_t)width;
        cfg.height = (size_t)height;
        cfg.pixelFormat = applied444 ? kCVPixelFormatType_444YpCbCr8BiPlanarFullRange : kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange;
        if (!applied444) {
            // Convert the display gamut at capture, before the 420v encoder sees the pixels.
            cfg.colorSpaceName = kCGColorSpaceSRGB;
            cfg.colorMatrix = kCGDisplayStreamYCbCrMatrix_ITU_R_709_2;
        }
        cfg.minimumFrameInterval = CMTimeMake(1, fps);
        cfg.showsCursor = NO;
        cfg.queueDepth = 6;
        if (@available(macOS 13.0, *)) {
            self.audioEnabled = xdeskAudioWanted(self.handle) != 0;
            // Keep the output for muted sessions, skip it for video-only sessions.
            cfg.capturesAudio = xdeskHasAudioTrack(self.handle) != 0;
            cfg.excludesCurrentProcessAudio = YES;
            cfg.sampleRate = 48000;
            cfg.channelCount = 2;
        }

        self.configuration = cfg;
        self.stream = [[SCStream alloc] initWithFilter:filter configuration:cfg delegate:self];

        NSError *addErr = nil;
        if (![self.stream addStreamOutput:self type:SCStreamOutputTypeScreen sampleHandlerQueue:self.sampleQueue error:&addErr]) {
            NSLog(@"[xdesk-mac] addStreamOutput failed: %@", addErr);
            [self stop];
            return -3;
        }

        if (@available(macOS 13.0, *)) {
            if (cfg.capturesAudio) {
                self.audioQueue = dispatch_queue_create("io.xdesk.audio.mac", DISPATCH_QUEUE_SERIAL);
                NSError *audioErr = nil;
                if (![self.stream addStreamOutput:self type:SCStreamOutputTypeAudio sampleHandlerQueue:self.audioQueue error:&audioErr]) {
                    xdeskAudioFailed(self.handle);
                    NSLog(@"[xdesk-mac] addStreamOutput audio skipped: %@", audioErr);
                }
            }
        } else { xdeskAudioFailed(self.handle); }

        // The timer and frame callbacks share a serial queue. Keep one image for
        // idle refreshes and keyframe requests even when ScreenCaptureKit goes quiet.
        self.idleTimer = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, 0, self.sampleQueue);
        __weak XDeskMacCapturer *weakSelf = self;
        dispatch_source_set_event_handler(self.idleTimer, ^{
            XDeskMacCapturer *capturer = weakSelf;
            if (capturer.lastImage && capturer.vtSession) {
                capturer.needsSettleRefresh = NO;
                [capturer encodeLatestImage];
            }
        });
        dispatch_source_set_timer(self.idleTimer, DISPATCH_TIME_FOREVER, DISPATCH_TIME_FOREVER, 0);
        dispatch_resume(self.idleTimer);

        __block NSError *startErr = nil;
        dispatch_semaphore_t startSem = dispatch_semaphore_create(0);
        [self.stream startCaptureWithCompletionHandler:^(NSError * _Nullable error) {
            startErr = error;
            dispatch_semaphore_signal(startSem);
        }];
        if (!waitForCapture(self.handle, startSem)) { [self stop]; return -8; }
        if (startErr != nil) {
            // If system audio capture caused startCapture to fail (e.g. SCStreamErrorDomain -3805),
            // fall back to video-only so screen streaming never breaks.
            if (@available(macOS 13.0, *)) {
                if (cfg.capturesAudio) {
                    NSLog(@"[xdesk-mac] startCapture with audio failed (%@); retrying video-only", startErr);
                    xdeskAudioFailed(self.handle);
                    self.audioEnabled = NO;
                    cfg.capturesAudio = NO;
                    self.stream = [[SCStream alloc] initWithFilter:filter configuration:cfg delegate:self];
                    NSError *reAddErr = nil;
                    if ([self.stream addStreamOutput:self type:SCStreamOutputTypeScreen sampleHandlerQueue:self.sampleQueue error:&reAddErr]) {
                        startErr = nil;
                        dispatch_semaphore_t retrySem = dispatch_semaphore_create(0);
                        [self.stream startCaptureWithCompletionHandler:^(NSError * _Nullable error) {
                            startErr = error;
                            dispatch_semaphore_signal(retrySem);
                        }];
                        if (!waitForCapture(self.handle, retrySem)) { [self stop]; return -9; }
                    }
                }
            }
        }
        if (startErr != nil) {
            NSLog(@"[xdesk-mac] startCapture failed: %@", startErr);
            [self stop];
            return -4;
        }
        self.captureReady = YES;
        return 0;
    }
    return -5;
}

- (void)handleAudioSampleBuffer:(CMSampleBufferRef)sampleBuffer {
    @autoreleasepool {
    if (!self.audioEnabled || !CMSampleBufferDataIsReady(sampleBuffer)) {
        return;
    }
    CMFormatDescriptionRef fmt = CMSampleBufferGetFormatDescription(sampleBuffer);
    const AudioStreamBasicDescription *asbd = fmt ? CMAudioFormatDescriptionGetStreamBasicDescription(fmt) : NULL;

    size_t ablSizeNeeded = 0;
    OSStatus sizeStatus = CMSampleBufferGetAudioBufferListWithRetainedBlockBuffer(
        sampleBuffer, &ablSizeNeeded, NULL, 0, NULL, NULL, 0, NULL
    );
    if (sizeStatus != noErr || ablSizeNeeded == 0) {
        if (self.audioErrCount++ < 5) {
            NSLog(@"[xdesk-mac] audio buffer size query failed: status=%d needed=%zu", (int)sizeStatus, ablSizeNeeded);
        }
        return;
    }
    NSMutableData *ablBuf = [NSMutableData dataWithLength:ablSizeNeeded];
    AudioBufferList *abl = (AudioBufferList *)ablBuf.mutableBytes;
    CMBlockBufferRef blockBuf = NULL;
    OSStatus ablStatus = CMSampleBufferGetAudioBufferListWithRetainedBlockBuffer(
        sampleBuffer,
        NULL,
        abl,
        ablSizeNeeded,
        kCFAllocatorDefault,
        kCFAllocatorDefault,
        kCMSampleBufferFlag_AudioBufferList_Assure16ByteAlignment,
        &blockBuf
    );
    if (ablStatus != noErr) {
        if (self.audioErrCount++ < 5) {
            NSLog(@"[xdesk-mac] audio buffer list extract failed: status=%d", (int)ablStatus);
        }
        if (blockBuf != NULL) CFRelease(blockBuf);
        return;
    }

    NSMutableData *pcm16 = nil;
    BOOL isInt16 = (asbd != NULL) && !(asbd->mFormatFlags & kAudioFormatFlagIsFloat) && (asbd->mBitsPerChannel == 16);
    if (isInt16 && abl->mNumberBuffers >= 2 && abl->mBuffers[0].mData != NULL && abl->mBuffers[1].mData != NULL) {
        const int16_t *left = (const int16_t *)abl->mBuffers[0].mData;
        const int16_t *right = (const int16_t *)abl->mBuffers[1].mData;
        UInt32 framesL = abl->mBuffers[0].mDataByteSize / sizeof(int16_t);
        UInt32 framesR = abl->mBuffers[1].mDataByteSize / sizeof(int16_t);
        UInt32 frames = framesL < framesR ? framesL : framesR;
        if (frames > 0) {
            pcm16 = [NSMutableData dataWithLength:frames * 2 * sizeof(int16_t)];
            int16_t *dst = (int16_t *)pcm16.mutableBytes;
            for (UInt32 i = 0; i < frames; i++) {
                dst[i * 2] = left[i];
                dst[i * 2 + 1] = right[i];
            }
        }
    } else if (isInt16 && abl->mNumberBuffers == 1 && abl->mBuffers[0].mData != NULL && abl->mBuffers[0].mDataByteSize > 0) {
        const AudioBuffer audio = abl->mBuffers[0];
        UInt32 channels = audio.mNumberChannels != 0 ? audio.mNumberChannels : asbd->mChannelsPerFrame;
        const int16_t *src = (const int16_t *)audio.mData;
        size_t frames = channels ? (audio.mDataByteSize / sizeof(int16_t)) / channels : 0;
        if (frames > 0 && channels == 2) {
            pcm16 = [NSMutableData dataWithBytes:src length:frames * 2 * sizeof(int16_t)];
        } else if (frames > 0) {
            pcm16 = [NSMutableData dataWithLength:frames * 2 * sizeof(int16_t)];
            int16_t *dst = (int16_t *)pcm16.mutableBytes;
            for (size_t i = 0; i < frames; i++) {
                dst[i * 2] = src[i * channels];
                dst[i * 2 + 1] = src[i * channels + (channels > 1 ? 1 : 0)];
            }
        }
    } else if (abl->mNumberBuffers >= 2 && abl->mBuffers[0].mData != NULL && abl->mBuffers[1].mData != NULL) {
        const float *left = (const float *)abl->mBuffers[0].mData;
        const float *right = (const float *)abl->mBuffers[1].mData;
        UInt32 framesL = abl->mBuffers[0].mDataByteSize / sizeof(float);
        UInt32 framesR = abl->mBuffers[1].mDataByteSize / sizeof(float);
        UInt32 frames = framesL < framesR ? framesL : framesR;
        if (frames > 0) {
            pcm16 = [NSMutableData dataWithLength:frames * 2 * sizeof(int16_t)];
            int16_t *dst = (int16_t *)pcm16.mutableBytes;
            for (UInt32 i = 0; i < frames; i++) {
                dst[i * 2] = xdeskFloatToPCM16(left[i]);
                dst[i * 2 + 1] = xdeskFloatToPCM16(right[i]);
            }
        }
    } else if (abl->mNumberBuffers == 1 && abl->mBuffers[0].mData != NULL && abl->mBuffers[0].mDataByteSize > 0) {
        const float *src = (const float *)abl->mBuffers[0].mData;
        UInt32 totalFloats = abl->mBuffers[0].mDataByteSize / sizeof(float);
        if (asbd && asbd->mChannelsPerFrame == 1) {
            pcm16 = [NSMutableData dataWithLength:totalFloats * 2 * sizeof(int16_t)];
            int16_t *dst = (int16_t *)pcm16.mutableBytes;
            for (UInt32 i = 0; i < totalFloats; i++) {
                int16_t s = xdeskFloatToPCM16(src[i]);
                dst[i * 2] = s;
                dst[i * 2 + 1] = s;
            }
        } else {
            UInt32 ch = (asbd && asbd->mChannelsPerFrame >= 2) ? asbd->mChannelsPerFrame : 2;
            UInt32 frames = totalFloats / ch;
            if (frames > 0) {
                pcm16 = [NSMutableData dataWithLength:frames * 2 * sizeof(int16_t)];
                int16_t *dst = (int16_t *)pcm16.mutableBytes;
                if (ch == 2) {
                    xdeskStereoFloatToPCM16(src, dst, frames * 2);
                } else {
                    for (UInt32 i = 0; i < frames; i++) {
                        dst[i * 2] = xdeskFloatToPCM16(src[i * ch]);
                        dst[i * 2 + 1] = xdeskFloatToPCM16(src[i * ch + 1]);
                    }
                }
            }
        }
    }

    if (blockBuf != NULL) {
        CFRelease(blockBuf);
    }

    if (pcm16.length && asbd && asbd->mSampleRate > 0) {
        pcm16 = stereo48k(&_resampler, pcm16, asbd->mSampleRate);
        if (!pcm16) {
            if (self.audioErrCount++ == 0) xdeskAudioFailed(self.handle);
            return;
        }
    }

    if (pcm16.length > 0) {
        if (++self.audioBuffersSeen == 1) {
            NSLog(@"[xdesk-mac] first audio buffer captured (rate=%.0f ch=%u bits=%u flags=0x%x bufs=%u pcmBytes=%lu)",
                  asbd ? asbd->mSampleRate : 0.0,
                  asbd ? (unsigned)asbd->mChannelsPerFrame : 0,
                  asbd ? (unsigned)asbd->mBitsPerChannel : 0,
                  asbd ? (unsigned)asbd->mFormatFlags : 0,
                  (unsigned)abl->mNumberBuffers,
                  (unsigned long)pcm16.length);
        }
        xdeskOnAudioPCM(self.handle, (void *)pcm16.bytes, (int)pcm16.length);
    }
    }
}

- (void)stream:(SCStream *)stream didOutputSampleBuffer:(CMSampleBufferRef)sampleBuffer ofType:(SCStreamOutputType)type {
    @autoreleasepool {
    if (stream != self.stream) return;
    if (@available(macOS 13.0, *)) {
        if (type == SCStreamOutputTypeAudio) {
            [self handleAudioSampleBuffer:sampleBuffer];
            return;
        }
    }
    if (type != SCStreamOutputTypeScreen || self.vtSession == NULL) {
        return;
    }
    CVImageBufferRef pixelBuffer = CMSampleBufferGetImageBuffer(sampleBuffer);
    if (pixelBuffer == NULL) {
        return;
    }
    NSArray *attachments = (__bridge NSArray *)CMSampleBufferGetSampleAttachmentsArray(sampleBuffer, false);
    NSDictionary *info = attachments.firstObject;
    NSNumber *status = info[SCStreamFrameInfoStatus];
    if (status && status.integerValue != SCFrameStatusComplete) return;
    NSArray *dirty = info[SCStreamFrameInfoDirtyRects];
    if (self.lastImage && dirty && dirty.count == 0 && !self.forceKeyframe) return;
    if (!self.lastImage || !dirty || dirty.count > 0) {
        self.needsSettleRefresh = YES;
    }
    xdeskFreshFrame(self.handle);
    // ScreenCaptureKit can label sRGB 420v samples with the matrix's
    // transfer function. Match the buffer to the requested capture space
    // so VideoToolbox does not convert the luma a second time.
    if (CVPixelBufferGetPixelFormatType(pixelBuffer) == kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange) {
        CVBufferSetAttachment(pixelBuffer, kCVImageBufferTransferFunctionKey,
                              kCVImageBufferTransferFunction_sRGB, kCVAttachmentMode_ShouldPropagate);
    }
    self.lastImage = (__bridge id)pixelBuffer;
    [self encodeLatestImage];
    }
}

- (void)scheduleIdleRefresh {
    int64_t delay = self.needsSettleRefresh ? (int64_t)(350 * NSEC_PER_MSEC) : (int64_t)NSEC_PER_SEC;
    dispatch_source_set_timer(self.idleTimer, dispatch_time(DISPATCH_TIME_NOW, delay),
                              DISPATCH_TIME_FOREVER, 5 * NSEC_PER_MSEC);
}

- (void)encodeLatestImage {
    CVImageBufferRef pixelBuffer = (__bridge CVImageBufferRef)self.lastImage;
    CMTime pts = CMClockGetTime(CMClockGetHostTimeClock());
    if (CMTIME_IS_VALID(self.lastPTS) && CMTimeCompare(pts, self.lastPTS) <= 0) return;
    self.lastPTS = pts;
    if (self.idleTimer) [self scheduleIdleRefresh];
    CFDictionaryRef frameProps = NULL;
    if (self.forceKeyframe != 0) {
        self.forceKeyframe = 0;
        frameProps = (__bridge CFDictionaryRef)@{
            (__bridge NSString *)kVTEncodeFrameOptionKey_ForceKeyFrame: @YES
        };
    }
    uint64_t submitNs = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
    OSStatus encSt = VTCompressionSessionEncodeFrame(self.vtSession, pixelBuffer, pts, kCMTimeInvalid, frameProps, (void *)(uintptr_t)submitNs, NULL);
    if (encSt != noErr && self.encodeErrCount++ < 5) {
        NSLog(@"[xdesk-mac] VTCompressionSessionEncodeFrame failed: %d", (int)encSt);
    }
}

- (void)stream:(SCStream *)stream didStopWithError:(NSError *)error {
    if (stream != self.stream) return;
    xdeskCaptureStopped(self.handle);
    if (error != nil) {
        NSLog(@"[xdesk-mac] SCStream stopped with error: %@", error);
    }
}

- (void)stop {
    self.captureReady = NO;
    SCStream *stream = self.stream;
    self.stream = nil;
    if (stream != nil) {
        dispatch_semaphore_t sem = dispatch_semaphore_create(0);
        [stream stopCaptureWithCompletionHandler:^(NSError * _Nullable error) {
            (void)error;
            dispatch_semaphore_signal(sem);
        }];
        dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC));
    }
    if (self.sampleQueue) {
        dispatch_sync(self.sampleQueue, ^{
            if (self.idleTimer) dispatch_source_cancel(self.idleTimer);
            self.idleTimer = nil;
            self.lastImage = nil;
        });
    }
    if (self.vtSession != NULL) {
        VTCompressionSessionCompleteFrames(self.vtSession, kCMTimeInvalid);
        VTCompressionSessionInvalidate(self.vtSession);
        CFRelease(self.vtSession);
        self.vtSession = NULL;
    }
    self.audioEnabled = NO;
    if (self.audioQueue) {
        dispatch_sync(self.audioQueue, ^{});
    }
}

@end

const char *xdesk_mac_cursor_shape(void) {
    @autoreleasepool {
        @try {
            NSCursor *cur = [NSCursor currentSystemCursor];
            if (!cur) cur = [NSCursor currentCursor];
            if (!cur) return "default";
            if ([cur isEqual:[NSCursor IBeamCursor]]) return "text";
            if ([cur isEqual:[NSCursor pointingHandCursor]]) return "pointer";
            if ([cur isEqual:[NSCursor crosshairCursor]]) return "crosshair";
            if ([cur isEqual:[NSCursor resizeLeftRightCursor]]) return "ew-resize";
            if ([cur isEqual:[NSCursor resizeUpDownCursor]]) return "ns-resize";
            if ([cur isEqual:[NSCursor openHandCursor]]) return "grab";
            if ([cur isEqual:[NSCursor closedHandCursor]]) return "grabbing";
        } @catch (NSException *ex) {
            (void)ex;
        }
        return "default";
    }
}

int xdesk_mac_capture_start(uint64_t handle, uint32_t display_id, int fps, int bitrate_kbps, int chroma_444, int use_hevc, int max_long, int gop_seconds, int *source_long) {
    @autoreleasepool {
    initCapturerRegistry();
    XDeskMacCapturer *capturer = [XDeskMacCapturer new];
    capturer.handle = handle;
    capturer.sampleQueue = dispatch_queue_create("io.xdesk.capture.mac", DISPATCH_QUEUE_SERIAL);

    [gCapturersLock lock];
    gCapturers[@(handle)] = capturer;
    [gCapturersLock unlock];

    int rc = [capturer startWithDisplayID:display_id fps:fps bitrateKbps:bitrate_kbps chroma444:(chroma_444 != 0) useHEVC:(use_hevc != 0) maxLong:max_long gopSeconds:gop_seconds sourceLong:source_long];
    if (rc != 0) {
        [gCapturersLock lock];
        [gCapturers removeObjectForKey:@(handle)];
        [gCapturersLock unlock];
    }
    return rc;
    }
}

void xdesk_mac_capture_request_keyframe(uint64_t handle) {
    initCapturerRegistry();
    [gCapturersLock lock];
    XDeskMacCapturer *capturer = gCapturers[@(handle)];
    [gCapturersLock unlock];
    if (capturer.sampleQueue) {
        dispatch_async(capturer.sampleQueue, ^{
            capturer.forceKeyframe = 1;
            if (capturer.lastImage && capturer.vtSession) [capturer encodeLatestImage];
        });
    }
}

void xdesk_mac_capture_stop(uint64_t handle) {
    @autoreleasepool {
    initCapturerRegistry();
    [gCapturersLock lock];
    XDeskMacCapturer *capturer = gCapturers[@(handle)];
    [gCapturers removeObjectForKey:@(handle)];
    [gCapturersLock unlock];

    if (capturer != nil) {
        [capturer stop];
    }
    }
}

#endif

int xdesk_mac_capture_set_bitrate(uint64_t handle, int bitrate_kbps) {
    @autoreleasepool {
        initCapturerRegistry();
        [gCapturersLock lock];
        XDeskMacCapturer *capturer = gCapturers[@(handle)];
        [gCapturersLock unlock];
        if (!capturer.sampleQueue) return 0;

        // Only called from the Go capture control loop, never a sample callback.
        // Hold no registry or peer lock while waiting. Go notifies after return.
        __block int accepted = 0;
        dispatch_sync(capturer.sampleQueue, ^{
            VTCompressionSessionRef session = capturer.vtSession;
            if (!session) return;
            OSStatus status = applyEncoderBitrate(session, bitrate_kbps);
            if (status == noErr) {
                accepted = bitrate_kbps;
                return;
            }
            // A rejected change may leave the previous value in effect. Only
            // report it when the encoder still exposes a valid setting.
            CFTypeRef value = NULL;
            OSStatus read = VTSessionCopyProperty(session, kVTCompressionPropertyKey_AverageBitRate,
                                                  kCFAllocatorDefault, &value);
            int bps = 0;
            if (read == noErr && value && CFGetTypeID(value) == CFNumberGetTypeID() &&
                CFNumberGetValue((CFNumberRef)value, kCFNumberIntType, &bps) && bps > 0) {
                accepted = bps / 1000;
            }
            if (value) CFRelease(value);
            NSLog(@"[xdesk-mac] VideoToolbox rejected %d kbps (status=%d, encoder_kbps=%d)",
                  bitrate_kbps, (int)status, accepted);
        });
        return accepted;
    }
}

void xdesk_mac_cursor_toggle(uint64_t handle, int show) {
    if (@available(macOS 12.3, *)) {
        initCapturerRegistry();
        [gCapturersLock lock];
        XDeskMacCapturer *c = gCapturers[@(handle)];
        [gCapturersLock unlock];
        if (!c) return;
        dispatch_async(c.sampleQueue, ^{
            SCStream *stream = c.stream;
            if (!c.captureReady || !stream || !c.configuration) return;
            c.configuration.showsCursor = (show != 0);
            [stream updateConfiguration:c.configuration completionHandler:^(NSError *error) {
                if (error) {
                    NSLog(@"[xdesk-mac] cursor toggle configuration failed: %@", error);
                }
            }];
        });
    }
}

void xdesk_mac_audio_toggle(uint64_t handle, int enabled) {
    if (@available(macOS 13.0, *)) {
        initCapturerRegistry();
        [gCapturersLock lock];
        XDeskMacCapturer *c = gCapturers[@(handle)];
        [gCapturersLock unlock];
        if (!c) return;
        c.audioEnabled = (enabled != 0);
    }
}

#if defined(__APPLE__)

#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#import <Metal/Metal.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <VideoToolbox/VideoToolbox.h>
#import <CoreGraphics/CoreGraphics.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <AudioToolbox/AudioToolbox.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#include <limits.h>
#include <unistd.h>
#include "capture_darwin.h"

@interface XDeskMacCapturer : NSObject <SCStreamOutput, SCStreamDelegate>
@property (nonatomic, assign) uint64_t handle;
@property (nonatomic, assign) VTCompressionSessionRef vtSession;
@property (atomic, strong) SCStream *stream;
@property (nonatomic, strong) SCStreamConfiguration *configuration;
@property (atomic, assign) BOOL audioEnabled;
@property (nonatomic, strong) dispatch_queue_t sampleQueue;
@property (nonatomic, strong) dispatch_source_t idleTimer;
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

@protocol XDeskVirtualDisplayDesc
- (void)setName:(NSString *)name;
- (void)setMaxPixelsWide:(unsigned int)w;
- (void)setMaxPixelsHigh:(unsigned int)h;
- (void)setSizeInMillimeters:(CGSize)size;
- (void)setProductID:(unsigned int)pid;
- (void)setVendorID:(unsigned int)vid;
- (void)setSerialNum:(unsigned int)sn;
- (void)setQueue:(dispatch_queue_t)queue;
- (void)setRedPrimary:(CGPoint)pt;
- (void)setGreenPrimary:(CGPoint)pt;
- (void)setBluePrimary:(CGPoint)pt;
- (void)setWhitePoint:(CGPoint)pt;
@end

@protocol XDeskVirtualDisplayMode
- (instancetype)initWithWidth:(unsigned int)w height:(unsigned int)h refreshRate:(double)r;
@end

@protocol XDeskVirtualDisplaySettings
- (void)setHiDPI:(unsigned int)hiDPI;
- (void)setModes:(NSArray *)modes;
@end

@protocol XDeskVirtualDisplay
- (instancetype)initWithDescriptor:(id)descriptor;
- (BOOL)applySettings:(id)settings;
- (unsigned int)displayID;
@end

static NSMutableDictionary<NSNumber *, XDeskMacCapturer *> *gCapturers = nil;
static NSLock *gCapturersLock = nil;
static NSLock *gDisplayLock = nil;
static id gVirtualDisplay = nil;
static uint32_t gVirtualDisplayID = 0;

static void initCapturerRegistry(void) {
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        gCapturers = [NSMutableDictionary new];
        gCapturersLock = [NSLock new];
        gDisplayLock = [NSLock new];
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
    (void)sourceFrameRefCon;
    (void)infoFlags;
    XDeskMacCapturer *capturer = (__bridge XDeskMacCapturer *)outputCallbackRefCon;
    if (!capturer) {
        return;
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

@implementation XDeskMacCapturer

- (int)startWithDisplayID:(uint32_t)displayID fps:(int)fps bitrateKbps:(int)bitrateKbps chroma444:(BOOL)chroma444 useHEVC:(BOOL)useHEVC {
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
        int maxLong = 2880;
        if (bitrateKbps > 0 && bitrateKbps <= 3500) {
            maxLong = 1280;
        } else if (bitrateKbps > 0 && bitrateKbps <= 6000) {
            maxLong = 1920;
        } else if (bitrateKbps > 0 && bitrateKbps <= 16000) {
            // Cap Retina 2x capture to 2048px on Balanced for crisp text and smooth decoding.
            maxLong = 2048;
        }
        int longSide = width > height ? width : height;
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
        int maxKeyframeInterval = MAX(15, fps * 2);
        CFNumberRef kfNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberIntType, &maxKeyframeInterval);
        VTSessionSetProperty(session, kVTCompressionPropertyKey_MaxKeyFrameInterval, kfNum);
        CFRelease(kfNum);
        double maxKfDur = 15.0; // Frame count still limits motion to two seconds.
        CFNumberRef kfDurNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberDoubleType, &maxKfDur);
        VTSessionSetProperty(session, kVTCompressionPropertyKey_MaxKeyFrameIntervalDuration, kfDurNum);
        CFRelease(kfDurNum);
        CFNumberRef fpsNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberIntType, &fps);
        VTSessionSetProperty(session, kVTCompressionPropertyKey_ExpectedFrameRate, fpsNum);
        CFRelease(fpsNum);

        OSStatus rateStatus = applyEncoderBitrate(session, bitrateKbps);
        if (rateStatus != noErr) { [self stop]; return -6; }

        VTCompressionSessionPrepareToEncodeFrames(session);

        SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:targetDisplay excludingWindows:@[]];
        SCStreamConfiguration *cfg = [SCStreamConfiguration new];
        cfg.width = (size_t)width;
        cfg.height = (size_t)height;
        cfg.pixelFormat = applied444 ? kCVPixelFormatType_444YpCbCr8BiPlanarFullRange : kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange;
        cfg.minimumFrameInterval = CMTimeMake(1, fps);
        cfg.showsCursor = NO;
        cfg.queueDepth = 6;
        if (@available(macOS 13.0, *)) {
            self.audioEnabled = xdeskAudioWanted(self.handle) != 0;
            // Keep the output for muted sessions, skip it for video-only sessions.
            cfg.capturesAudio = xdeskHasAudioTrack(self.handle) != 0;
            self.configuration = cfg;
            cfg.excludesCurrentProcessAudio = YES;
            cfg.sampleRate = 48000;
            cfg.channelCount = 2;
        }

        self.sampleQueue = dispatch_queue_create("io.xdesk.capture.mac", DISPATCH_QUEUE_SERIAL);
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
            if (capturer.lastImage && capturer.vtSession) [capturer encodeLatestImage];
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
        if (asbd && asbd->mChannelsPerFrame == 1) {
            const int16_t *src = (const int16_t *)abl->mBuffers[0].mData;
            UInt32 frames = abl->mBuffers[0].mDataByteSize / sizeof(int16_t);
            if (frames > 0) {
                pcm16 = [NSMutableData dataWithLength:frames * 2 * sizeof(int16_t)];
                int16_t *dst = (int16_t *)pcm16.mutableBytes;
                for (UInt32 i = 0; i < frames; i++) {
                    dst[i * 2] = src[i];
                    dst[i * 2 + 1] = src[i];
                }
            }
        } else {
            pcm16 = [NSMutableData dataWithBytes:abl->mBuffers[0].mData length:abl->mBuffers[0].mDataByteSize];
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
                for (UInt32 i = 0; i < frames; i++) {
                    dst[i * 2] = xdeskFloatToPCM16(src[i * ch]);
                    dst[i * 2 + 1] = xdeskFloatToPCM16(src[i * ch + 1]);
                }
            }
        }
    }

    if (blockBuf != NULL) {
        CFRelease(blockBuf);
    }

    // Linearly resample to 48 kHz stereo if macOS delivers another rate (e.g. 44.1 kHz Bluetooth audio).
    if (pcm16.length >= 4 && asbd != NULL && asbd->mSampleRate > 0 && fabs(asbd->mSampleRate - 48000.0) > 1.0) {
        UInt32 inFrames = (UInt32)(pcm16.length / (2 * sizeof(int16_t)));
        UInt32 outFrames = (UInt32)llround((double)inFrames * 48000.0 / asbd->mSampleRate);
        if (outFrames > 0) {
            NSMutableData *resampled = [NSMutableData dataWithLength:outFrames * 2 * sizeof(int16_t)];
            const int16_t *src = (const int16_t *)pcm16.bytes;
            int16_t *dst = (int16_t *)resampled.mutableBytes;
            double step = (double)inFrames / (double)outFrames;
            for (UInt32 i = 0; i < outFrames; i++) {
                double pos = (double)i * step;
                UInt32 idx = (UInt32)pos;
                if (idx >= inFrames - 1) {
                    dst[i * 2] = src[(inFrames - 1) * 2];
                    dst[i * 2 + 1] = src[(inFrames - 1) * 2 + 1];
                } else {
                    double frac = pos - (double)idx;
                    dst[i * 2] = (int16_t)llround(src[idx * 2] * (1.0 - frac) + src[(idx + 1) * 2] * frac);
                    dst[i * 2 + 1] = (int16_t)llround(src[idx * 2 + 1] * (1.0 - frac) + src[(idx + 1) * 2 + 1] * frac);
                }
            }
            pcm16 = resampled;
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
    xdeskFreshFrame(self.handle);
    self.lastImage = (__bridge id)pixelBuffer;
    [self encodeLatestImage];
    }
}

- (void)scheduleIdleRefresh {
    dispatch_source_set_timer(self.idleTimer, dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC),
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
    OSStatus encSt = VTCompressionSessionEncodeFrame(self.vtSession, pixelBuffer, pts, kCMTimeInvalid, frameProps, NULL, NULL);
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

int xdesk_mac_capture_start(uint64_t handle, uint32_t display_id, int fps, int bitrate_kbps, int chroma_444, int use_hevc) {
    @autoreleasepool {
    initCapturerRegistry();
    XDeskMacCapturer *capturer = [XDeskMacCapturer new];
    capturer.handle = handle;

    [gCapturersLock lock];
    gCapturers[@(handle)] = capturer;
    [gCapturersLock unlock];

    int rc = [capturer startWithDisplayID:display_id fps:fps bitrateKbps:bitrate_kbps chroma444:(chroma_444 != 0) useHEVC:(use_hevc != 0)];
    if (rc != 0) {
        [gCapturersLock lock];
        [gCapturers removeObjectForKey:@(handle)];
        [gCapturersLock unlock];
    }
    return rc;
    }
}

static int displayRefreshRateForID(CGDirectDisplayID did) {
    CGDisplayModeRef mode = CGDisplayCopyDisplayMode(did);
    if (mode != NULL) {
        double hz = CGDisplayModeGetRefreshRate(mode);
        CGDisplayModeRelease(mode);
        if (hz > 0) {
            return (int)llround(hz);
        }
    }
    if (@available(macOS 12.0, *)) {
        for (NSScreen *screen in [NSScreen screens]) {
            NSNumber *num = screen.deviceDescription[@"NSScreenNumber"];
            if (num != nil && (CGDirectDisplayID)num.unsignedIntValue == did) {
                NSInteger maxFps = screen.maximumFramesPerSecond;
                if (maxFps > 0) {
                    return (int)maxFps;
                }
            }
        }
    }
    return 0;
}

void xdesk_mac_gpu(char *buf, int size) {
    @autoreleasepool {
        id<MTLDevice> device = CGDirectDisplayCopyCurrentMetalDevice(CGMainDisplayID());
        if (device.name.length) snprintf(buf, size, "%s", device.name.UTF8String);
    }
}

int xdesk_mac_primary_refresh_rate(void) {
    return displayRefreshRateForID(CGMainDisplayID());
}

// WindowServer can initially choose 1080p even when the descriptor only
// advertises 4K. Select and verify the owned mode before starting capture.
static BOOL activateVirtualMode(CGDirectDisplayID did, int width, int height, int hz) {
    if (did == 0) return NO;
    int stable = 0;
    for (int i = 0; i < 32; i++) {
        usleep(100000);
        if (!CGDisplayIsActive(did) || CGDisplayVendorNumber(did) != 0x5844) continue;
        CGDisplayModeRef current = CGDisplayCopyDisplayMode(did);
        if (current == NULL) continue;
        BOOL matches = CGDisplayModeGetPixelWidth(current) == width &&
            CGDisplayModeGetPixelHeight(current) == height &&
            llround(CGDisplayModeGetRefreshRate(current)) == hz;
        CGDisplayModeRelease(current);
        if (matches) {
            if (++stable == 3) return YES;
            continue;
        }
        stable = 0;
        if (i % 4 != 0) continue;
        NSDictionary *options = @{(__bridge NSString *)kCGDisplayShowDuplicateLowResolutionModes:@YES};
        NSArray *available = CFBridgingRelease(CGDisplayCopyAllDisplayModes(did, (__bridge CFDictionaryRef)options));
        for (id option in available) {
            CGDisplayModeRef mode = (__bridge CGDisplayModeRef)option;
            if (CGDisplayModeGetPixelWidth(mode) == width && CGDisplayModeGetPixelHeight(mode) == height &&
                llround(CGDisplayModeGetRefreshRate(mode)) == hz) {
                if (CGDisplaySetDisplayMode(did, mode, NULL) == kCGErrorSuccess) break;
            }
        }
    }
    return NO;
}

uint32_t xdesk_mac_virtual_display_set(int enabled, int width, int height, int refresh_hz) {
    @autoreleasepool {
    initCapturerRegistry();
    [gDisplayLock lock];
    if (!enabled) {
        gVirtualDisplay = nil;
        gVirtualDisplayID = 0;
        [gDisplayLock unlock];
        return 0;
    }
    if (gVirtualDisplay != nil && gVirtualDisplayID != 0) {
        uint32_t existing = gVirtualDisplayID;
        [gDisplayLock unlock];
        return existing;
    }

    Class descCls = NSClassFromString(@"CGVirtualDisplayDescriptor");
    Class modeCls = NSClassFromString(@"CGVirtualDisplayMode");
    Class settingsCls = NSClassFromString(@"CGVirtualDisplaySettings");
    Class vdCls = NSClassFromString(@"CGVirtualDisplay");
    if (!descCls || !modeCls || !settingsCls || !vdCls) {
        [gDisplayLock unlock];
        NSLog(@"[xdesk-mac] CGVirtualDisplay classes unavailable on this macOS version");
        return 0;
    }

    if (width <= 0) width = 2560;
    if (height <= 0) height = 1440;
    if (refresh_hz <= 0) refresh_hz = 60;

    // WindowServer may choose the largest advertised mode regardless of
    // array order. Give each temporary display exactly one pixel mode.
    int maxW = width;
    int maxH = height;

    id<XDeskVirtualDisplay> vd = nil;
    for (int attempt = 0; attempt < 3; attempt++) {
        id<XDeskVirtualDisplayDesc> desc = (id<XDeskVirtualDisplayDesc>)[[descCls alloc] init];
        [desc setName:@"XDesk Virtual Display"];
        [desc setMaxPixelsWide:(unsigned int)maxW];
        [desc setMaxPixelsHigh:(unsigned int)maxH];
        [desc setSizeInMillimeters:CGSizeMake(600.0, 340.0)];
        [desc setProductID:0x0101];
        [desc setVendorID:0x5844];
        [desc setSerialNum:(unsigned int)((arc4random() & 0xFFFF) | 1)];
        [desc setRedPrimary:CGPointMake(0.64, 0.33)];
        [desc setGreenPrimary:CGPointMake(0.30, 0.60)];
        [desc setBluePrimary:CGPointMake(0.15, 0.06)];
        [desc setWhitePoint:CGPointMake(0.3127, 0.3290)];
        [desc setQueue:dispatch_get_main_queue()];

        vd = [(id<XDeskVirtualDisplay>)[vdCls alloc] initWithDescriptor:desc];
        if (vd != nil) {
            break;
        }
        usleep(300000);
    }
    if (vd == nil) {
        [gDisplayLock unlock];
        NSLog(@"[xdesk-mac] CGVirtualDisplay initWithDescriptor failed after retries");
        return 0;
    }

    BOOL applied = NO;
    for (int attempt = 0; attempt < 2; attempt++) {
        if (attempt == 1) {
            if (refresh_hz == 60) break;
            refresh_hz = 60;
        }
        id mode = [(id<XDeskVirtualDisplayMode>)[modeCls alloc] initWithWidth:(unsigned int)width height:(unsigned int)height refreshRate:(double)refresh_hz];
        if (!mode) continue;
        id<XDeskVirtualDisplaySettings> settings = (id<XDeskVirtualDisplaySettings>)[[settingsCls alloc] init];
        [settings setHiDPI:1];
        [settings setModes:@[mode]];
        applied = [vd applySettings:settings] && activateVirtualMode([vd displayID], width, height, refresh_hz);
        if (applied) break;
    }
    if (!applied) {
        [gDisplayLock unlock];
        NSLog(@"[xdesk-mac] CGVirtualDisplay applySettings failed");
        return 0;
    }

    gVirtualDisplayID = (uint32_t)[vd displayID];
    if (gVirtualDisplayID != 0) gVirtualDisplay = vd;
    uint32_t createdID = gVirtualDisplayID;
    [gDisplayLock unlock];
    NSLog(@"[xdesk-mac] created virtual display id=%u (%dx%d @ %dHz)", createdID, width, height, refresh_hz);
    return createdID;
    }
}

int xdesk_mac_list_displays(XDeskDisplayInfo *out, int max_count) {
    @autoreleasepool {
    if (out == NULL || max_count <= 0) {
        return 0;
    }
    CGDirectDisplayID ids[16];
    uint32_t count = 0;
    if (CGGetActiveDisplayList(16, ids, &count) != kCGErrorSuccess) {
        return -1;
    }
    CGDirectDisplayID mainID = CGMainDisplayID();
    int written = 0;
    initCapturerRegistry();
    [gDisplayLock lock];
    uint32_t virtualID = gVirtualDisplayID;
    [gDisplayLock unlock];
    int nonMainIdx = 2;
    for (uint32_t i = 0; i < count && written < max_count; i++) {
        CGDirectDisplayID did = ids[i];
        XDeskDisplayInfo info;
        memset(&info, 0, sizeof(info));
        info.id = (uint32_t)did;
        info.width = (int)CGDisplayPixelsWide(did);
        info.height = (int)CGDisplayPixelsHigh(did);
        info.refresh_rate = displayRefreshRateForID(did);
        info.is_main = (did == mainID) ? 1 : 0;
        info.is_virtual = (virtualID != 0 && did == (CGDirectDisplayID)virtualID) ? 1 : 0;
        if (info.is_virtual) {
            CGDisplayModeRef mode = CGDisplayCopyDisplayMode(did);
            if (mode != NULL) {
                info.width = (int)CGDisplayModeGetPixelWidth(mode);
                info.height = (int)CGDisplayModeGetPixelHeight(mode);
                info.refresh_rate = (int)llround(CGDisplayModeGetRefreshRate(mode));
                CGDisplayModeRelease(mode);
            }
            snprintf(info.name, sizeof(info.name), "XDesk 虚拟屏");
        } else if (info.is_main) {
            snprintf(info.name, sizeof(info.name), "主显示器");
        } else {
            snprintf(info.name, sizeof(info.name), "显示器 %d", nonMainIdx++);
        }
        out[written++] = info;
    }
    return written;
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
        if (!c.stream || !c.configuration) return;
        c.configuration.showsCursor = (show != 0);
        [c.stream updateConfiguration:c.configuration completionHandler:^(NSError *error) {
            if (error) {
                NSLog(@"[xdesk-mac] cursor toggle configuration failed: %@", error);
            }
        }];
    }
}

void xdesk_mac_audio_toggle(uint64_t handle, int enabled) {
    if (@available(macOS 13.0, *)) {
        [gCapturersLock lock];
        XDeskMacCapturer *c = gCapturers[@(handle)];
        [gCapturersLock unlock];
        if (!c) return;
        c.audioEnabled = (enabled != 0);
    }
}

#include <stdatomic.h>

void xdesk_init_display_events(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];
        [NSApp finishLaunching];
    }
}

void xdesk_pump_display_events(void) {
    @autoreleasepool {
        NSEvent *event = [NSApp nextEventMatchingMask:NSEventMaskAny
                                            untilDate:[NSDate dateWithTimeIntervalSinceNow:0.2]
                                               inMode:NSDefaultRunLoopMode
                                              dequeue:YES];
        if (event) [NSApp sendEvent:event];
    }
}

static _Atomic(uint64_t) displayEpoch;
static void displayChanged(CGDirectDisplayID display, CGDisplayChangeSummaryFlags flags, void *context) {
    atomic_fetch_add(&displayEpoch, 1);
}
void xdesk_watch_displays(int enabled) {
    if (enabled) CGDisplayRegisterReconfigurationCallback(displayChanged, NULL);
    else CGDisplayRemoveReconfigurationCallback(displayChanged, NULL);
}
uint64_t xdesk_display_epoch(void) { return atomic_load(&displayEpoch); }

#import "ui_darwin.h"
#import "ui_darwin_internal.h"

#import <IOSurface/IOSurface.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>

#import <AVFoundation/AVFoundation.h>

int xdesk_av1_supported(void) {
    return VTIsHardwareDecodeSupported('av01');
}

int xdesk_hdr10_supported(void) {
    @autoreleasepool {
        return VTIsHardwareDecodeSupported(kCMVideoCodecType_HEVC) &&
            NSScreen.mainScreen.maximumPotentialExtendedDynamicRangeColorComponentValue > 1.0;
    }
}

static BOOL matchesAttachment(CVPixelBufferRef buf, CFStringRef key, CFTypeRef expected) {
    CFTypeRef value = CVBufferCopyAttachment(buf, key, NULL);
    if (!value) return NO;
    BOOL matches = CFEqual(value, expected);
    CFRelease(value);
    return matches;
}

// Preserve the decoder's PQ and BT.2020 attachments. Passing a bare IOSurface
// to CALayer would discard the color metadata needed for EDR presentation.
static BOOL presentHDR(XDeskVideoView *view, CVPixelBufferRef buf, uint64_t owner) {
    OSType format = CVPixelBufferGetPixelFormatType(buf);
    if ((format != kCVPixelFormatType_420YpCbCr10BiPlanarVideoRange &&
         format != kCVPixelFormatType_420YpCbCr10BiPlanarFullRange) ||
        !matchesAttachment(buf, kCVImageBufferTransferFunctionKey, kCVImageBufferTransferFunction_SMPTE_ST_2084_PQ) ||
        !matchesAttachment(buf, kCVImageBufferColorPrimariesKey, kCVImageBufferColorPrimaries_ITU_R_2020) ||
        !matchesAttachment(buf, kCVImageBufferYCbCrMatrixKey, kCVImageBufferYCbCrMatrix_ITU_R_2020) ||
        (view.window.screen && view.window.screen.maximumPotentialExtendedDynamicRangeColorComponentValue <= 1.0)) {
        xdeskViewerOnDecoderUnavailable(owner, XDeskHDR10);
        return NO;
    }
    AVSampleBufferDisplayLayer *layer = view.hdrLayer;
    if (!layer) {
        layer = [AVSampleBufferDisplayLayer layer];
        layer.frame = view.videoLayer.bounds;
        layer.autoresizingMask = kCALayerWidthSizable | kCALayerHeightSizable;
        layer.videoGravity = AVLayerVideoGravityResize;
        [view.videoLayer addSublayer:layer];
        view.hdrLayer = layer;
        view.videoLayer.contents = nil;
    }
    id<AVQueuedSampleBufferRendering> renderer;
    AVQueuedSampleBufferRenderingStatus status;
    if (@available(macOS 14.0, *)) {
        renderer = layer.sampleBufferRenderer;
        status = layer.sampleBufferRenderer.status;
    } else {
        renderer = layer;
        // On macOS 12–13 the renderer is the layer itself.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
        status = layer.status;
#pragma clang diagnostic pop
    }
    if (status == AVQueuedSampleBufferRenderingStatusFailed) {
        xdeskViewerOnDecoderUnavailable(owner, XDeskHDR10);
        return NO;
    }
    if (!renderer.readyForMoreMediaData) return NO;
    // Reuse the uncompressed description only while dimensions, pixel
    // format and color attachments all match the decoder output.
    CMVideoFormatDescriptionRef desc = (__bridge CMVideoFormatDescriptionRef)view.hdrImageFormat;
    if (!desc || !CMVideoFormatDescriptionMatchesImageBuffer(desc, buf)) {
        if (CMVideoFormatDescriptionCreateForImageBuffer(NULL, buf, &desc) != noErr || !desc) {
            xdeskViewerOnDecoderUnavailable(owner, XDeskHDR10);
            return NO;
        }
        view.hdrImageFormat = CFBridgingRelease(desc);
    }
    CMSampleBufferRef sample = NULL;
    CMSampleTimingInfo timing = {kCMTimeInvalid, CMClockGetTime(CMClockGetHostTimeClock()), kCMTimeInvalid};
    CMSampleBufferCreateReadyWithImageBuffer(NULL, buf, desc, &timing, &sample);
    if (!sample) {
        xdeskViewerOnDecoderUnavailable(owner, XDeskHDR10);
        return NO;
    }
    CFArrayRef attachments = CMSampleBufferGetSampleAttachmentsArray(sample, true);
    if (attachments && CFArrayGetCount(attachments)) {
        CFDictionarySetValue((CFMutableDictionaryRef)CFArrayGetValueAtIndex(attachments, 0),
                             kCMSampleAttachmentKey_DisplayImmediately, kCFBooleanTrue);
    }
    [renderer enqueueSampleBuffer:sample];
    CFRelease(sample);
    return YES;
}

static void releaseAV1Data(void *ref, void *block, size_t size) {
    CFRelease(ref);
}

// A pending image and backlog count belong to a single activation of a
// transport. An old AppKit block must never consume the new route's image.
@interface XDeskDecodeRoute : NSObject {
@public
    _Atomic(void *) pendingImage;
    _Atomic(int32_t) queued;
    _Atomic(uint64_t) generation;
    CFTimeInterval outputDue; // serial decode queue
    CFTimeInterval lastSyncDecode;
    CFTimeInterval lastBacklogLog;
}
@property (nonatomic, assign) uint64_t owner;
@property (nonatomic, weak) XDeskVideoView *view;
@end

@implementation XDeskDecodeRoute
@end

static const char hdrFrameKey, avc444FrameKey, hevcFrameKey, av1FrameKey;

// A failed High 4:4:4 Predictive or CAVLC 4:4:4 decoder can still decode
// ordinary AVC. Never infer a stream's profile from a pending menu change.
static BOOL isAVC444Profile(NSData *sps) {
    if (sps.length < 2) return NO;
    const uint8_t *bytes = sps.bytes;
    return (bytes[0] & 31) == 7 && (bytes[1] == 244 || bytes[1] == 44 || bytes[1] == 144);
}

static BOOL rejectVTFormat(uint64_t owner, int format, NSData *sps) {
    if (format == XDeskAVC && !isAVC444Profile(sps)) return NO;
    xdeskViewerOnDecoderUnavailable(owner, format);
    return YES;
}

static void xdeskVTDecodeCallback(
    void *decompressionOutputRefCon,
    void *sourceFrameRefCon,
    OSStatus status,
    VTDecodeInfoFlags infoFlags,
    CVImageBufferRef imageBuffer,
    CMTime presentationTimeStamp,
    CMTime presentationDuration
) {
    XDeskDecodeRoute *route = (__bridge XDeskDecodeRoute *)decompressionOutputRefCon;
    XDeskVideoView *view = route.view;
    if (!view || view.frameRoute != route) return;
    if (status != noErr || imageBuffer == NULL) {
        if (status != noErr && sourceFrameRefCon) {
            int format = sourceFrameRefCon == &hdrFrameKey ? XDeskHDR10
                : sourceFrameRefCon == &av1FrameKey ? XDeskAV1
                : sourceFrameRefCon == &avc444FrameKey ? XDeskAVC : XDeskHEVC;
            xdeskViewerOnDecoderUnavailable(route.owner, format);
        }
        return;
    }
    if (sourceFrameRefCon == &hdrFrameKey) {
        CVBufferSetAttachment(imageBuffer, CFSTR("XDeskHDR10"), kCFBooleanTrue, kCVAttachmentMode_ShouldNotPropagate);
    }
    IOSurfaceRef surface = CVPixelBufferGetIOSurface(imageBuffer);
    if (!surface) return;
    CVPixelBufferRetain(imageBuffer);
    CVPixelBufferRef prev = (CVPixelBufferRef)atomic_exchange(&route->pendingImage, (void *)imageBuffer);
    if (prev != NULL) {
        CVPixelBufferRelease(prev);
        return;
    }
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            CVPixelBufferRef buf = (CVPixelBufferRef)atomic_exchange(&route->pendingImage, NULL);
            if (buf == NULL) return;
            if (view.frameRoute != route) {
                CVPixelBufferRelease(buf);
                return;
            }
            [CATransaction begin];
            [CATransaction setDisableActions:YES];
            BOOL presented = YES;
            if (CVBufferHasAttachment(buf, CFSTR("XDeskHDR10"))) {
                presented = presentHDR(view, buf, route.owner);
            } else {
                if (view.hdrLayer) {
                    id<AVQueuedSampleBufferRendering> queue;
                    if (@available(macOS 14.0, *)) queue = view.hdrLayer.sampleBufferRenderer;
                    else queue = view.hdrLayer;
                    [queue flush];
                    [view.hdrLayer removeFromSuperlayer];
                    view.hdrLayer = nil;
                    view.hdrImageFormat = nil;
                }
                view.videoLayer.contents = (__bridge id)CVPixelBufferGetIOSurface(buf);
            }
            [CATransaction commit];
            if (!presented) {
                CVPixelBufferRelease(buf);
                return;
            }
            if (view.latestPixelBuffer) {
                CVPixelBufferRelease(view.latestPixelBuffer);
            }
            view.latestPixelBuffer = buf;
            xdeskViewerPresented(route.owner);
        }
    });
}

@implementation XDeskVideoView (Decode)

- (void)rebuildVTSession {
    if (self.vtSession) {
        VTDecompressionSessionInvalidate(self.vtSession);
        CFRelease(self.vtSession);
        self.vtSession = NULL;
    }
    if (!self.formatDesc) return;

    NSDictionary *decoderSpec = @{
        (id)kVTVideoDecoderSpecification_EnableHardwareAcceleratedVideoDecoder: @YES,
        (id)kVTVideoDecoderSpecification_RequireHardwareAcceleratedVideoDecoder:
            @(self.decodedFormat == XDeskAV1 || self.decodedFormat == XDeskHDR10),
    };
    // Let VideoToolbox select its native IOSurface pixel format so 4:4:4 streams preserve full chroma
    // instead of being downsampled to 4:2:0.
    NSMutableDictionary *destAttrs = [@{ (id)kCVPixelBufferIOSurfacePropertiesKey: @{} } mutableCopy];
    if (self.decodedFormat == XDeskHDR10) {
        destAttrs[(id)kCVPixelBufferPixelFormatTypeKey] = @(kCVPixelFormatType_420YpCbCr10BiPlanarVideoRange);
    }
    VTDecompressionOutputCallbackRecord cbRec = {
        .decompressionOutputCallback = xdeskVTDecodeCallback,
        .decompressionOutputRefCon = (__bridge void *)self.decoderRoute,
    };
    VTDecompressionSessionRef sess = NULL;
    OSStatus st = VTDecompressionSessionCreate(
        kCFAllocatorDefault,
        self.formatDesc,
        (__bridge CFDictionaryRef)decoderSpec,
        (__bridge CFDictionaryRef)destAttrs,
        &cbRec,
        &sess
    );
    if (st == noErr && sess != NULL) {
        VTSessionSetProperty(sess, kVTDecompressionPropertyKey_RealTime, kCFBooleanTrue);
        self.vtSession = sess;
        self.consecutiveDecodeErrors = 0;
        self.awaitingIDR = YES;
    } else {
        NSLog(@"[viewer] VTDecompressionSessionCreate failed: %d", (int)st);
        rejectVTFormat(self.decoderRoute.owner, self.decodedFormat, self.cachedSPS);
    }
}

// Zero means decode references only. Under pressure, advance the 60 Hz
// deadline from its prior phase so a late frame doesn't delay every successor.
// Allow sub-millisecond jitter. Bound catch-up to one short interval and
// start fresh after two missed slots, with no accumulated output debt.
static CFTimeInterval nextVTOutput(int32_t queuedBehind, BOOL hasIDR, CFTimeInterval now, CFTimeInterval due) {
    const CFTimeInterval interval = 1.0 / 60.0;
    if (hasIDR || queuedBehind < 2 || due == 0 || now >= due + 2 * interval) return now + interval;
    if (now + 0.001 < due) return 0;
    return MAX(due + interval, now + interval / 4);
}

- (void)enqueueFrame:(NSData *)data owner:(uint64_t)owner independent:(BOOL)independent format:(int)format config:(NSData *)config width:(int)width height:(int)height {
    if (owner == 0) return;
    XDeskDecodeRoute *route = self.frameRoute;
    if (route.owner != owner) {
        @synchronized (self) {
            route = self.frameRoute;
            if (owner < route.owner) return;
            if (route.owner != owner) {
                route = [XDeskDecodeRoute new];
                route.owner = owner;
                route.view = self;
                self.frameRoute = route;
            }
        }
    }
    // A complete new GOP already in hand supersedes the pending work.
    // Never skip a delta if an upcoming keyframe still needs cached headers.
    uint64_t generation = independent ? atomic_fetch_add(&route->generation, 1) + 1 : atomic_load(&route->generation);
    CFTimeInterval queuedAt = CACurrentMediaTime();
    atomic_fetch_add(&route->queued, 1);
    dispatch_async(self.decodeQueue, ^{
        @autoreleasepool {
        int32_t queuedBehind = atomic_fetch_sub(&route->queued, 1) - 1;
        if (self.frameRoute != route || generation != atomic_load(&route->generation)) return;
        if (self.decoderRoute != route) {
            // Keep the prior callback context alive through VT invalidation.
            // A matching codec alone cannot establish reference continuity.
            if (self.formatDesc) {
                CFRelease(self.formatDesc);
                self.formatDesc = NULL;
            }
            [self rebuildVTSession];
            self.decoderRoute = route;
            self.awaitingIDR = YES;
        }
        const uint8_t *bytes = (const uint8_t *)data.bytes;
        NSUInteger len = data.length;
        BOOL av1 = format == XDeskAV1;
        BOOL isHEVC = format == XDeskHEVC || format == XDeskHDR10;
        if (!bytes || len == 0 || (!av1 && len < 4)) return;

        BOOL hasIDR = av1 && config != nil;
        BOOL changed = !self.formatDesc || self.decodedFormat != format;
        CMVideoFormatDescriptionRef desc = NULL;
        NSMutableArray<NSData *> *vcls = nil;
        if (av1) {
            if (changed && !hasIDR) return;
            if (hasIDR && (changed || ![self.cachedAV1Config isEqualToData:config])) {
                NSDictionary *extensions = @{
                    (id)kCMFormatDescriptionExtension_SampleDescriptionExtensionAtoms: @{@"av1C": config}
                };
                if (CMVideoFormatDescriptionCreate(NULL, 'av01', width, height,
                        (__bridge CFDictionaryRef)extensions, &desc) != noErr || !desc) {
                    xdeskViewerOnDecoderUnavailable(owner, XDeskAV1);
                    return;
                }
                self.cachedAV1Config = config;
            }
        } else {
            if (changed) {
                self.cachedVPS = self.cachedSPS = self.cachedPPS = nil;
                self.cachedAV1Config = nil;
            }
            vcls = [NSMutableArray arrayWithCapacity:4];
            // Walk each Annex B unit once, including the last one. Retain
            // parameter sets only when needed. Slice payloads borrow data
            // for this synchronous conversion to length-prefixed samples.
            NSUInteger start = NSNotFound;
            for (NSUInteger i = 0; i <= len;) {
                NSUInteger prefix = 0;
                if (i + 2 < len && bytes[i] == 0 && bytes[i+1] == 0) {
                    if (bytes[i+2] == 1) prefix = 3;
                    else if (i + 3 < len && bytes[i+2] == 0 && bytes[i+3] == 1) prefix = 4;
                }
                if (i != len && !prefix) { i++; continue; }
                if (start != NSNotFound && i > start) {
                    uint8_t nt = isHEVC ? (bytes[start] >> 1) & 0x3f : bytes[start] & 0x1f;
                    NSUInteger size = i - start;
                    if (isHEVC ? (nt >= 32 && nt <= 34) : (nt == 7 || nt == 8)) {
                        NSData *nal = [NSData dataWithBytes:bytes + start length:size];
                        if (isHEVC && nt == 32) {
                            changed |= ![self.cachedVPS isEqualToData:nal];
                            self.cachedVPS = nal;
                        } else if (nt == (isHEVC ? 33 : 7)) {
                            changed |= ![self.cachedSPS isEqualToData:nal];
                            self.cachedSPS = nal;
                        } else {
                            changed |= ![self.cachedPPS isEqualToData:nal];
                            self.cachedPPS = nal;
                        }
                    } else if (isHEVC ? (nt <= 21 || nt == 39 || nt == 40) : (nt >= 1 && nt <= 5)) {
                        hasIDR |= isHEVC ? (nt >= 16 && nt <= 21) : nt == 5;
                        [vcls addObject:[NSData dataWithBytesNoCopy:(void *)(bytes + start) length:size freeWhenDone:NO]];
                    }
                }
                if (i == len) break;
                i += prefix;
                start = i;
            }
            if (changed) {
                if (!self.cachedSPS || !self.cachedPPS || (isHEVC && !self.cachedVPS)) return;
                const uint8_t *ptrs[] = {self.cachedVPS.bytes, self.cachedSPS.bytes, self.cachedPPS.bytes};
                size_t sizes[] = {self.cachedVPS.length, self.cachedSPS.length, self.cachedPPS.length};
                OSStatus st = isHEVC
                    ? CMVideoFormatDescriptionCreateFromHEVCParameterSets(NULL, 3, ptrs, sizes, 4, NULL, &desc)
                    : CMVideoFormatDescriptionCreateFromH264ParameterSets(NULL, 2, ptrs + 1, sizes + 1, 4, &desc);
                if (st != noErr || !desc) {
                    rejectVTFormat(owner, format, self.cachedSPS);
                    return;
                }
            }
        }
        if (desc) {
            if (self.formatDesc) CFRelease(self.formatDesc);
            self.formatDesc = desc;
            self.decodedFormat = format;
            CMVideoDimensions dims = CMVideoFormatDescriptionGetDimensions(desc);
            dispatch_async(dispatch_get_main_queue(), ^{
                if (self.frameRoute != route) return;
                self.videoWidth = dims.width;
                self.videoHeight = dims.height;
                [self updateVideoLayerLayout];
            });
        }
        // Retrying the same rejected format on every dependent frame can
        // starve the replacement keyframe.
        if (desc || (hasIDR && self.formatDesc && !self.vtSession)) [self rebuildVTSession];
        if (!self.formatDesc || !self.vtSession || (!av1 && vcls.count == 0)) return;

        // A short network burst can deliver several interdependent frames at
        // once. Decode the references without presenting their stale images.
        // Only abandon the chain when the decoder has fallen behind in time.
        CFTimeInterval now = CACurrentMediaTime();
        // Creating a cold VT session can take longer than the entire queue
        // budget. Give dependents a chance to catch up once their IDR decodes.
        CFTimeInterval wait = now - MAX(queuedAt, route->lastSyncDecode);
        if (!hasIDR && queuedBehind >= 2 && wait >= 0.033 && now - route->lastBacklogLog >= 10) {
            route->lastBacklogLog = now;
            NSLog(@"[viewer] VT decode backlog %.1f ms, %d newer frames", 1000 * wait, queuedBehind);
        }
        if (av1 && !hasIDR && queuedBehind >= 2 && wait >= 0.065) {
            xdeskViewerOnAV1Backlog(owner);
        }
        if (!hasIDR && queuedBehind >= 3 && wait >= 0.100) {
            self.awaitingIDR = YES;
        }
        if (self.awaitingIDR) {
            if (!hasIDR) {
                xdeskViewerOnRequestKeyframe(owner);
                return;
            }
            self.awaitingIDR = NO;
        }

        CMBlockBufferRef blockBuf = NULL;
        size_t totalSize = 0;
        if (av1) {
            totalSize = data.length;
            CMBlockBufferCustomBlockSource source = {
                .version = kCMBlockBufferCustomBlockSourceVersion,
                .FreeBlock = releaseAV1Data,
                .refCon = (__bridge_retained void *)data,
            };
            if (CMBlockBufferCreateWithMemoryBlock(NULL, (void *)data.bytes, totalSize, NULL, &source,
                    0, totalSize, 0, &blockBuf) != noErr || !blockBuf) {
                CFRelease(source.refCon);
                return;
            }
        } else {
            for (NSData *nal in vcls) totalSize += 4 + nal.length;
            uint8_t *buffer = malloc(totalSize);
            if (!buffer) return;
            size_t off = 0;
            for (NSData *nal in vcls) {
                uint32_t size = CFSwapInt32HostToBig((uint32_t)nal.length);
                memcpy(buffer + off, &size, 4);
                memcpy(buffer + off + 4, nal.bytes, nal.length);
                off += 4 + nal.length;
            }
            if (CMBlockBufferCreateWithMemoryBlock(NULL, buffer, totalSize, kCFAllocatorDefault, NULL,
                    0, totalSize, 0, &blockBuf) != noErr || !blockBuf) {
                free(buffer);
                return;
            }
        }

        CMSampleBufferRef sampleBuf = NULL;
        size_t sampleSize = totalSize;
        CMTime pts = CMClockGetTime(CMClockGetHostTimeClock());
        CMSampleTimingInfo timing = {
            .duration = kCMTimeInvalid,
            .presentationTimeStamp = pts,
            .decodeTimeStamp = kCMTimeInvalid,
        };
        OSStatus sSt = CMSampleBufferCreateReady(
            kCFAllocatorDefault, blockBuf, self.formatDesc, 1, 1, &timing, 1, &sampleSize, &sampleBuf
        );
        CFRelease(blockBuf);
        if (sSt != noErr || sampleBuf == NULL) return;

        CFArrayRef attachments = CMSampleBufferGetSampleAttachmentsArray(sampleBuf, true);
        if (attachments && CFArrayGetCount(attachments) > 0) {
            CFMutableDictionaryRef dict = (CFMutableDictionaryRef)CFArrayGetValueAtIndex(attachments, 0);
            CFDictionarySetValue(dict, kCMSampleAttachmentKey_DisplayImmediately, kCFBooleanTrue);
            CFDictionarySetValue(dict, kCMSampleAttachmentKey_NotSync, hasIDR ? kCFBooleanFalse : kCFBooleanTrue);
        }

        CFTimeInterval next = nextVTOutput(queuedBehind, hasIDR, now, route->outputDue);
        VTDecodeFrameFlags flags = next == 0 ? kVTDecodeFrame_DoNotOutputFrame : kVTDecodeFrame_1xRealTimePlayback;
        VTDecodeInfoFlags flagsOut = 0;
        void *tag = format == XDeskHDR10 ? (void *)&hdrFrameKey
            : av1 ? (void *)&av1FrameKey
            : isHEVC ? (void *)&hevcFrameKey
            : isAVC444Profile(self.cachedSPS) ? (void *)&avc444FrameKey : NULL;
        OSStatus dSt = VTDecompressionSessionDecodeFrame(self.vtSession, sampleBuf, flags, tag, &flagsOut);
        CFRelease(sampleBuf);
        if (dSt == noErr) {
            if (hasIDR) route->lastSyncDecode = CACurrentMediaTime();
            if (next != 0 && !(flagsOut & kVTDecodeInfo_FrameDropped)) route->outputDue = next;
            self.consecutiveDecodeErrors = 0;
        } else {
            NSLog(@"[viewer] VTDecompressionSessionDecodeFrame err=%d", (int)dSt);
            self.consecutiveDecodeErrors++;
            if ((hasIDR || self.consecutiveDecodeErrors >= 2) && rejectVTFormat(owner, format, self.cachedSPS)) {
                return;
            }
            if (dSt == kVTInvalidSessionErr || dSt == kVTVideoDecoderMalfunctionErr || self.consecutiveDecodeErrors >= 2) {
                [self rebuildVTSession];
            } else {
                self.awaitingIDR = YES;
            }
            xdeskViewerOnRequestKeyframe(owner);
        }
        }
    });
}

@end

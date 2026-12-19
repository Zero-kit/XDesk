#import "ui_darwin.h"
#import "ui_darwin_internal.h"

#import <IOSurface/IOSurface.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>

static _Atomic(void *) gPendingPixelBuffer = NULL;

static void xdeskVTDecodeCallback(
    void *decompressionOutputRefCon,
    void *sourceFrameRefCon,
    OSStatus status,
    VTDecodeInfoFlags infoFlags,
    CVImageBufferRef imageBuffer,
    CMTime presentationTimeStamp,
    CMTime presentationDuration
) {
    if (status != noErr || imageBuffer == NULL) return;
    IOSurfaceRef surface = CVPixelBufferGetIOSurface(imageBuffer);
    if (!surface) return;
    CVPixelBufferRetain(imageBuffer);
    CVPixelBufferRef prev = (CVPixelBufferRef)atomic_exchange(&gPendingPixelBuffer, (void *)imageBuffer);
    if (prev != NULL) {
        CVPixelBufferRelease(prev);
        return;
    }
    XDeskVideoView *view = (__bridge XDeskVideoView *)decompressionOutputRefCon;
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            CVPixelBufferRef buf = (CVPixelBufferRef)atomic_exchange(&gPendingPixelBuffer, NULL);
            if (buf == NULL) return;
            IOSurfaceRef surf = CVPixelBufferGetIOSurface(buf);
            if (surf) {
                [CATransaction begin];
                [CATransaction setDisableActions:YES];
                view.videoLayer.contents = (__bridge id)surf;
                [CATransaction commit];
            }
            if (view.latestPixelBuffer) {
                CVPixelBufferRelease(view.latestPixelBuffer);
            }
            view.latestPixelBuffer = buf;
            xdeskViewerPresented();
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
    };
    // Let VideoToolbox select its native IOSurface pixel format so 4:4:4 streams preserve full chroma
    // instead of being downsampled to 4:2:0.
    NSDictionary *destAttrs = @{
        (id)kCVPixelBufferIOSurfacePropertiesKey: @{},
    };
    VTDecompressionOutputCallbackRecord cbRec = {
        .decompressionOutputCallback = xdeskVTDecodeCallback,
        .decompressionOutputRefCon = (__bridge void *)self,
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
    }
}

static volatile int32_t gPendingDecodeCount = 0;

- (void)enqueueAnnexB:(NSData *)data isHEVC:(BOOL)isHEVC {
    __sync_add_and_fetch(&gPendingDecodeCount, 1);
    dispatch_async(self.decodeQueue, ^{
        @autoreleasepool {
        int32_t queuedBehind = __sync_sub_and_fetch(&gPendingDecodeCount, 1);
        const uint8_t *bytes = (const uint8_t *)data.bytes;
        NSUInteger len = data.length;
        if (!bytes || len < 4) return;

        NSMutableArray<NSData *> *vcls = [NSMutableArray array];
        NSData *newVPS = nil;
        NSData *newSPS = nil;
        NSData *newPPS = nil;
        BOOL hasIDR = NO;

        NSUInteger i = 0;
        NSUInteger naluStart = NSNotFound;
        while (i < len) {
            int scLen = 0;
            if (i + 3 < len && bytes[i] == 0 && bytes[i + 1] == 0 && bytes[i + 2] == 0 && bytes[i + 3] == 1) {
                scLen = 4;
            } else if (i + 2 < len && bytes[i] == 0 && bytes[i + 1] == 0 && bytes[i + 2] == 1) {
                scLen = 3;
            }
            if (scLen > 0) {
                if (naluStart != NSNotFound && i > naluStart) {
                    NSData *nal = [NSData dataWithBytes:bytes + naluStart length:(i - naluStart)];
                    const uint8_t *nb = (const uint8_t *)nal.bytes;
                    if (isHEVC) {
                        uint8_t nt = (nb[0] >> 1) & 0x3F;
                        if (nt == 32) newVPS = nal;
                        else if (nt == 33) newSPS = nal;
                        else if (nt == 34) newPPS = nal;
                        else if (nt <= 21) {
                            if (nt >= 16 && nt <= 21) hasIDR = YES;
                            [vcls addObject:nal];
                        }
                    } else {
                        uint8_t nt = nb[0] & 0x1F;
                        if (nt == 7) newSPS = nal;
                        else if (nt == 8) newPPS = nal;
                        else if (nt >= 1 && nt <= 5) {
                            if (nt == 5) hasIDR = YES;
                            [vcls addObject:nal];
                        }
                    }
                }
                i += (NSUInteger)scLen;
                naluStart = i;
                continue;
            }
            i++;
        }
        if (naluStart != NSNotFound && len > naluStart) {
            NSData *nal = [NSData dataWithBytes:bytes + naluStart length:(len - naluStart)];
            const uint8_t *nb = (const uint8_t *)nal.bytes;
            if (isHEVC) {
                uint8_t nt = (nb[0] >> 1) & 0x3F;
                if (nt == 32) newVPS = nal;
                else if (nt == 33) newSPS = nal;
                else if (nt == 34) newPPS = nal;
                else if (nt <= 21) {
                    if (nt >= 16 && nt <= 21) hasIDR = YES;
                    [vcls addObject:nal];
                }
            } else {
                uint8_t nt = nb[0] & 0x1F;
                if (nt == 7) newSPS = nal;
                else if (nt == 8) newPPS = nal;
                else if (nt >= 1 && nt <= 5) {
                    if (nt == 5) hasIDR = YES;
                    [vcls addObject:nal];
                }
            }
        }

        BOOL vpsChanged = (newVPS != nil && (!self.cachedVPS || ![self.cachedVPS isEqualToData:newVPS]));
        BOOL spsChanged = (newSPS != nil && (!self.cachedSPS || ![self.cachedSPS isEqualToData:newSPS]));
        BOOL ppsChanged = (newPPS != nil && (!self.cachedPPS || ![self.cachedPPS isEqualToData:newPPS]));
        if (vpsChanged) self.cachedVPS = newVPS;
        if (spsChanged) self.cachedSPS = newSPS;
        if (ppsChanged) self.cachedPPS = newPPS;

        BOOL formatUpdated = NO;
        BOOL needFormatUpdate = !self.formatDesc || self.cachedIsHEVC != isHEVC || spsChanged || ppsChanged || (isHEVC && vpsChanged);
        if (needFormatUpdate &&
            ((!isHEVC && self.cachedSPS && self.cachedPPS) ||
             (isHEVC && self.cachedVPS && self.cachedSPS && self.cachedPPS))) {
            CMVideoFormatDescriptionRef desc = NULL;
            OSStatus st = -1;
            if (isHEVC) {
                const uint8_t *ptrs[3] = {
                    (const uint8_t *)self.cachedVPS.bytes,
                    (const uint8_t *)self.cachedSPS.bytes,
                    (const uint8_t *)self.cachedPPS.bytes,
                };
                size_t sizes[3] = {self.cachedVPS.length, self.cachedSPS.length, self.cachedPPS.length};
                if (@available(macOS 10.13, *)) {
                    st = CMVideoFormatDescriptionCreateFromHEVCParameterSets(kCFAllocatorDefault, 3, ptrs, sizes, 4, NULL, &desc);
                }
            } else {
                const uint8_t *ptrs[2] = {
                    (const uint8_t *)self.cachedSPS.bytes,
                    (const uint8_t *)self.cachedPPS.bytes,
                };
                size_t sizes[2] = {self.cachedSPS.length, self.cachedPPS.length};
                st = CMVideoFormatDescriptionCreateFromH264ParameterSets(kCFAllocatorDefault, 2, ptrs, sizes, 4, &desc);
            }
            if (st == noErr && desc != NULL) {
                if (self.formatDesc) CFRelease(self.formatDesc);
                self.formatDesc = desc;
                self.cachedIsHEVC = isHEVC;
                formatUpdated = YES;
                CMVideoDimensions dims = CMVideoFormatDescriptionGetDimensions(desc);
                dispatch_async(dispatch_get_main_queue(), ^{
                    self.videoWidth = dims.width;
                    self.videoHeight = dims.height;
                    [self updateVideoLayerLayout];
                });
            }
        }

        if (formatUpdated || (self.formatDesc && !self.vtSession)) {
            [self rebuildVTSession];
        }
        if (!self.formatDesc || !self.vtSession || vcls.count == 0) return;

        // Drop stale non-IDR frames when 3+ newer frames are already queued behind us.
        if (!hasIDR && queuedBehind >= 3) {
            self.awaitingIDR = YES;
            CFTimeInterval now = CACurrentMediaTime();
            if (now - self.lastKeyframeReqTime >= 0.35) {
                self.lastKeyframeReqTime = now;
                xdeskViewerOnRequestKeyframe();
            }
            return;
        }
        if (self.awaitingIDR) {
            if (!hasIDR) {
                CFTimeInterval now = CACurrentMediaTime();
                if (now - self.lastKeyframeReqTime >= 0.35) {
                    self.lastKeyframeReqTime = now;
                    xdeskViewerOnRequestKeyframe();
                }
                return;
            }
            self.awaitingIDR = NO;
        }

        size_t totalSize = 0;
        for (NSData *nal in vcls) {
            totalSize += 4 + nal.length;
        }
        uint8_t *avccBuf = (uint8_t *)malloc(totalSize);
        if (!avccBuf) return;
        size_t off = 0;
        for (NSData *nal in vcls) {
            uint32_t nlen = (uint32_t)nal.length;
            avccBuf[off] = (uint8_t)((nlen >> 24) & 0xFF);
            avccBuf[off + 1] = (uint8_t)((nlen >> 16) & 0xFF);
            avccBuf[off + 2] = (uint8_t)((nlen >> 8) & 0xFF);
            avccBuf[off + 3] = (uint8_t)(nlen & 0xFF);
            memcpy(avccBuf + off + 4, nal.bytes, nlen);
            off += 4 + nlen;
        }

        CMBlockBufferRef blockBuf = NULL;
        OSStatus bSt = CMBlockBufferCreateWithMemoryBlock(
            kCFAllocatorDefault, avccBuf, totalSize, kCFAllocatorDefault, NULL, 0, totalSize, 0, &blockBuf
        );
        if (bSt != noErr || blockBuf == NULL) {
            free(avccBuf);
            return;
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

        VTDecodeFrameFlags flags = kVTDecodeFrame_1xRealTimePlayback;
        VTDecodeInfoFlags flagsOut = 0;
        OSStatus dSt = VTDecompressionSessionDecodeFrame(self.vtSession, sampleBuf, flags, NULL, &flagsOut);
        CFRelease(sampleBuf);
        if (dSt == noErr) {
            self.consecutiveDecodeErrors = 0;
        } else {
            NSLog(@"[viewer] VTDecompressionSessionDecodeFrame err=%d", (int)dSt);
            self.consecutiveDecodeErrors++;
            if (dSt == kVTInvalidSessionErr || dSt == kVTVideoDecoderMalfunctionErr || self.consecutiveDecodeErrors >= 2) {
                [self rebuildVTSession];
            } else {
                self.awaitingIDR = YES;
            }
            CFTimeInterval now = CACurrentMediaTime();
            if (now - self.lastKeyframeReqTime >= 0.35) {
                self.lastKeyframeReqTime = now;
                xdeskViewerOnRequestKeyframe();
            }
        }
        }
    });
}

@end

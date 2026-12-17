#import "ui_darwin.h"

#import <Carbon/Carbon.h>
#import <Cocoa/Cocoa.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <IOSurface/IOSurface.h>
#import <QuartzCore/QuartzCore.h>
#import <VideoToolbox/VideoToolbox.h>
#include <stdlib.h>
#include <string.h>

static uint16_t macKeyCodeToWindowsVK(unsigned short kc) {
    switch (kc) {
        case kVK_ANSI_A: return 0x41;
        case kVK_ANSI_B: return 0x42;
        case kVK_ANSI_C: return 0x43;
        case kVK_ANSI_D: return 0x44;
        case kVK_ANSI_E: return 0x45;
        case kVK_ANSI_F: return 0x46;
        case kVK_ANSI_G: return 0x47;
        case kVK_ANSI_H: return 0x48;
        case kVK_ANSI_I: return 0x49;
        case kVK_ANSI_J: return 0x4A;
        case kVK_ANSI_K: return 0x4B;
        case kVK_ANSI_L: return 0x4C;
        case kVK_ANSI_M: return 0x4D;
        case kVK_ANSI_N: return 0x4E;
        case kVK_ANSI_O: return 0x4F;
        case kVK_ANSI_P: return 0x50;
        case kVK_ANSI_Q: return 0x51;
        case kVK_ANSI_R: return 0x52;
        case kVK_ANSI_S: return 0x53;
        case kVK_ANSI_T: return 0x54;
        case kVK_ANSI_U: return 0x55;
        case kVK_ANSI_V: return 0x56;
        case kVK_ANSI_W: return 0x57;
        case kVK_ANSI_X: return 0x58;
        case kVK_ANSI_Y: return 0x59;
        case kVK_ANSI_Z: return 0x5A;
        case kVK_ANSI_0: return 0x30;
        case kVK_ANSI_1: return 0x31;
        case kVK_ANSI_2: return 0x32;
        case kVK_ANSI_3: return 0x33;
        case kVK_ANSI_4: return 0x34;
        case kVK_ANSI_5: return 0x35;
        case kVK_ANSI_6: return 0x36;
        case kVK_ANSI_7: return 0x37;
        case kVK_ANSI_8: return 0x38;
        case kVK_ANSI_9: return 0x39;
        case kVK_Return: return 0x0D;
        case kVK_Tab: return 0x09;
        case kVK_Space: return 0x20;
        case kVK_Delete: return 0x08;
        case kVK_ForwardDelete: return 0x2E;
        case kVK_Escape: return 0x1B;
        case kVK_UpArrow: return 0x26;
        case kVK_DownArrow: return 0x28;
        case kVK_LeftArrow: return 0x25;
        case kVK_RightArrow: return 0x27;
        case kVK_Home: return 0x24;
        case kVK_End: return 0x23;
        case kVK_PageUp: return 0x21;
        case kVK_PageDown: return 0x22;
        case kVK_F1: return 0x70;
        case kVK_F2: return 0x71;
        case kVK_F3: return 0x72;
        case kVK_F4: return 0x73;
        case kVK_F5: return 0x74;
        case kVK_F6: return 0x75;
        case kVK_F7: return 0x76;
        case kVK_F8: return 0x77;
        case kVK_F9: return 0x78;
        case kVK_F10: return 0x79;
        case kVK_F11: return 0x7A;
        case kVK_F12: return 0x7B;
        case kVK_ANSI_Minus: return 0xBD;
        case kVK_ANSI_Equal: return 0xBB;
        case kVK_ANSI_LeftBracket: return 0xDB;
        case kVK_ANSI_RightBracket: return 0xDD;
        case kVK_ANSI_Backslash: return 0xDC;
        case kVK_ANSI_Semicolon: return 0xBA;
        case kVK_ANSI_Quote: return 0xDE;
        case kVK_ANSI_Comma: return 0xBC;
        case kVK_ANSI_Period: return 0xBE;
        case kVK_ANSI_Slash: return 0xBF;
        case kVK_ANSI_Grave: return 0xC0;
        case kVK_Shift:
        case kVK_RightShift: return 0x10;
        case kVK_Control:
        case kVK_RightControl: return 0x11;
        case kVK_Option:
        case kVK_RightOption: return 0x12;
        case kVK_Command:
        case kVK_RightCommand: return 0x5B;
        case kVK_CapsLock: return 0x14;
        default: return 0;
    }
}

@interface XDeskPassthroughBox : NSView
@end

@implementation XDeskPassthroughBox
- (NSView *)hitTest:(NSPoint)point {
    return nil;
}
@end

@interface XDeskHudBar : NSView
@property (nonatomic, strong) NSTrackingArea *hudTrackingArea;
@end

@implementation XDeskHudBar
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (self.hudTrackingArea) {
        [self removeTrackingArea:self.hudTrackingArea];
    }
    NSTrackingAreaOptions opts = NSTrackingCursorUpdate | NSTrackingActiveAlways | NSTrackingInVisibleRect;
    self.hudTrackingArea = [[NSTrackingArea alloc] initWithRect:self.bounds options:opts owner:self userInfo:nil];
    [self addTrackingArea:self.hudTrackingArea];
}
- (void)resetCursorRects {
    [self addCursorRect:self.bounds cursor:[NSCursor arrowCursor]];
}
- (void)cursorUpdate:(NSEvent *)event {
    [[NSCursor arrowCursor] set];
}
- (void)mouseMoved:(NSEvent *)event {}
- (void)mouseDown:(NSEvent *)event {}
- (void)mouseUp:(NSEvent *)event {}
- (void)rightMouseDown:(NSEvent *)event {}
- (void)rightMouseUp:(NSEvent *)event {}
- (void)scrollWheel:(NSEvent *)event {}
@end

static NSCursor *cursorForRemoteShape(NSString *shape) {
    if (!shape) return [NSCursor arrowCursor];
    if ([shape isEqualToString:@"pointer"]) return [NSCursor pointingHandCursor];
    if ([shape isEqualToString:@"text"]) return [NSCursor IBeamCursor];
    if ([shape isEqualToString:@"crosshair"]) return [NSCursor crosshairCursor];
    if ([shape isEqualToString:@"ew-resize"] || [shape isEqualToString:@"col-resize"]) return [NSCursor resizeLeftRightCursor];
    if ([shape isEqualToString:@"ns-resize"] || [shape isEqualToString:@"row-resize"]) return [NSCursor resizeUpDownCursor];
    if ([shape isEqualToString:@"grab"] || [shape isEqualToString:@"move"] || [shape isEqualToString:@"all-scroll"]) return [NSCursor openHandCursor];
    if ([shape isEqualToString:@"grabbing"]) return [NSCursor closedHandCursor];
    if ([shape isEqualToString:@"not-allowed"]) return [NSCursor operationNotAllowedCursor];
    return [NSCursor arrowCursor];
}

@interface XDeskVideoView : NSView
@property (nonatomic, assign) VTDecompressionSessionRef vtSession;
@property (nonatomic, assign) CVPixelBufferRef latestPixelBuffer;
@property (nonatomic, assign) CFTimeInterval lastKeyframeReqTime;
@property (nonatomic, assign) BOOL awaitingIDR;
@property (nonatomic, assign) int consecutiveDecodeErrors;
@property (nonatomic, assign) int videoWidth;
@property (nonatomic, assign) int videoHeight;
@property (nonatomic, assign) CMVideoFormatDescriptionRef formatDesc;
@property (nonatomic, strong) NSData *cachedVPS;
@property (nonatomic, strong) NSData *cachedSPS;
@property (nonatomic, strong) NSData *cachedPPS;
@property (nonatomic, assign) BOOL cachedIsHEVC;
@property (nonatomic, strong) dispatch_queue_t decodeQueue;
@property (nonatomic, assign) NSEventModifierFlags lastFlags;
@property (nonatomic, strong) NSTrackingArea *trackingArea;
@property (nonatomic, strong) NSCursor *remoteCursor;
@property (nonatomic, assign) BOOL pointerInside;
- (void)enqueueAnnexB:(NSData *)data isHEVC:(BOOL)isHEVC;
- (void)applyRemoteCursorShape:(NSString *)shape;
@end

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
    XDeskVideoView *view = (__bridge XDeskVideoView *)decompressionOutputRefCon;
    dispatch_async(dispatch_get_main_queue(), ^{
        [CATransaction begin];
        [CATransaction setDisableActions:YES];
        view.layer.contents = (__bridge id)surface;
        [CATransaction commit];
        if (view.latestPixelBuffer) {
            CVPixelBufferRelease(view.latestPixelBuffer);
        }
        view.latestPixelBuffer = imageBuffer;
    });
}

@implementation XDeskVideoView

- (instancetype)initWithFrame:(NSRect)frameRect {
    self = [super initWithFrame:frameRect];
    if (self) {
        self.wantsLayer = YES;
        self.layerContentsRedrawPolicy = NSViewLayerContentsRedrawDuringViewResize;
        CALayer *layer = self.layer;
        layer.contentsGravity = kCAGravityResizeAspect;
        layer.magnificationFilter = kCAFilterLinear;
        layer.minificationFilter = kCAFilterLinear;
        CGColorRef bg = CGColorCreateGenericRGB(0.027, 0.035, 0.055, 1.0);
        layer.backgroundColor = bg;
        CGColorRelease(bg);
        _decodeQueue = dispatch_queue_create("io.xdesk.viewer.decode", DISPATCH_QUEUE_SERIAL);
        _remoteCursor = [NSCursor arrowCursor];
        _awaitingIDR = YES;
    }
    return self;
}

- (void)dealloc {
    if (_vtSession) {
        VTDecompressionSessionInvalidate(_vtSession);
        CFRelease(_vtSession);
        _vtSession = NULL;
    }
    if (_formatDesc) {
        CFRelease(_formatDesc);
        _formatDesc = NULL;
    }
    if (_latestPixelBuffer) {
        CVPixelBufferRelease(_latestPixelBuffer);
        _latestPixelBuffer = NULL;
    }
}

- (CALayer *)makeBackingLayer {
    return [CALayer layer];
}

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
    NSDictionary *destAttrs = @{
        (id)kCVPixelBufferPixelFormatTypeKey: @(kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange),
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

- (BOOL)acceptsFirstResponder {
    return YES;
}

- (BOOL)becomeFirstResponder {
    return YES;
}

- (BOOL)acceptsFirstMouse:(NSEvent *)event {
    return YES;
}

- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (self.trackingArea) {
        [self removeTrackingArea:self.trackingArea];
    }
    NSTrackingAreaOptions opts = NSTrackingMouseMoved | NSTrackingMouseEnteredAndExited | NSTrackingCursorUpdate | NSTrackingActiveAlways | NSTrackingInVisibleRect;
    self.trackingArea = [[NSTrackingArea alloc] initWithRect:self.bounds options:opts owner:self userInfo:nil];
    [self addTrackingArea:self.trackingArea];
}

- (void)mouseEntered:(NSEvent *)event {
    self.pointerInside = YES;
    [self.remoteCursor set];
}

- (void)mouseExited:(NSEvent *)event {
    self.pointerInside = NO;
    [[NSCursor arrowCursor] set];
}

- (void)cursorUpdate:(NSEvent *)event {
    self.pointerInside = YES;
    [self.remoteCursor set];
}

- (void)applyRemoteCursorShape:(NSString *)shape {
    self.remoteCursor = cursorForRemoteShape(shape);
    if (self.pointerInside && self.window) {
        NSPoint loc = [self.window mouseLocationOutsideOfEventStream];
        NSView *hit = [self.window.contentView hitTest:loc];
        if (hit == self) {
            [self.remoteCursor set];
        }
    }
}

- (NSPoint)normalizedPointForEvent:(NSEvent *)event {
    NSRect b = self.bounds;
    NSRect vr = b;
    if (self.videoWidth > 0 && self.videoHeight > 0 && b.size.width > 0 && b.size.height > 0) {
        double viewRatio = b.size.width / b.size.height;
        double vidRatio = (double)self.videoWidth / (double)self.videoHeight;
        if (viewRatio > vidRatio) {
            double w = b.size.height * vidRatio;
            vr = NSMakeRect(b.origin.x + (b.size.width - w) * 0.5, b.origin.y, w, b.size.height);
        } else {
            double h = b.size.width / vidRatio;
            vr = NSMakeRect(b.origin.x, b.origin.y + (b.size.height - h) * 0.5, b.size.width, h);
        }
    }
    NSPoint p = [self convertPoint:event.locationInWindow fromView:nil];
    double nx = vr.size.width > 0 ? (p.x - vr.origin.x) / vr.size.width : 0.5;
    double ny = vr.size.height > 0 ? 1.0 - (p.y - vr.origin.y) / vr.size.height : 0.5;
    if (nx < 0.0) nx = 0.0;
    if (nx > 1.0) nx = 1.0;
    if (ny < 0.0) ny = 0.0;
    if (ny > 1.0) ny = 1.0;
    return NSMakePoint(nx, ny);
}

- (void)mouseMoved:(NSEvent *)event {
    self.pointerInside = YES;
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseMove(pt.x, pt.y);
}

- (void)mouseDragged:(NSEvent *)event {
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseMove(pt.x, pt.y);
}

- (void)rightMouseDragged:(NSEvent *)event {
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseMove(pt.x, pt.y);
}

- (void)otherMouseDragged:(NSEvent *)event {
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseMove(pt.x, pt.y);
}

- (void)mouseDown:(NSEvent *)event {
    if (!NSApp.isActive) {
        [NSApp activateIgnoringOtherApps:YES];
    }
    [self.window makeKeyAndOrderFront:nil];
    [self.window makeFirstResponder:self];
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseButton(0, 1, pt.x, pt.y);
}

- (void)mouseUp:(NSEvent *)event {
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseButton(0, 0, pt.x, pt.y);
}

- (void)rightMouseDown:(NSEvent *)event {
    if (!NSApp.isActive) {
        [NSApp activateIgnoringOtherApps:YES];
    }
    [self.window makeKeyAndOrderFront:nil];
    [self.window makeFirstResponder:self];
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseButton(2, 1, pt.x, pt.y);
}

- (void)rightMouseUp:(NSEvent *)event {
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseButton(2, 0, pt.x, pt.y);
}

- (void)otherMouseDown:(NSEvent *)event {
    [self.window makeFirstResponder:self];
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseButton(1, 1, pt.x, pt.y);
}

- (void)otherMouseUp:(NSEvent *)event {
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseButton(1, 0, pt.x, pt.y);
}

- (void)scrollWheel:(NSEvent *)event {
    CGFloat dy = event.scrollingDeltaY;
    if (dy == 0) return;
    int delta = dy > 0 ? 120 : -120;
    if (event.hasPreciseScrollingDeltas) {
        delta = (int)(dy * 4.0);
        if (delta == 0) delta = dy > 0 ? 20 : -20;
    }
    xdeskViewerOnWheel(delta);
}

- (void)keyDown:(NSEvent *)event {
    if (event.isARepeat) return;
    uint16_t vk = macKeyCodeToWindowsVK(event.keyCode);
    if (vk > 0) xdeskViewerOnKey(vk, 1);
}

- (void)keyUp:(NSEvent *)event {
    uint16_t vk = macKeyCodeToWindowsVK(event.keyCode);
    if (vk > 0) xdeskViewerOnKey(vk, 0);
}

- (void)flagsChanged:(NSEvent *)event {
    NSEventModifierFlags flags = event.modifierFlags;
    NSEventModifierFlags diff = flags ^ self.lastFlags;
    self.lastFlags = flags;
    if (diff & NSEventModifierFlagShift) {
        xdeskViewerOnKey(0x10, (flags & NSEventModifierFlagShift) ? 1 : 0);
    }
    if (diff & NSEventModifierFlagControl) {
        xdeskViewerOnKey(0x11, (flags & NSEventModifierFlagControl) ? 1 : 0);
    }
    if (diff & NSEventModifierFlagOption) {
        xdeskViewerOnKey(0x12, (flags & NSEventModifierFlagOption) ? 1 : 0);
    }
    if (diff & NSEventModifierFlagCommand) {
        xdeskViewerOnKey(0x5B, (flags & NSEventModifierFlagCommand) ? 1 : 0);
    }
}

- (void)enqueueAnnexB:(NSData *)data isHEVC:(BOOL)isHEVC {
    dispatch_async(self.decodeQueue, ^{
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
                });
            }
        }

        if (formatUpdated || (self.formatDesc && !self.vtSession)) {
            [self rebuildVTSession];
        }
        if (!self.formatDesc || !self.vtSession || vcls.count == 0) return;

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
    });
}

@end

@interface XDeskViewerController : NSObject <NSWindowDelegate>
@property (nonatomic, strong) NSWindow *window;
@property (nonatomic, strong) XDeskVideoView *videoView;
@property (nonatomic, strong) XDeskHudBar *hudBar;
@property (nonatomic, strong) XDeskHudBar *collapsedPill;
@property (nonatomic, strong) NSMutableArray<NSButton *> *qualityButtons;
@property (nonatomic, strong) NSMutableArray<NSButton *> *fpsButtons;
@property (nonatomic, strong) XDeskPassthroughBox *hudPill;
@property (nonatomic, strong) NSTextField *hudLabel;
@property (nonatomic, strong) XDeskPassthroughBox *statusBanner;
@property (nonatomic, strong) NSTextField *statusLabel;
@property (nonatomic, copy) NSString *currentQuality;
@property (nonatomic, assign) int currentFPS;
@end

static void styleHudButton(NSButton *btn, BOOL active, BOOL danger) {
    btn.wantsLayer = YES;
    btn.bordered = NO;
    btn.layer.cornerRadius = 5.0;
    if (danger) {
        CGColorRef bg = CGColorCreateGenericRGB(0.65, 0.16, 0.18, 0.90);
        btn.layer.backgroundColor = bg;
        CGColorRelease(bg);
        btn.attributedTitle = [[NSAttributedString alloc] initWithString:btn.title attributes:@{
            NSForegroundColorAttributeName: [NSColor whiteColor],
            NSFontAttributeName: [NSFont systemFontOfSize:11.5 weight:NSFontWeightMedium],
        }];
    } else if (active) {
        CGColorRef bg = CGColorCreateGenericRGB(0.95, 0.96, 0.98, 0.95);
        btn.layer.backgroundColor = bg;
        CGColorRelease(bg);
        btn.attributedTitle = [[NSAttributedString alloc] initWithString:btn.title attributes:@{
            NSForegroundColorAttributeName: [NSColor colorWithRed:0.06 green:0.08 blue:0.12 alpha:1.0],
            NSFontAttributeName: [NSFont systemFontOfSize:11.5 weight:NSFontWeightSemibold],
        }];
    } else {
        CGColorRef bg = CGColorCreateGenericRGB(1.0, 1.0, 1.0, 0.08);
        btn.layer.backgroundColor = bg;
        CGColorRelease(bg);
        btn.attributedTitle = [[NSAttributedString alloc] initWithString:btn.title attributes:@{
            NSForegroundColorAttributeName: [NSColor colorWithWhite:0.90 alpha:1.0],
            NSFontAttributeName: [NSFont systemFontOfSize:11.5 weight:NSFontWeightMedium],
        }];
    }
}

@implementation XDeskViewerController
- (void)refreshHudSelections {
    NSArray<NSString *> *qualKeys = @[@"eco", @"balanced", @"original"];
    for (NSUInteger i = 0; i < self.qualityButtons.count && i < qualKeys.count; i++) {
        styleHudButton(self.qualityButtons[i], [self.currentQuality isEqualToString:qualKeys[i]], NO);
    }
    int fpsVals[3] = {60, 120, 144};
    for (NSUInteger i = 0; i < self.fpsButtons.count && i < 3; i++) {
        styleHudButton(self.fpsButtons[i], self.currentFPS == fpsVals[i], NO);
    }
}

- (void)windowWillClose:(NSNotification *)notification {
    xdeskViewerOnWindowClosed();
    [NSApp terminate:nil];
}
- (void)disconnectAndClose:(id)sender {
    xdeskViewerOnWindowClosed();
    [NSApp terminate:nil];
}
- (void)selectQualityOriginal:(id)sender {
    self.currentQuality = @"original";
    [self refreshHudSelections];
    xdeskViewerOnPrefs((char *)"original", self.currentFPS);
}
- (void)selectQualityBalanced:(id)sender {
    self.currentQuality = @"balanced";
    [self refreshHudSelections];
    xdeskViewerOnPrefs((char *)"balanced", self.currentFPS);
}
- (void)selectQualityEco:(id)sender {
    self.currentQuality = @"eco";
    [self refreshHudSelections];
    xdeskViewerOnPrefs((char *)"eco", self.currentFPS);
}
- (void)selectFPS60:(id)sender {
    self.currentFPS = 60;
    [self refreshHudSelections];
    xdeskViewerOnPrefs((char *)self.currentQuality.UTF8String, 60);
}
- (void)selectFPS120:(id)sender {
    self.currentFPS = 120;
    [self refreshHudSelections];
    xdeskViewerOnPrefs((char *)self.currentQuality.UTF8String, 120);
}
- (void)selectFPS144:(id)sender {
    self.currentFPS = 144;
    [self refreshHudSelections];
    xdeskViewerOnPrefs((char *)self.currentQuality.UTF8String, 144);
}
- (void)sendCtrlAltDel:(id)sender {
    xdeskViewerOnShortcut((char *)"Ctrl+Alt+Del");
}
- (void)toggleMetrics:(id)sender {
    self.hudPill.hidden = !self.hudPill.hidden;
}
- (void)toggleFullscreen:(id)sender {
    [self.window toggleFullScreen:nil];
}
- (void)collapseHud:(id)sender {
    self.hudBar.hidden = YES;
    self.collapsedPill.hidden = NO;
    [self.window makeFirstResponder:self.videoView];
}
- (void)expandHud:(id)sender {
    self.hudBar.hidden = NO;
    self.collapsedPill.hidden = YES;
    [self.window makeFirstResponder:self.videoView];
}
- (void)toggleHud:(id)sender {
    if (self.hudBar.hidden) [self expandHud:sender];
    else [self collapseHud:sender];
}
@end

static XDeskViewerController *gController = nil;

static NSTextField *makeHudTextField(NSString *text, CGFloat size, NSColor *color) {
    NSTextField *tf = [NSTextField labelWithString:text];
    tf.font = [NSFont monospacedSystemFontOfSize:size weight:NSFontWeightMedium];
    tf.textColor = color;
    tf.backgroundColor = [NSColor clearColor];
    tf.bordered = NO;
    tf.editable = NO;
    tf.selectable = NO;
    return tf;
}

static NSButton *makeHudBtn(NSString *title, NSRect frame, id target, SEL action, BOOL active, BOOL danger) {
    NSButton *btn = [[NSButton alloc] initWithFrame:frame];
    btn.title = title;
    btn.target = target;
    btn.action = action;
    btn.focusRingType = NSFocusRingTypeNone;
    styleHudButton(btn, active, danger);
    return btn;
}

static void applyXDeskAppIcon(void) {
    NSString *exeDir = [[NSBundle mainBundle].executablePath stringByDeletingLastPathComponent];
    NSArray<NSString *> *candidates = @[
        [exeDir stringByAppendingPathComponent:@"icon.icns"],
        [exeDir stringByAppendingPathComponent:@"../client/src-tauri/icons/icon.icns"],
        @"client/src-tauri/icons/icon.icns",
    ];
    for (NSString *path in candidates) {
        NSImage *img = [[NSImage alloc] initWithContentsOfFile:path];
        if (img) {
            [NSApp setApplicationIconImage:img];
            break;
        }
    }
}

void xdesk_viewer_run(const char *title) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        applyXDeskAppIcon();

        gController = [XDeskViewerController new];
        gController.currentQuality = @"original";
        gController.currentFPS = 60;
        gController.qualityButtons = [NSMutableArray array];
        gController.fpsButtons = [NSMutableArray array];

        NSMenu *menubar = [NSMenu new];
        NSMenuItem *appMenuItem = [NSMenuItem new];
        [menubar addItem:appMenuItem];
        NSMenu *appMenu = [NSMenu new];
        [[appMenu addItemWithTitle:@"断开并关闭串流窗口" action:@selector(disconnectAndClose:) keyEquivalent:@"q"] setTarget:gController];
        [appMenuItem setSubmenu:appMenu];

        NSMenuItem *qualItem = [NSMenuItem new];
        [menubar addItem:qualItem];
        NSMenu *qualMenu = [[NSMenu alloc] initWithTitle:@"画质"];
        [[qualMenu addItemWithTitle:@"原画 (35 Mbps)" action:@selector(selectQualityOriginal:) keyEquivalent:@""] setTarget:gController];
        [[qualMenu addItemWithTitle:@"均衡 (15 Mbps)" action:@selector(selectQualityBalanced:) keyEquivalent:@""] setTarget:gController];
        [[qualMenu addItemWithTitle:@"省流 (5 Mbps)" action:@selector(selectQualityEco:) keyEquivalent:@""] setTarget:gController];
        [qualItem setSubmenu:qualMenu];

        NSMenuItem *fpsItem = [NSMenuItem new];
        [menubar addItem:fpsItem];
        NSMenu *fpsMenu = [[NSMenu alloc] initWithTitle:@"帧率"];
        [[fpsMenu addItemWithTitle:@"60 FPS" action:@selector(selectFPS60:) keyEquivalent:@""] setTarget:gController];
        [[fpsMenu addItemWithTitle:@"120 FPS" action:@selector(selectFPS120:) keyEquivalent:@""] setTarget:gController];
        [[fpsMenu addItemWithTitle:@"144 FPS" action:@selector(selectFPS144:) keyEquivalent:@""] setTarget:gController];
        [fpsItem setSubmenu:fpsMenu];

        NSMenuItem *actItem = [NSMenuItem new];
        [menubar addItem:actItem];
        NSMenu *actMenu = [[NSMenu alloc] initWithTitle:@"操作"];
        [[actMenu addItemWithTitle:@"发送 Ctrl+Alt+Del" action:@selector(sendCtrlAltDel:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:@"切换全屏" action:@selector(toggleFullscreen:) keyEquivalent:@"f"] setTarget:gController];
        [[actMenu addItemWithTitle:@"显示/隐藏悬浮工具栏" action:@selector(toggleHud:) keyEquivalent:@"h"] setTarget:gController];
        [[actMenu addItemWithTitle:@"显示/隐藏性能指标" action:@selector(toggleMetrics:) keyEquivalent:@"o"] setTarget:gController];
        [actItem setSubmenu:actMenu];

        [NSApp setMainMenu:menubar];

        NSRect rect = NSMakeRect(0, 0, 1280, 800);
        NSWindowStyleMask mask = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable;
        NSWindow *win = [[NSWindow alloc] initWithContentRect:rect styleMask:mask backing:NSBackingStoreBuffered defer:NO];
        win.title = title ? [NSString stringWithUTF8String:title] : @"XDesk 原生串流";
        win.minSize = NSMakeSize(640, 400);
        win.collectionBehavior = NSWindowCollectionBehaviorFullScreenPrimary;
        win.acceptsMouseMovedEvents = YES;
        win.delegate = gController;
        [win center];
        gController.window = win;

        XDeskVideoView *videoView = [[XDeskVideoView alloc] initWithFrame:rect];
        videoView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
        gController.videoView = videoView;
        win.contentView = videoView;

        // UU-style top-center floating HUD bar (648 x 38)
        CGFloat hudW = 648.0;
        CGFloat hudH = 38.0;
        XDeskHudBar *hudBar = [[XDeskHudBar alloc] initWithFrame:NSMakeRect((rect.size.width - hudW) * 0.5, rect.size.height - hudH - 12.0, hudW, hudH)];
        hudBar.wantsLayer = YES;
        CGColorRef hudBg = CGColorCreateGenericRGB(0.06, 0.08, 0.12, 0.88);
        CGColorRef hudBorder = CGColorCreateGenericRGB(1.0, 1.0, 1.0, 0.14);
        hudBar.layer.backgroundColor = hudBg;
        hudBar.layer.borderColor = hudBorder;
        hudBar.layer.borderWidth = 1.0;
        hudBar.layer.cornerRadius = 10.0;
        CGColorRelease(hudBg);
        CGColorRelease(hudBorder);
        hudBar.autoresizingMask = NSViewMinXMargin | NSViewMaxXMargin | NSViewMinYMargin;

        NSView *dot = [[NSView alloc] initWithFrame:NSMakeRect(12, 15, 8, 8)];
        dot.wantsLayer = YES;
        CGColorRef dotColor = CGColorCreateGenericRGB(0.16, 0.78, 0.45, 1.0);
        dot.layer.backgroundColor = dotColor;
        CGColorRelease(dotColor);
        dot.layer.cornerRadius = 4.0;
        [hudBar addSubview:dot];

        NSString *shortName = title ? [NSString stringWithUTF8String:title] : @"XDesk";
        shortName = [shortName stringByReplacingOccurrencesOfString:@"XDesk — " withString:@""];
        shortName = [shortName stringByReplacingOccurrencesOfString:@" (原生硬解)" withString:@""];
        NSTextField *devLbl = makeHudTextField(shortName, 11.5, [NSColor whiteColor]);
        devLbl.lineBreakMode = NSLineBreakByTruncatingTail;
        devLbl.frame = NSMakeRect(24, 11, 88, 16);
        [hudBar addSubview:devLbl];

        NSButton *bEco = makeHudBtn(@"省流", NSMakeRect(118, 7, 42, 24), gController, @selector(selectQualityEco:), NO, NO);
        NSButton *bBal = makeHudBtn(@"均衡", NSMakeRect(164, 7, 42, 24), gController, @selector(selectQualityBalanced:), NO, NO);
        NSButton *bOrg = makeHudBtn(@"原画", NSMakeRect(210, 7, 42, 24), gController, @selector(selectQualityOriginal:), YES, NO);
        [gController.qualityButtons addObjectsFromArray:@[bEco, bBal, bOrg]];
        [hudBar addSubview:bEco];
        [hudBar addSubview:bBal];
        [hudBar addSubview:bOrg];

        NSButton *b60 = makeHudBtn(@"60", NSMakeRect(262, 7, 34, 24), gController, @selector(selectFPS60:), YES, NO);
        NSButton *b120 = makeHudBtn(@"120", NSMakeRect(300, 7, 38, 24), gController, @selector(selectFPS120:), NO, NO);
        NSButton *b144 = makeHudBtn(@"144", NSMakeRect(342, 7, 38, 24), gController, @selector(selectFPS144:), NO, NO);
        [gController.fpsButtons addObjectsFromArray:@[b60, b120, b144]];
        [hudBar addSubview:b60];
        [hudBar addSubview:b120];
        [hudBar addSubview:b144];

        NSButton *bCad = makeHudBtn(@"Ctrl+Alt+Del", NSMakeRect(390, 7, 86, 24), gController, @selector(sendCtrlAltDel:), NO, NO);
        NSButton *bFull = makeHudBtn(@"全屏", NSMakeRect(480, 7, 42, 24), gController, @selector(toggleFullscreen:), NO, NO);
        NSButton *bHide = makeHudBtn(@"收起", NSMakeRect(526, 7, 42, 24), gController, @selector(collapseHud:), NO, NO);
        NSButton *bDisc = makeHudBtn(@"断开", NSMakeRect(574, 7, 62, 24), gController, @selector(disconnectAndClose:), NO, YES);
        [hudBar addSubview:bCad];
        [hudBar addSubview:bFull];
        [hudBar addSubview:bHide];
        [hudBar addSubview:bDisc];

        [videoView addSubview:hudBar];
        gController.hudBar = hudBar;

        // Collapsed top-center pill
        CGFloat cpW = 92.0;
        CGFloat cpH = 24.0;
        XDeskHudBar *collapsedPill = [[XDeskHudBar alloc] initWithFrame:NSMakeRect((rect.size.width - cpW) * 0.5, rect.size.height - cpH - 8.0, cpW, cpH)];
        collapsedPill.wantsLayer = YES;
        CGColorRef cpBg = CGColorCreateGenericRGB(0.06, 0.08, 0.12, 0.78);
        CGColorRef cpBorder = CGColorCreateGenericRGB(1.0, 1.0, 1.0, 0.16);
        collapsedPill.layer.backgroundColor = cpBg;
        collapsedPill.layer.borderColor = cpBorder;
        collapsedPill.layer.borderWidth = 1.0;
        collapsedPill.layer.cornerRadius = 12.0;
        CGColorRelease(cpBg);
        CGColorRelease(cpBorder);
        collapsedPill.autoresizingMask = NSViewMinXMargin | NSViewMaxXMargin | NSViewMinYMargin;
        collapsedPill.hidden = YES;

        NSButton *bExp = makeHudBtn(@"▾ XDesk", NSMakeRect(4, 2, cpW - 8, 20), gController, @selector(expandHud:), NO, NO);
        [collapsedPill addSubview:bExp];
        [videoView addSubview:collapsedPill];
        gController.collapsedPill = collapsedPill;

        // Click-through bottom-left telemetry pill
        XDeskPassthroughBox *hudPill = [[XDeskPassthroughBox alloc] initWithFrame:NSMakeRect(16, 16, 360, 28)];
        hudPill.wantsLayer = YES;
        CGColorRef pillBg = CGColorCreateGenericRGB(0.06, 0.08, 0.12, 0.82);
        hudPill.layer.backgroundColor = pillBg;
        CGColorRelease(pillBg);
        hudPill.layer.cornerRadius = 14.0;
        hudPill.autoresizingMask = NSViewMaxXMargin | NSViewMaxYMargin;

        NSTextField *hudLabel = makeHudTextField(@"原生硬解 · 连接中...", 11.5, [NSColor colorWithWhite:0.94 alpha:1.0]);
        hudLabel.frame = NSMakeRect(12, 6, 336, 16);
        [hudPill addSubview:hudLabel];
        [videoView addSubview:hudPill];
        gController.hudPill = hudPill;
        gController.hudLabel = hudLabel;

        // Click-through centered status banner (hidden once frames arrive)
        XDeskPassthroughBox *banner = [[XDeskPassthroughBox alloc] initWithFrame:NSMakeRect(390, 380, 500, 38)];
        banner.wantsLayer = YES;
        CGColorRef banBg = CGColorCreateGenericRGB(0.08, 0.10, 0.15, 0.90);
        banner.layer.backgroundColor = banBg;
        CGColorRelease(banBg);
        banner.layer.cornerRadius = 10.0;
        banner.autoresizingMask = NSViewMinXMargin | NSViewMaxXMargin | NSViewMinYMargin | NSViewMaxYMargin;

        NSTextField *stLabel = makeHudTextField(@"正在建立原生硬解通道...", 13.0, [NSColor whiteColor]);
        stLabel.alignment = NSTextAlignmentCenter;
        stLabel.frame = NSMakeRect(12, 9, 476, 20);
        [banner addSubview:stLabel];
        [videoView addSubview:banner];
        gController.statusBanner = banner;
        gController.statusLabel = stLabel;

        [win makeFirstResponder:videoView];
        [win makeKeyAndOrderFront:nil];
        [NSApp activateIgnoringOtherApps:YES];
        [NSApp run];
    }
}

void xdesk_viewer_enqueue_frame(const uint8_t *data, int len, int is_hevc) {
    if (!gController || !gController.videoView || !data || len <= 0) return;
    NSData *copied = [NSData dataWithBytes:data length:(NSUInteger)len];
    [gController.videoView enqueueAnnexB:copied isHEVC:(is_hevc != 0)];
}

void xdesk_viewer_set_status(const char *status_text, const char *stats_text) {
    NSString *stStr = status_text ? [NSString stringWithUTF8String:status_text] : nil;
    NSString *hdStr = stats_text ? [NSString stringWithUTF8String:stats_text] : nil;
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!gController) return;
        if (stStr != nil) {
            if (stStr.length == 0) {
                gController.statusBanner.hidden = YES;
            } else {
                gController.statusLabel.stringValue = stStr;
                gController.statusBanner.hidden = NO;
            }
        }
        if (hdStr != nil && hdStr.length > 0) {
            gController.hudLabel.stringValue = hdStr;
            NSSize fit = [gController.hudLabel sizeThatFits:NSMakeSize(720, 20)];
            CGFloat pw = fit.width + 26;
            gController.hudPill.frame = NSMakeRect(16, 16, pw, 28);
            gController.hudLabel.frame = NSMakeRect(13, 6, fit.width + 4, 16);
        }
    });
}

void xdesk_viewer_set_cursor_shape(const char *shape) {
    NSString *s = shape ? [NSString stringWithUTF8String:shape] : @"default";
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gController && gController.videoView) {
            [gController.videoView applyRemoteCursorShape:s];
        }
    });
}

void xdesk_viewer_stop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp terminate:nil];
    });
}

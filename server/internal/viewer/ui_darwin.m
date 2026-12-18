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

@interface XDeskTitleBar : NSView
@property (nonatomic, strong) NSTrackingArea *barTrackingArea;
@property (nonatomic, copy) void (^onAppearanceChange)(void);
@end

@implementation XDeskTitleBar
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (self.barTrackingArea) {
        [self removeTrackingArea:self.barTrackingArea];
    }
    NSTrackingAreaOptions opts = NSTrackingCursorUpdate | NSTrackingActiveAlways | NSTrackingInVisibleRect;
    self.barTrackingArea = [[NSTrackingArea alloc] initWithRect:self.bounds options:opts owner:self userInfo:nil];
    [self addTrackingArea:self.barTrackingArea];
}
- (void)resetCursorRects {
    [self addCursorRect:self.bounds cursor:[NSCursor arrowCursor]];
}
- (void)cursorUpdate:(NSEvent *)event {
    [[NSCursor arrowCursor] set];
}
- (void)viewDidChangeEffectiveAppearance {
    [super viewDidChangeEffectiveAppearance];
    if (self.onAppearanceChange) {
        self.onAppearanceChange();
    }
}
- (void)mouseDown:(NSEvent *)event {
    if (event.clickCount == 2) {
        [self.window zoom:nil];
        return;
    }
    [self.window performWindowDragWithEvent:event];
}
- (void)mouseMoved:(NSEvent *)event {}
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
@property (nonatomic, strong) CALayer *videoLayer;
@property (nonatomic, assign) int videoRotation;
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
@property (nonatomic, assign) BOOL cursorLocked;
@property (nonatomic, assign) BOOL cursorHidden;
@property (nonatomic, assign) NSInteger mouseMode;
@property (nonatomic, assign) BOOL remoteWantsLock;
- (void)enqueueAnnexB:(NSData *)data isHEVC:(BOOL)isHEVC;
- (void)applyRemoteCursorShape:(NSString *)shape;
- (void)setCursorLockState:(BOOL)locked;
- (void)applyMouseMode:(NSInteger)mode;
- (void)applyVideoRotation:(int)degrees;
- (void)updateVideoLayerLayout;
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
        view.videoLayer.contents = (__bridge id)surface;
        [CATransaction commit];
        if (view.latestPixelBuffer) {
            CVPixelBufferRelease(view.latestPixelBuffer);
        }
        view.latestPixelBuffer = imageBuffer;
        xdeskViewerPresented();
    });
}

@implementation XDeskVideoView

- (instancetype)initWithFrame:(NSRect)frameRect {
    self = [super initWithFrame:frameRect];
    if (self) {
        self.wantsLayer = YES;
        self.layerContentsRedrawPolicy = NSViewLayerContentsRedrawDuringViewResize;
        CALayer *layer = self.layer;
        CGColorRef bg = CGColorCreateGenericRGB(0.027, 0.035, 0.055, 1.0);
        layer.backgroundColor = bg;
        CGColorRelease(bg);

        CALayer *vLayer = [CALayer layer];
        vLayer.contentsGravity = kCAGravityResize;
        vLayer.magnificationFilter = kCAFilterLinear;
        vLayer.minificationFilter = kCAFilterLinear;
        [layer insertSublayer:vLayer atIndex:0];
        _videoLayer = vLayer;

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
    if (!self.cursorLocked && self.pointerInside && self.window) {
        NSPoint loc = [self.window mouseLocationOutsideOfEventStream];
        NSView *hit = [self.window.contentView hitTest:loc];
        if (hit == self) {
            [self.remoteCursor set];
        }
    }
}

- (void)setCursorLockState:(BOOL)locked {
    BOOL canLock = locked && self.window && self.window.isKeyWindow && NSApp.isActive;
    if (canLock) {
        BOOL changed = !self.cursorLocked;
        if (changed) {
            self.cursorLocked = YES;
            CGAssociateMouseAndMouseCursorPosition(false);
        }
        if (!self.cursorHidden) {
            [NSCursor hide];
            self.cursorHidden = YES;
        }

    } else {
        BOOL changed = self.cursorLocked;
        if (changed) {
            self.cursorLocked = NO;
            CGAssociateMouseAndMouseCursorPosition(true);
        }
        if (self.cursorHidden) {
            [NSCursor unhide];
            self.cursorHidden = NO;
        }
        if (self.pointerInside && self.window) {
            [self.remoteCursor set];
        }

    }
}

- (void)applyMouseMode:(NSInteger)mode {
    self.mouseMode = mode;
    if (mode == 2) {
        [self setCursorLockState:NO];
    } else if (mode == 1) {
        [self setCursorLockState:YES];
    } else {
        [self setCursorLockState:self.remoteWantsLock];
    }
}

- (void)layout {
    [super layout];
    [self updateVideoLayerLayout];
}

- (void)applyVideoRotation:(int)degrees {
    int norm = ((degrees % 360) + 360) % 360;
    if (norm != 90 && norm != 180 && norm != 270) {
        norm = 0;
    }
    self.videoRotation = norm;
    [self updateVideoLayerLayout];
}

- (void)updateVideoLayerLayout {
    NSRect b = self.bounds;
    if (b.size.width <= 0 || b.size.height <= 0 || !self.videoLayer) return;
    BOOL swap = (self.videoRotation == 90 || self.videoRotation == 270);
    double dispW = swap ? (double)self.videoHeight : (double)self.videoWidth;
    double dispH = swap ? (double)self.videoWidth : (double)self.videoHeight;
    NSRect vr = b;
    if (dispW > 0 && dispH > 0) {
        double viewRatio = b.size.width / b.size.height;
        double vidRatio = dispW / dispH;
        if (viewRatio > vidRatio) {
            double w = b.size.height * vidRatio;
            vr = NSMakeRect(b.origin.x + (b.size.width - w) * 0.5, b.origin.y, w, b.size.height);
        } else {
            double h = b.size.width / vidRatio;
            vr = NSMakeRect(b.origin.x, b.origin.y + (b.size.height - h) * 0.5, b.size.width, h);
        }
    }
    [CATransaction begin];
    [CATransaction setDisableActions:YES];
    self.videoLayer.position = CGPointMake(NSMidX(vr), NSMidY(vr));
    self.videoLayer.bounds = swap ? CGRectMake(0, 0, vr.size.height, vr.size.width) : CGRectMake(0, 0, vr.size.width, vr.size.height);
    CGFloat rad = -(CGFloat)self.videoRotation * (M_PI / 180.0);
    self.videoLayer.transform = CATransform3DMakeRotation(rad, 0, 0, 1);
    [CATransaction commit];
}

- (NSPoint)normalizedPointForEvent:(NSEvent *)event {
    NSRect b = self.bounds;
    NSRect vr = b;
    BOOL swap = (self.videoRotation == 90 || self.videoRotation == 270);
    double dispW = swap ? (double)self.videoHeight : (double)self.videoWidth;
    double dispH = swap ? (double)self.videoWidth : (double)self.videoHeight;
    if (dispW > 0 && dispH > 0 && b.size.width > 0 && b.size.height > 0) {
        double viewRatio = b.size.width / b.size.height;
        double vidRatio = dispW / dispH;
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

- (void)dispatchMoveEvent:(NSEvent *)event {
    if (self.cursorLocked) {
        int dx = (int)llround(event.deltaX);
        int dy = (int)llround(event.deltaY);
        if (dx != 0 || dy != 0) {
            xdeskViewerOnMouseRel(dx, dy);
        }
        return;
    }
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseMove(pt.x, pt.y);
}

- (void)dispatchButton:(int)btn down:(int)down event:(NSEvent *)event {
    if (self.cursorLocked) {
        xdeskViewerOnMouseButtonRel(btn, down);
        return;
    }
    NSPoint pt = [self normalizedPointForEvent:event];
    xdeskViewerOnMouseButton(btn, down, pt.x, pt.y);
}

- (void)mouseMoved:(NSEvent *)event {
    self.pointerInside = YES;
    [self dispatchMoveEvent:event];
}

- (void)mouseDragged:(NSEvent *)event {
    [self dispatchMoveEvent:event];
}

- (void)rightMouseDragged:(NSEvent *)event {
    [self dispatchMoveEvent:event];
}

- (void)otherMouseDragged:(NSEvent *)event {
    [self dispatchMoveEvent:event];
}

- (void)mouseDown:(NSEvent *)event {
    if (!NSApp.isActive) {
        [NSApp activateIgnoringOtherApps:YES];
    }
    [self.window makeKeyAndOrderFront:nil];
    [self.window makeFirstResponder:self];
    [self dispatchButton:0 down:1 event:event];
}

- (void)mouseUp:(NSEvent *)event {
    [self dispatchButton:0 down:0 event:event];
}

- (void)rightMouseDown:(NSEvent *)event {
    if (!NSApp.isActive) {
        [NSApp activateIgnoringOtherApps:YES];
    }
    [self.window makeKeyAndOrderFront:nil];
    [self.window makeFirstResponder:self];
    [self dispatchButton:2 down:1 event:event];
}

- (void)rightMouseUp:(NSEvent *)event {
    [self dispatchButton:2 down:0 event:event];
}

- (void)otherMouseDown:(NSEvent *)event {
    [self.window makeFirstResponder:self];
    int btn = (event.buttonNumber == 3) ? 3 : (event.buttonNumber == 4 ? 4 : 1);
    [self dispatchButton:btn down:1 event:event];
}

- (void)otherMouseUp:(NSEvent *)event {
    int btn = (event.buttonNumber == 3) ? 3 : (event.buttonNumber == 4 ? 4 : 1);
    [self dispatchButton:btn down:0 event:event];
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

static BOOL clipboardEnabled;
static NSInteger lastSyncedChangeCount = -1;
static BOOL sendPasteboardTextForce(BOOL force) {
    if (!clipboardEnabled) return NO;
    NSPasteboard *pb = NSPasteboard.generalPasteboard;
    NSInteger cnt = pb.changeCount;
    if (!force && cnt == lastSyncedChangeCount) return NO;
    NSString *text = [pb stringForType:NSPasteboardTypeString];
    if (!text.length) return NO;
    if (xdeskViewerOnClipboard((char *)text.UTF8String)) {
        lastSyncedChangeCount = cnt;
        return YES;
    }
    return NO;
}
static BOOL sendPasteboardText(void) {
    return sendPasteboardTextForce(YES);
}

- (void)keyDown:(NSEvent *)event {
    if (event.isARepeat) return;
    NSEventModifierFlags flags = event.modifierFlags;
    if (event.keyCode == kVK_ANSI_L && (flags & NSEventModifierFlagControl) && (flags & NSEventModifierFlagOption)) {
        [self setCursorLockState:!self.cursorLocked];
        return;
    }
    if (event.keyCode == kVK_ANSI_V && ((flags & NSEventModifierFlagControl) || (flags & NSEventModifierFlagCommand))) {
        sendPasteboardTextForce(NO);
    }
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
                    [self updateVideoLayerLayout];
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
@property (nonatomic, strong) XDeskTitleBar *titleBar;
@property (nonatomic, strong) NSView *titleSeparator;
@property (nonatomic, strong) NSView *leftGroup;
@property (nonatomic, strong) NSView *rightGroup;
@property (nonatomic, strong) NSTextField *devLabel;
@property (nonatomic, strong) NSView *tabPill;
@property (nonatomic, strong) NSTextField *tabLabel;
@property (nonatomic, strong) NSView *hudPill;
@property (nonatomic, strong) NSView *statusDot;
@property (nonatomic, strong) NSTextField *hudLabel;
@property (nonatomic, strong) NSTextField *hudChevron;
@property (nonatomic, strong) NSView *qualityTrack;
@property (nonatomic, strong) NSView *fpsTrack;
@property (nonatomic, strong) NSMutableArray<NSButton *> *qualityButtons;
@property (nonatomic, strong) NSMutableArray<NSButton *> *fpsButtons;
@property (nonatomic, strong) NSButton *soundButton;
@property (nonatomic, strong) NSMutableArray<NSButton *> *actionButtons;
@property (nonatomic, strong) NSButton *disconnectButton;
@property (nonatomic, strong) XDeskPassthroughBox *statusBanner;
@property (nonatomic, strong) NSTextField *statusLabel;
@property (nonatomic, copy) NSString *currentQuality;
@property (nonatomic, assign) int currentFPS;
@property (nonatomic, copy) NSString *currentTransportMode;
@property (nonatomic, strong) NSMenu *transportMenu;
@end

static BOOL isDarkAppearance(void) {
    if (@available(macOS 10.14, *)) {
        NSAppearanceName best = [[NSApp effectiveAppearance] bestMatchFromAppearancesWithNames:@[
            NSAppearanceNameAqua,
            NSAppearanceNameDarkAqua,
        ]];
        return [best isEqualToString:NSAppearanceNameDarkAqua];
    }
    return NO;
}

static void styleSegmentButton(NSButton *btn, BOOL active, BOOL dark) {
    btn.wantsLayer = YES;
    btn.bordered = NO;
    btn.layer.cornerRadius = 4.5;
    NSColor *fg = nil;
    if (active) {
        CGColorRef bg = dark
            ? CGColorCreateGenericRGB(0.980, 0.980, 0.980, 1.0)  // #FAFAFA
            : CGColorCreateGenericRGB(0.094, 0.094, 0.106, 1.0); // #18181B
        btn.layer.backgroundColor = bg;
        CGColorRelease(bg);
        fg = dark
            ? [NSColor colorWithSRGBRed:0.035 green:0.035 blue:0.043 alpha:1.0]
            : [NSColor whiteColor];
    } else {
        btn.layer.backgroundColor = [NSColor clearColor].CGColor;
        fg = dark
            ? [NSColor colorWithSRGBRed:0.631 green:0.631 blue:0.667 alpha:1.0]  // #A1A1AA
            : [NSColor colorWithSRGBRed:0.322 green:0.322 blue:0.357 alpha:1.0]; // #52525B
    }
    btn.attributedTitle = [[NSAttributedString alloc] initWithString:btn.title attributes:@{
        NSForegroundColorAttributeName: fg,
        NSFontAttributeName: [NSFont systemFontOfSize:11.0 weight:(active ? NSFontWeightSemibold : NSFontWeightMedium)],
    }];
}

static void styleActionButton(NSButton *btn, BOOL danger, BOOL dark) {
    btn.wantsLayer = YES;
    btn.bordered = NO;
    btn.layer.cornerRadius = 5.5;
    btn.layer.borderWidth = 1.0;
    NSColor *fg = nil;
    if (danger) {
        CGColorRef bg = dark
            ? CGColorCreateGenericRGB(0.863, 0.149, 0.149, 0.20)
            : CGColorCreateGenericRGB(0.996, 0.949, 0.949, 1.0); // #FEF2F2
        CGColorRef bd = dark
            ? CGColorCreateGenericRGB(0.973, 0.443, 0.443, 0.30)
            : CGColorCreateGenericRGB(0.996, 0.792, 0.792, 1.0); // #FECACA
        btn.layer.backgroundColor = bg;
        btn.layer.borderColor = bd;
        CGColorRelease(bg);
        CGColorRelease(bd);
        fg = dark
            ? [NSColor colorWithSRGBRed:0.988 green:0.647 blue:0.647 alpha:1.0]  // #FCA5A5
            : [NSColor colorWithSRGBRed:0.863 green:0.149 blue:0.149 alpha:1.0]; // #DC2626
    } else {
        CGColorRef bg = dark
            ? CGColorCreateGenericRGB(1.0, 1.0, 1.0, 0.08)
            : CGColorCreateGenericRGB(1.0, 1.0, 1.0, 1.0);
        CGColorRef bd = dark
            ? CGColorCreateGenericRGB(1.0, 1.0, 1.0, 0.12)
            : CGColorCreateGenericRGB(0.894, 0.894, 0.906, 1.0); // #E4E4E7
        btn.layer.backgroundColor = bg;
        btn.layer.borderColor = bd;
        CGColorRelease(bg);
        CGColorRelease(bd);
        fg = dark
            ? [NSColor colorWithSRGBRed:0.894 green:0.894 blue:0.906 alpha:1.0]  // #E4E4E7
            : [NSColor colorWithSRGBRed:0.153 green:0.153 blue:0.165 alpha:1.0]; // #27272A
    }
    btn.attributedTitle = [[NSAttributedString alloc] initWithString:btn.title attributes:@{
        NSForegroundColorAttributeName: fg,
        NSFontAttributeName: [NSFont systemFontOfSize:11.0 weight:NSFontWeightMedium],
    }];
}

static void styleToggleButton(NSButton *btn, BOOL active, BOOL dark) {
    if (!active) {
        styleActionButton(btn, NO, dark);
        return;
    }
    btn.wantsLayer = YES;
    btn.bordered = NO;
    btn.layer.cornerRadius = 5.5;
    btn.layer.borderWidth = 1.0;
    CGColorRef bg = dark
        ? CGColorCreateGenericRGB(0.063, 0.725, 0.506, 0.16) // emerald #10B981 / 16%
        : CGColorCreateGenericRGB(0.925, 0.992, 0.961, 1.0); // #ECFDF5
    CGColorRef bd = dark
        ? CGColorCreateGenericRGB(0.063, 0.725, 0.506, 0.35)
        : CGColorCreateGenericRGB(0.655, 0.953, 0.816, 1.0); // #A7F3D0
    btn.layer.backgroundColor = bg;
    btn.layer.borderColor = bd;
    CGColorRelease(bg);
    CGColorRelease(bd);
    NSColor *fg = dark
        ? [NSColor colorWithSRGBRed:0.063 green:0.725 blue:0.506 alpha:1.0]  // #10B981
        : [NSColor colorWithSRGBRed:0.016 green:0.471 blue:0.341 alpha:1.0]; // #047857
    btn.attributedTitle = [[NSAttributedString alloc] initWithString:btn.title attributes:@{
        NSForegroundColorAttributeName: fg,
        NSFontAttributeName: [NSFont systemFontOfSize:11.0 weight:NSFontWeightSemibold],
    }];
}

@implementation XDeskViewerController
- (void)applyTitleBarTheme {
    BOOL dark = isDarkAppearance();
    if (self.titleBar) {
        CGColorRef barBg = dark
            ? CGColorCreateGenericRGB(0.094, 0.094, 0.106, 1.0) // #18181B
            : CGColorCreateGenericRGB(0.957, 0.957, 0.961, 1.0); // #F4F4F5
        self.titleBar.layer.backgroundColor = barBg;
        CGColorRelease(barBg);
    }
    if (self.titleSeparator) {
        CGColorRef sep = dark
            ? CGColorCreateGenericRGB(1.0, 1.0, 1.0, 0.10)
            : CGColorCreateGenericRGB(0.894, 0.894, 0.906, 1.0); // #E4E4E7
        self.titleSeparator.layer.backgroundColor = sep;
        CGColorRelease(sep);
    }
    if (self.devLabel) {
        self.devLabel.textColor = dark
            ? [NSColor colorWithSRGBRed:0.980 green:0.980 blue:0.980 alpha:1.0]
            : [NSColor colorWithSRGBRed:0.094 green:0.094 blue:0.106 alpha:1.0];
    }
    if (self.tabPill) {
        CGColorRef tabBg = dark
            ? CGColorCreateGenericRGB(0.153, 0.153, 0.165, 1.0) // #27272A
            : CGColorCreateGenericRGB(1.0, 1.0, 1.0, 1.0);
        CGColorRef tabBd = dark
            ? CGColorCreateGenericRGB(1.0, 1.0, 1.0, 0.12)
            : CGColorCreateGenericRGB(0.894, 0.894, 0.906, 1.0);
        self.tabPill.layer.backgroundColor = tabBg;
        self.tabPill.layer.borderColor = tabBd;
        CGColorRelease(tabBg);
        CGColorRelease(tabBd);
    }
    if (self.tabLabel) {
        self.tabLabel.textColor = dark
            ? [NSColor colorWithSRGBRed:0.980 green:0.980 blue:0.980 alpha:1.0]
            : [NSColor colorWithSRGBRed:0.094 green:0.094 blue:0.106 alpha:1.0];
    }
    if (self.hudPill) {
        CGColorRef pillBg = dark
            ? CGColorCreateGenericRGB(0.153, 0.153, 0.165, 1.0) // #27272A
            : CGColorCreateGenericRGB(1.0, 1.0, 1.0, 1.0);
        CGColorRef pillBd = dark
            ? CGColorCreateGenericRGB(1.0, 1.0, 1.0, 0.12)
            : CGColorCreateGenericRGB(0.894, 0.894, 0.906, 1.0);
        self.hudPill.layer.backgroundColor = pillBg;
        self.hudPill.layer.borderColor = pillBd;
        CGColorRelease(pillBg);
        CGColorRelease(pillBd);
    }
    if (self.hudLabel) {
        self.hudLabel.textColor = dark
            ? [NSColor colorWithSRGBRed:0.894 green:0.894 blue:0.906 alpha:1.0]
            : [NSColor colorWithSRGBRed:0.153 green:0.153 blue:0.165 alpha:1.0];
    }
    if (self.hudChevron) {
        self.hudChevron.textColor = dark
            ? [NSColor colorWithSRGBRed:0.631 green:0.631 blue:0.667 alpha:1.0]
            : [NSColor colorWithSRGBRed:0.443 green:0.443 blue:0.478 alpha:1.0];
    }
    CGColorRef trackBg = dark
        ? CGColorCreateGenericRGB(1.0, 1.0, 1.0, 0.08)
        : CGColorCreateGenericRGB(0.894, 0.894, 0.906, 1.0); // #E4E4E7
    if (self.qualityTrack) self.qualityTrack.layer.backgroundColor = trackBg;
    if (self.fpsTrack) self.fpsTrack.layer.backgroundColor = trackBg;
    CGColorRelease(trackBg);

    [self refreshHudSelections];
    for (NSButton *btn in self.actionButtons) {
        styleActionButton(btn, NO, dark);
    }
    if (self.soundButton) {
        styleToggleButton(self.soundButton, self.soundButton.tag != 0, dark);
    }
    if (self.disconnectButton) {
        styleActionButton(self.disconnectButton, YES, dark);
    }
}

- (void)refreshHudSelections {
    BOOL dark = isDarkAppearance();
    NSArray<NSString *> *qualKeys = @[@"eco", @"balanced", @"original"];
    for (NSUInteger i = 0; i < self.qualityButtons.count && i < qualKeys.count; i++) {
        styleSegmentButton(self.qualityButtons[i], [self.currentQuality isEqualToString:qualKeys[i]], dark);
    }
    int fpsVals[3] = {60, 120, 144};
    for (NSUInteger i = 0; i < self.fpsButtons.count && i < 3; i++) {
        styleSegmentButton(self.fpsButtons[i], self.currentFPS == fpsVals[i], dark);
    }
}

- (void)layoutHudPill {
    if (!self.hudPill || !self.hudLabel || !self.leftGroup) return;
    CGFloat pillX = self.hudPill.frame.origin.x;
    CGFloat maxW = MAX(96.0, self.leftGroup.bounds.size.width - pillX);
    NSSize fit = [self.hudLabel sizeThatFits:NSMakeSize(MAX(40.0, maxW - 41.0), 16.0)];
    CGFloat pillW = MIN(maxW, MAX(96.0, ceil(fit.width) + 42.0));
    self.hudPill.frame = NSMakeRect(pillX, 7.0, pillW, 26.0);
    self.hudLabel.frame = NSMakeRect(21.0, 5.0, MAX(40.0, pillW - 41.0), 16.0);
    if (self.hudChevron) {
        self.hudChevron.frame = NSMakeRect(pillW - 18.0, 5.0, 12.0, 16.0);
    }
}

- (void)windowDidResize:(NSNotification *)notification {
    [self layoutHudPill];
}

- (void)windowWillEnterFullScreen:(NSNotification *)notification {
    NSRect f = self.leftGroup.frame;
    f.origin.x = 16.0;
    self.leftGroup.frame = f;
    [self layoutHudPill];
}

- (void)windowWillExitFullScreen:(NSNotification *)notification {
    NSRect f = self.leftGroup.frame;
    f.origin.x = 78.0;
    self.leftGroup.frame = f;
    [self layoutHudPill];
}

- (void)windowDidBecomeKey:(NSNotification *)notification {
    sendPasteboardTextForce(NO);
}

- (void)windowDidResignKey:(NSNotification *)notification {
    [self.videoView setCursorLockState:NO];
    if (self.videoView && self.videoView.lastFlags != 0) {
        NSEventModifierFlags flags = self.videoView.lastFlags;
        self.videoView.lastFlags = 0;
        if (flags & NSEventModifierFlagShift) xdeskViewerOnKey(0x10, 0);
        if (flags & NSEventModifierFlagControl) xdeskViewerOnKey(0x11, 0);
        if (flags & NSEventModifierFlagOption) xdeskViewerOnKey(0x12, 0);
        if (flags & NSEventModifierFlagCommand) xdeskViewerOnKey(0x5B, 0);
    }
}
- (void)windowDidMiniaturize:(NSNotification *)notification {
    [self.videoView setCursorLockState:NO];
    xdeskViewerHidden(1);
}
- (void)windowDidDeminiaturize:(NSNotification *)notification {
    xdeskViewerHidden(0);
}
- (void)windowWillClose:(NSNotification *)notification {
    [self.videoView setCursorLockState:NO];
    xdeskViewerOnWindowClosed();
    [NSApp terminate:nil];
}
- (void)disconnectAndClose:(id)sender {
    [self.videoView setCursorLockState:NO];
    xdeskViewerOnWindowClosed();
    [NSApp terminate:nil];
}
- (void)requestQuality:(const char *)quality fps:(int)fps {
    // Keep the previous confirmed selection until the host reports the new one.
    xdeskViewerOnPrefs((char *)quality, fps);
    [self.window makeFirstResponder:self.videoView];
}
- (void)selectQualityOriginal:(id)sender { [self requestQuality:"original" fps:0]; }
- (void)selectQualityBalanced:(id)sender { [self requestQuality:"balanced" fps:0]; }
- (void)selectQualityEco:(id)sender { [self requestQuality:"eco" fps:0]; }
- (void)selectFPS60:(id)sender { [self requestQuality:"" fps:60]; }
- (void)selectFPS120:(id)sender { [self requestQuality:"" fps:120]; }
- (void)selectFPS144:(id)sender { [self requestQuality:"" fps:144]; }
- (void)nextDisplay:(id)sender {
    xdeskViewerNextDisplay();
    [self.window makeFirstResponder:self.videoView];
}
- (void)toggleAudio:(NSButton *)button {
    button.tag = !button.tag;
    button.toolTip = button.tag ? @"已开启，等待远端音频" : @"点击开启远端声音";
    [self applyTitleBarTheme];
    xdeskViewerOnAudio((int)button.tag);
}
- (void)syncClipboard:(id)sender {
    NSButton *button = sender;
    button.title = !clipboardEnabled ? @"已关闭" : (sendPasteboardText() ? @"已发送" : @"无文本");
    [self applyTitleBarTheme];
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 1500 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
        button.title = @"剪贴板";
        [self applyTitleBarTheme];
    });
}

- (void)sendCtrlAltDel:(id)sender {
    xdeskViewerOnShortcut((char *)"Ctrl+Alt+Del");
    [self.window makeFirstResponder:self.videoView];
}
- (void)sendCtrlShiftEsc:(id)sender {
    xdeskViewerOnShortcut((char *)"Ctrl+Shift+Esc");
    [self.window makeFirstResponder:self.videoView];
}
- (void)sendWinD:(id)sender {
    xdeskViewerOnShortcut((char *)"Win+D");
    [self.window makeFirstResponder:self.videoView];
}
- (void)sendAltTab:(id)sender {
    xdeskViewerOnShortcut((char *)"Alt+Tab");
    [self.window makeFirstResponder:self.videoView];
}
- (void)toggleCursorLock:(id)sender {
    if (self.videoView) {
        [self.videoView setCursorLockState:!self.videoView.cursorLocked];
    }
    [self.window makeFirstResponder:self.videoView];
}
- (void)selectMouseMode:(NSMenuItem *)sender {
    NSInteger mode = sender.tag;
    if (self.videoView) {
        [self.videoView applyMouseMode:mode];
    }
    NSMenu *menu = sender.menu;
    if (menu) {
        for (NSMenuItem *item in menu.itemArray) {
            item.state = (item.tag == mode) ? NSControlStateValueOn : NSControlStateValueOff;
        }
    }
    [self.window makeFirstResponder:self.videoView];
}
- (void)refreshTransportMenuStates {
    NSString *cur = self.currentTransportMode ?: @"auto";
    NSArray<NSString *> *keys = @[@"auto", @"turn", @"ws-relay"];
    for (NSMenuItem *item in self.transportMenu.itemArray) {
        if (item.tag >= 0 && item.tag < (NSInteger)keys.count) {
            item.state = [cur isEqualToString:keys[item.tag]] ? NSControlStateValueOn : NSControlStateValueOff;
        }
    }
}
- (void)selectTransportMode:(NSMenuItem *)sender {
    NSArray<NSString *> *keys = @[@"auto", @"turn", @"ws-relay"];
    if (sender.tag < 0 || sender.tag >= (NSInteger)keys.count) return;
    NSString *mode = keys[sender.tag];
    self.currentTransportMode = mode;
    [self refreshTransportMenuStates];
    xdeskViewerOnTransportMode((char *)mode.UTF8String);
    [self.window makeFirstResponder:self.videoView];
}
- (void)showTransportMenu:(id)sender {
    NSView *anchor = self.hudPill ?: self.hudLabel;
    if (!self.transportMenu || !anchor) return;
    [self refreshTransportMenuStates];
    [self.transportMenu popUpMenuPositioningItem:nil atLocation:NSMakePoint(0, -4) inView:anchor];
}
- (void)toggleMetrics:(id)sender {
    BOOL hide = !self.hudPill.hidden;
    self.hudPill.hidden = hide;
}
- (void)toggleFullscreen:(id)sender {
    [self.window toggleFullScreen:nil];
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

static NSButton *makeChromeBtn(NSString *title, NSRect frame, id target, SEL action) {
    NSButton *btn = [[NSButton alloc] initWithFrame:frame];
    btn.title = title;
    btn.target = target;
    btn.action = action;
    btn.focusRingType = NSFocusRingTypeNone;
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

void xdesk_viewer_set_clipboard(const char *text) {
    NSString *value = [NSString stringWithUTF8String:text];
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!clipboardEnabled || !gController.window.isKeyWindow || !value.length) return;
        NSPasteboard *board = NSPasteboard.generalPasteboard;
        [board clearContents];
        [board setString:value forType:NSPasteboardTypeString];
        lastSyncedChangeCount = board.changeCount;
    });
}

void xdesk_viewer_stream_state(const char *quality, int fps, int bitrate, const char *pipeline) {
    NSString *preset = [NSString stringWithUTF8String:quality];
    NSString *backend = [NSString stringWithUTF8String:pipeline];
    dispatch_async(dispatch_get_main_queue(), ^{
        gController.currentQuality = fps > 0 ? preset : nil;
        gController.currentFPS = fps;
        NSString *info = fps > 0 ?
            [NSString stringWithFormat:@"%@ · 上限 %d FPS · 目标 %d kbps", backend, fps, bitrate] : @"等待主机确认";
        for (NSButton *button in gController.qualityButtons) button.toolTip = info;
        for (NSButton *button in gController.fpsButtons) button.toolTip = info;
        [gController refreshHudSelections];
    });
}

void xdesk_viewer_display(const char *name) {
    NSString *display = [NSString stringWithUTF8String:name];
    dispatch_async(dispatch_get_main_queue(), ^{
        gController.tabLabel.stringValue = display.length ? display : @"—";
        gController.tabLabel.toolTip = [display stringByAppendingString:@" · 点击切换显示器"];
    });
}

static NSString *gInitialTransportMode = @"auto";

void xdesk_viewer_set_transport_mode(const char *mode) {
    NSString *val = mode && mode[0] ? [NSString stringWithUTF8String:mode] : @"auto";
    if (![val isEqualToString:@"turn"] && ![val isEqualToString:@"ws-relay"]) {
        val = @"auto";
    }
    gInitialTransportMode = val;
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!gController) return;
        gController.currentTransportMode = val;
        [gController refreshTransportMenuStates];
    });
}

void xdesk_viewer_run(const char *title, int clipboard_enabled, int audio_enabled) {
    clipboardEnabled = clipboard_enabled != 0;
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        applyXDeskAppIcon();

        gController = [XDeskViewerController new];
        gController.currentTransportMode = gInitialTransportMode ?: @"auto";
        gController.qualityButtons = [NSMutableArray array];
        gController.fpsButtons = [NSMutableArray array];
        gController.actionButtons = [NSMutableArray array];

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
        [[actMenu addItemWithTitle:@"发送 Ctrl+Shift+Esc (任务管理器)" action:@selector(sendCtrlShiftEsc:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:@"发送 Win+D (显示桌面)" action:@selector(sendWinD:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:@"发送 Alt+Tab (切换窗口)" action:@selector(sendAltTab:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:@"锁定/解锁鼠标 (Ctrl+Option+L)" action:@selector(toggleCursorLock:) keyEquivalent:@""] setTarget:gController];
        NSMenuItem *mouseModeItem = [[NSMenuItem alloc] initWithTitle:@"鼠标模式" action:nil keyEquivalent:@""];
        NSMenu *mouseModeMenu = [[NSMenu alloc] initWithTitle:@"鼠标模式"];
        NSArray<NSString *> *modeTitles = @[@"自动 (跟随远端)", @"相对 (3D 游戏锁定)", @"绝对 (桌面指针)"];
        for (NSInteger i = 0; i < (NSInteger)modeTitles.count; i++) {
            NSMenuItem *mi = [mouseModeMenu addItemWithTitle:modeTitles[i] action:@selector(selectMouseMode:) keyEquivalent:@""];
            mi.tag = i;
            mi.state = (i == 0) ? NSControlStateValueOn : NSControlStateValueOff;
            mi.target = gController;
        }
        [mouseModeItem setSubmenu:mouseModeMenu];
        [actMenu addItem:mouseModeItem];

        NSMenuItem *transportMenuItem = [[NSMenuItem alloc] initWithTitle:@"连接模式" action:nil keyEquivalent:@""];
        NSMenu *transportMenu = [[NSMenu alloc] initWithTitle:@"连接模式"];
        NSArray<NSString *> *tTitles = @[@"自动 (优先直连)", @"TURN 中继 (UDP)", @"WS 中转 (单端口)"];
        for (NSInteger i = 0; i < (NSInteger)tTitles.count; i++) {
            NSMenuItem *ti = [transportMenu addItemWithTitle:tTitles[i] action:@selector(selectTransportMode:) keyEquivalent:@""];
            ti.tag = i;
            ti.target = gController;
        }
        gController.transportMenu = transportMenu;
        [gController refreshTransportMenuStates];
        [transportMenuItem setSubmenu:transportMenu];
        [actMenu addItem:transportMenuItem];
        [actMenu addItem:[NSMenuItem separatorItem]];
        [[actMenu addItemWithTitle:@"切换全屏" action:@selector(toggleFullscreen:) keyEquivalent:@"f"] setTarget:gController];
        [[actMenu addItemWithTitle:@"显示/隐藏性能指标" action:@selector(toggleMetrics:) keyEquivalent:@"o"] setTarget:gController];
        [actItem setSubmenu:actMenu];

        [NSApp setMainMenu:menubar];

        CGFloat titleBarH = 40.0;
        NSRect rect = NSMakeRect(0, 0, 1280, 800 + titleBarH);
        NSWindowStyleMask mask = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable | NSWindowStyleMaskFullSizeContentView;
        NSWindow *win = [[NSWindow alloc] initWithContentRect:rect styleMask:mask backing:NSBackingStoreBuffered defer:NO];
        win.title = title ? [NSString stringWithUTF8String:title] : @"XDesk";
        win.titleVisibility = NSWindowTitleHidden;
        win.titlebarAppearsTransparent = YES;
        win.minSize = NSMakeSize(920, 520);
        win.collectionBehavior = NSWindowCollectionBehaviorFullScreenPrimary;
        win.acceptsMouseMovedEvents = YES;
        win.delegate = gController;
        [win center];
        gController.window = win;

        NSView *rootView = [[NSView alloc] initWithFrame:rect];
        rootView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
        win.contentView = rootView;

        XDeskVideoView *videoView = [[XDeskVideoView alloc] initWithFrame:NSMakeRect(0, 0, rect.size.width, rect.size.height - titleBarH)];
        videoView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
        gController.videoView = videoView;
        [rootView addSubview:videoView];

        // Custom integrated 40px titlebar (UU layout + XDesk Web zinc palette)
        XDeskTitleBar *titleBar = [[XDeskTitleBar alloc] initWithFrame:NSMakeRect(0, rect.size.height - titleBarH, rect.size.width, titleBarH)];
        titleBar.wantsLayer = YES;
        titleBar.autoresizingMask = NSViewWidthSizable | NSViewMinYMargin;
        titleBar.onAppearanceChange = ^{
            if (gController) [gController applyTitleBarTheme];
        };
        gController.titleBar = titleBar;

        NSView *sep = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, rect.size.width, 1.0)];
        sep.wantsLayer = YES;
        sep.autoresizingMask = NSViewWidthSizable | NSViewMaxYMargin;
        [titleBar addSubview:sep];
        gController.titleSeparator = sep;

        // Left group: device name + reported display + status + live telemetry
        NSView *leftGroup = [[NSView alloc] initWithFrame:NSMakeRect(78, 0, 500, titleBarH)];
        leftGroup.autoresizingMask = NSViewMaxXMargin;
        gController.leftGroup = leftGroup;

        NSString *shortName = title ? [NSString stringWithUTF8String:title] : @"XDesk";
        shortName = [shortName stringByReplacingOccurrencesOfString:@"XDesk — " withString:@""];

        NSTextField *devLbl = [NSTextField labelWithString:shortName];
        devLbl.font = [NSFont systemFontOfSize:12.5 weight:NSFontWeightSemibold];
        devLbl.lineBreakMode = NSLineBreakByTruncatingTail;
        devLbl.bordered = NO;
        devLbl.editable = NO;
        devLbl.selectable = NO;
        devLbl.backgroundColor = [NSColor clearColor];
        NSSize devFit = [devLbl sizeThatFits:NSMakeSize(120, 20)];
        CGFloat devW = MIN(MAX(devFit.width + 2.0, 44.0), 116.0);
        devLbl.frame = NSMakeRect(0, 12, devW, 16);
        [leftGroup addSubview:devLbl];
        gController.devLabel = devLbl;

        CGFloat tabX = devW + 10.0;
        NSView *tabPill = [[NSView alloc] initWithFrame:NSMakeRect(tabX, 7, 72, 26)];
        tabPill.wantsLayer = YES;
        tabPill.layer.cornerRadius = 6.0;
        tabPill.layer.borderWidth = 1.0;
        NSTextField *tabLbl = [NSTextField labelWithString:@"—"];
        tabLbl.font = [NSFont systemFontOfSize:11.5 weight:NSFontWeightMedium];
        tabLbl.lineBreakMode = NSLineBreakByTruncatingTail;
        tabLbl.alignment = NSTextAlignmentCenter;
        tabLbl.bordered = NO;
        tabLbl.editable = NO;
        tabLbl.selectable = NO;
        tabLbl.backgroundColor = [NSColor clearColor];
        tabLbl.frame = NSMakeRect(4, 5, 64, 16);
        [tabPill addSubview:tabLbl];
        [tabPill addGestureRecognizer:[[NSClickGestureRecognizer alloc] initWithTarget:gController action:@selector(nextDisplay:)]];
        [leftGroup addSubview:tabPill];
        gController.tabPill = tabPill;
        gController.tabLabel = tabLbl;

        CGFloat pillX = tabX + 72.0 + 10.0;
        CGFloat rightW = 600.0;
        leftGroup.frame = NSMakeRect(78, 0, rect.size.width - rightW - 98, titleBarH);
        leftGroup.autoresizingMask = NSViewWidthSizable;

        NSView *hudPill = [[NSView alloc] initWithFrame:NSMakeRect(pillX, 7, 120, 26)];
        hudPill.wantsLayer = YES;
        hudPill.layer.cornerRadius = 6.0;
        hudPill.layer.borderWidth = 1.0;
        hudPill.toolTip = @"点击实时切换连接模式（自动 / TURN 中继 / WS 中转）";
        [hudPill addGestureRecognizer:[[NSClickGestureRecognizer alloc] initWithTarget:gController action:@selector(showTransportMenu:)]];

        NSView *dot = [[NSView alloc] initWithFrame:NSMakeRect(8, 9.5, 7, 7)];
        dot.wantsLayer = YES;
        CGColorRef dotColor = CGColorCreateGenericRGB(0.55, 0.55, 0.55, 1.0);
        dot.layer.backgroundColor = dotColor;
        CGColorRelease(dotColor);
        dot.layer.cornerRadius = 3.5;
        [hudPill addSubview:dot];
        gController.statusDot = dot;

        NSTextField *hudLabel = makeHudTextField(@"连接中...", 11.0, [NSColor secondaryLabelColor]);
        hudLabel.frame = NSMakeRect(21, 5, 80, 16);
        hudLabel.lineBreakMode = NSLineBreakByTruncatingTail;
        [hudPill addSubview:hudLabel];
        gController.hudLabel = hudLabel;

        NSTextField *hudChevron = [NSTextField labelWithString:@"▾"];
        hudChevron.font = [NSFont systemFontOfSize:11.0 weight:NSFontWeightMedium];
        hudChevron.alignment = NSTextAlignmentCenter;
        hudChevron.bordered = NO;
        hudChevron.editable = NO;
        hudChevron.selectable = NO;
        hudChevron.backgroundColor = [NSColor clearColor];
        hudChevron.frame = NSMakeRect(102, 5, 12, 16);
        [hudPill addSubview:hudChevron];
        gController.hudChevron = hudChevron;

        gController.hudPill = hudPill;
        [leftGroup addSubview:hudPill];
        [gController layoutHudPill];
        [titleBar addSubview:leftGroup];

        // Right group: quality segmented pill + FPS segmented pill + actions
        NSView *rightGroup = [[NSView alloc] initWithFrame:NSMakeRect(rect.size.width - rightW - 12.0, 0, rightW, titleBarH)];
        rightGroup.autoresizingMask = NSViewMinXMargin;
        gController.rightGroup = rightGroup;

        NSView *qualTrack = [[NSView alloc] initWithFrame:NSMakeRect(0, 7, 138, 26)];
        qualTrack.wantsLayer = YES;
        qualTrack.layer.cornerRadius = 6.0;
        NSButton *bEco = makeChromeBtn(@"省流", NSMakeRect(3, 3, 42, 20), gController, @selector(selectQualityEco:));
        NSButton *bBal = makeChromeBtn(@"均衡", NSMakeRect(48, 3, 42, 20), gController, @selector(selectQualityBalanced:));
        NSButton *bOrg = makeChromeBtn(@"原画", NSMakeRect(93, 3, 42, 20), gController, @selector(selectQualityOriginal:));
        [gController.qualityButtons addObjectsFromArray:@[bEco, bBal, bOrg]];
        [qualTrack addSubview:bEco];
        [qualTrack addSubview:bBal];
        [qualTrack addSubview:bOrg];
        [rightGroup addSubview:qualTrack];
        gController.qualityTrack = qualTrack;

        NSView *fpsTrack = [[NSView alloc] initWithFrame:NSMakeRect(146, 7, 118, 26)];
        fpsTrack.wantsLayer = YES;
        fpsTrack.layer.cornerRadius = 6.0;
        NSButton *b60 = makeChromeBtn(@"60", NSMakeRect(3, 3, 34, 20), gController, @selector(selectFPS60:));
        NSButton *b120 = makeChromeBtn(@"120", NSMakeRect(40, 3, 37, 20), gController, @selector(selectFPS120:));
        NSButton *b144 = makeChromeBtn(@"144", NSMakeRect(80, 3, 35, 20), gController, @selector(selectFPS144:));
        [gController.fpsButtons addObjectsFromArray:@[b60, b120, b144]];
        [fpsTrack addSubview:b60];
        [fpsTrack addSubview:b120];
        [fpsTrack addSubview:b144];
        [rightGroup addSubview:fpsTrack];
        gController.fpsTrack = fpsTrack;

        NSButton *bCad = makeChromeBtn(@"Ctrl+Alt+Del", NSMakeRect(272, 7, 84, 26), gController, @selector(sendCtrlAltDel:));
        NSButton *bClip = makeChromeBtn(@"剪贴板", NSMakeRect(362, 7, 72, 26), gController, @selector(syncClipboard:));
        bClip.toolTip = clipboardEnabled ? @"发送本地文本到远端，前台自动接收远端文本" : @"请在串流与输入中开启剪贴板并重新连接";
        [rightGroup addSubview:bClip];
        NSButton *sound = makeChromeBtn(@"声音", NSMakeRect(440, 7, 60, 26), gController, @selector(toggleAudio:));
        sound.tag = audio_enabled;
        gController.soundButton = sound;
        sound.toolTip = audio_enabled ? @"已开启，等待远端音频" : @"点击开启远端声音";
        [rightGroup addSubview:sound];
        NSButton *bFull = makeChromeBtn(@"全屏", NSMakeRect(506, 7, 42, 26), gController, @selector(toggleFullscreen:));
        NSButton *bDisc = makeChromeBtn(@"断开", NSMakeRect(554, 7, 46, 26), gController, @selector(disconnectAndClose:));
        [gController.actionButtons addObjectsFromArray:@[bCad, bClip, bFull]];
        gController.disconnectButton = bDisc;
        [rightGroup addSubview:bCad];
        [rightGroup addSubview:bFull];
        [rightGroup addSubview:bDisc];
        [titleBar addSubview:rightGroup];

        [rootView addSubview:titleBar];
        [gController applyTitleBarTheme];
        for (NSButton *button in gController.qualityButtons) button.toolTip = @"等待主机确认";
        for (NSButton *button in gController.fpsButtons) button.toolTip = @"等待主机确认";

        // Click-through centered status banner (hidden once frames arrive)
        XDeskPassthroughBox *banner = [[XDeskPassthroughBox alloc] initWithFrame:NSMakeRect(390, 380, 500, 38)];
        banner.wantsLayer = YES;
        CGColorRef banBg = CGColorCreateGenericRGB(0.08, 0.10, 0.15, 0.90);
        banner.layer.backgroundColor = banBg;
        CGColorRelease(banBg);
        banner.layer.cornerRadius = 10.0;
        banner.autoresizingMask = NSViewMinXMargin | NSViewMaxXMargin | NSViewMinYMargin | NSViewMaxYMargin;

        NSTextField *stLabel = makeHudTextField(@"等待视频流…", 13.0, [NSColor whiteColor]);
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
                gController.hudLabel.stringValue = @"—";
                gController.hudLabel.toolTip = nil;
                [gController layoutHudPill];
                gController.statusDot.layer.backgroundColor = NSColor.systemGrayColor.CGColor;
                gController.statusLabel.stringValue = stStr;
                gController.statusBanner.hidden = NO;
            }
        }
        if (hdStr != nil && hdStr.length > 0) {
            if (gController.soundButton.tag) {
                gController.soundButton.toolTip = xdesk_played_audio() ? @"正在播放远端声音（点击静音）" : @"已开启，等待远端音频";
            }
            NSString *displayHud = hdStr;
            if (gController.videoView && gController.videoView.videoWidth > 0 && gController.videoView.videoHeight > 0) {
                displayHud = [NSString stringWithFormat:@"%@ · %d×%d", hdStr, gController.videoView.videoWidth, gController.videoView.videoHeight];
            }
            gController.hudLabel.stringValue = displayHud;
            gController.hudPill.toolTip = [displayHud stringByAppendingString:@"\n点击切换连接模式（自动 / TURN 中继 / WS 中转）"];
            [gController layoutHudPill];
            gController.statusDot.layer.backgroundColor = NSColor.systemGreenColor.CGColor;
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

void xdesk_viewer_set_cursor_image(const char *png_base64, int hot_x, int hot_y) {
    if (!png_base64 || png_base64[0] == '\0') return;
    NSString *b64 = [NSString stringWithUTF8String:png_base64];
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!gController || !gController.videoView || !b64.length) return;
        NSData *raw = [[NSData alloc] initWithBase64EncodedString:b64 options:0];
        if (!raw.length) return;
        NSImage *img = [[NSImage alloc] initWithData:raw];
        if (!img || img.size.width <= 0 || img.size.height <= 0) return;
        CGFloat maxDim = MAX(img.size.width, img.size.height);
        CGFloat scale = (maxDim > 28.0) ? (28.0 / maxDim) : 1.0;
        if (scale < 1.0) {
            img.size = NSMakeSize(img.size.width * scale, img.size.height * scale);
        }
        NSPoint hotSpot = NSMakePoint((CGFloat)hot_x * scale, (CGFloat)hot_y * scale);
        NSCursor *cursor = [[NSCursor alloc] initWithImage:img hotSpot:hotSpot];
        gController.videoView.remoteCursor = cursor;
        if (!gController.videoView.cursorLocked && gController.videoView.pointerInside && gController.window) {
            NSPoint loc = [gController.window mouseLocationOutsideOfEventStream];
            NSView *hit = [gController.window.contentView hitTest:loc];
            if (hit == gController.videoView) {
                [cursor set];
            }
        }
    });
}

void xdesk_viewer_set_cursor_lock(int locked) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gController && gController.videoView) {
            gController.videoView.remoteWantsLock = (locked != 0);
            if (gController.videoView.mouseMode == 0) {
                [gController.videoView setCursorLockState:(locked != 0)];
            }
        }
    });
}

void xdesk_viewer_set_rotation(int degrees) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gController && gController.videoView) {
            [gController.videoView applyVideoRotation:degrees];
        }
    });
}

void xdesk_viewer_stop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp terminate:nil];
    });
}

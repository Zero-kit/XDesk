//go:build darwin && cgo

#import "ui_darwin.h"
#import "ui_darwin_internal.h"

#import <Carbon/Carbon.h>
#import <Cocoa/Cocoa.h>
#import <CoreVideo/CoreVideo.h>
#import <QuartzCore/QuartzCore.h>
#import <VideoToolbox/VideoToolbox.h>

@interface XDeskVideoView ()
@property(nonatomic, strong) NSMutableIndexSet *localKeys;
@property(nonatomic) BOOL savedMouseCoalescing;
@property(nonatomic) NSTimeInterval mouseModeChangedAt;
@end

@implementation XDeskVideoView

- (instancetype)initWithFrame:(NSRect)frameRect {
    self = [super initWithFrame:frameRect];
    if (self) {
        self.wantsLayer = YES;
        self.layerContentsRedrawPolicy = NSViewLayerContentsRedrawDuringViewResize;
        CALayer *layer = self.layer;
        CGColorRef bg = CGColorCreateGenericRGB(0.035, 0.035, 0.043, 1.0); // #09090B
        layer.backgroundColor = bg;
        CGColorRelease(bg);

        CALayer *vLayer = [CALayer layer];
        vLayer.contentsGravity = kCAGravityResize;
        vLayer.magnificationFilter = kCAFilterLinear;
        vLayer.minificationFilter = kCAFilterLinear;
        [layer insertSublayer:vLayer atIndex:0];
        _videoLayer = vLayer;

        _decodeQueue = dispatch_queue_create("io.xdesk.viewer.decode",
            dispatch_queue_attr_make_with_qos_class(DISPATCH_QUEUE_SERIAL, QOS_CLASS_USER_INTERACTIVE, 0));
        _remoteCursor = [NSCursor arrowCursor];
        _localKeys = [NSMutableIndexSet indexSet];
        _awaitingIDR = YES;
        [self registerForDraggedTypes:@[NSPasteboardTypeFileURL]];
    }
    return self;
}

- (NSDragOperation)draggingEntered:(id<NSDraggingInfo>)sender {
    NSPasteboard *pb = [sender draggingPasteboard];
    if ([pb canReadObjectForClasses:@[[NSURL class]] options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}]) {
        return NSDragOperationCopy;
    }
    return NSDragOperationNone;
}

- (BOOL)performDragOperation:(id<NSDraggingInfo>)sender {
    NSPasteboard *pb = [sender draggingPasteboard];
    NSArray<NSURL *> *urls = [pb readObjectsForClasses:@[[NSURL class]] options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}];
    if (!urls.count) return NO;
    for (NSURL *u in urls) {
        if (u.isFileURL && u.path.length > 0) {
            xdeskViewerOnDropFile((char *)u.path.UTF8String);
        }
    }
    return YES;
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

static NSCursor *xdeskInvisibleCursor(void) {
    static NSCursor *cur = nil;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        NSImage *img = [[NSImage alloc] initWithSize:NSMakeSize(1, 1)];
        cur = [[NSCursor alloc] initWithImage:img hotSpot:NSZeroPoint];
    });
    return cur;
}

- (NSCursor *)effectiveVideoCursor {
    return (self.viewOnly || self.remoteCursorMode || self.suppressVideoCursor) ? xdeskInvisibleCursor() : (self.remoteCursor ?: [NSCursor arrowCursor]);
}

- (void)refreshVideoCursor {
    NSCursor *cursor = xdeskShadcnMenuContainsPointer() ? [NSCursor arrowCursor] : [self effectiveVideoCursor];
    [cursor set];
}

- (void)resetCursorRects {
    [super resetCursorRects];
    [self addCursorRect:self.bounds cursor:[self effectiveVideoCursor]];
}

- (void)mouseEntered:(NSEvent *)event {
    self.pointerInside = YES;
    if (!self.cursorLocked && self.mouseMode == 0 && self.remoteWantsLock) {
        [self applyMouseMode:0];
    }
    [self refreshVideoCursor];
}

- (void)mouseExited:(NSEvent *)event {
    self.pointerInside = NO;
    [[NSCursor arrowCursor] set];
}

- (void)cursorUpdate:(NSEvent *)event {
    self.pointerInside = YES;
    [self refreshVideoCursor];
}

- (void)applyRemoteCursorShape:(NSString *)shape {
    self.remoteCursor = cursorForRemoteShape(shape);
    if (!self.cursorLocked && self.pointerInside && self.window) {
        NSPoint loc = [self.window mouseLocationOutsideOfEventStream];
        NSView *hit = [self.window.contentView hitTest:loc];
        if (hit == self) {
            [self refreshVideoCursor];
        }
    }
}

- (BOOL)canControlMouse {
    return !self.viewOnly && self.window.isKeyWindow && self.window.isVisible &&
        !self.window.isMiniaturized && NSApp.isActive;
}

- (void)setCursorLockState:(BOOL)locked {
    BOOL wasLocked = self.cursorLocked;
    BOOL canLock = locked && [self canControlMouse];
    if (canLock) {
        if (!self.cursorLocked) {
            if (CGAssociateMouseAndMouseCursorPosition(false) != kCGErrorSuccess) return;
            self.savedMouseCoalescing = NSEvent.mouseCoalescingEnabled;
            NSEvent.mouseCoalescingEnabled = NO;
            self.cursorLocked = YES;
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
            NSEvent.mouseCoalescingEnabled = self.savedMouseCoalescing;
        }
        if (self.cursorHidden) {
            [NSCursor unhide];
            self.cursorHidden = NO;
        }
        if (self.pointerInside && self.window) {
            [self refreshVideoCursor];
        }

    }
    if (wasLocked != self.cursorLocked) {
        self.mouseModeChangedAt = NSProcessInfo.processInfo.systemUptime;
        xdeskViewerResetMouseMotion();
        if (self.cursorLockChanged) self.cursorLockChanged();
    }
}

- (void)applyMouseMode:(NSInteger)mode {
    self.mouseMode = mode;
    if (mode == 2) {
        [self setCursorLockState:NO];
    } else if (mode == 1) {
        [self setCursorLockState:YES];
    } else {
        BOOL overVideo = !xdeskShadcnMenuContainsPointer() &&
            [self.window.contentView hitTest:self.window.mouseLocationOutsideOfEventStream] == self;
        [self setCursorLockState:self.remoteWantsLock && (self.cursorLocked || overVideo)];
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

- (NSRect)videoRect {
    NSRect b = self.bounds;
    if (NSIsEmptyRect(b)) return NSZeroRect;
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
    return vr;
}

- (void)updateVideoLayerLayout {
    NSRect vr = [self videoRect];
    if (NSIsEmptyRect(vr) || !self.videoLayer) return;
    BOOL swap = (self.videoRotation == 90 || self.videoRotation == 270);
    [CATransaction begin];
    [CATransaction setDisableActions:YES];
    self.videoLayer.position = CGPointMake(NSMidX(vr), NSMidY(vr));
    self.videoLayer.bounds = swap ? CGRectMake(0, 0, vr.size.height, vr.size.width) : CGRectMake(0, 0, vr.size.width, vr.size.height);
    CGFloat rad = -(CGFloat)self.videoRotation * (M_PI / 180.0);
    self.videoLayer.transform = CATransform3DMakeRotation(rad, 0, 0, 1);
    [CATransaction commit];
}

- (NSRect)videoPixels {
    return NSIntegralRectWithOptions([self convertRectToBacking:[self videoRect]], NSAlignAllEdgesInward);
}

- (void)applyRemoteCursorLock:(BOOL)locked x:(int)x y:(int)y {
    self.remoteWantsLock = locked;
    if (self.mouseMode != 0) return;
    BOOL wasLocked = self.cursorLocked;
    [self applyMouseMode:0];
    if (locked || !wasLocked || ![self canControlMouse] || self.videoWidth <= 0 || self.videoHeight <= 0) return;
    NSRect vr = [self videoPixels];
    int dx, dy;
    if (!xdeskViewerCursorPoint(x, y, (int)vr.size.width, (int)vr.size.height, &dx, &dy)) return;
    NSPoint p = [self convertPointFromBacking:NSMakePoint(NSMinX(vr) + dx + 0.5, NSMaxY(vr) - dy - 0.5)];
    NSPoint inWindow = [self convertPoint:p toView:nil];
    if ([self.window.contentView hitTest:inWindow] != self || xdeskShadcnMenuContainsPointer()) return;
    NSPoint screen = [self.window convertPointToScreen:inWindow];
    if ([NSWindow windowNumberAtPoint:screen belowWindowWithWindowNumber:0] != self.window.windowNumber) return;
    // AppKit and Quartz use points with opposite Y axes, both anchored to
    // the primary screen. CGWarpMouseCursorPosition emits no mouse event.
    NSScreen *primary = NSScreen.screens.firstObject;
    if (primary) CGWarpMouseCursorPosition(CGPointMake(screen.x, NSMaxY(primary.frame) - screen.y));
}

- (NSPoint)normalizedPointForEvent:(NSEvent *)event {
    NSRect vr = [self videoPixels];
    NSPoint p = [self convertPointToBacking:[self convertPoint:event.locationInWindow fromView:nil]];
    double nx = vr.size.width > 1 ? (p.x - NSMinX(vr) - 0.5) / (vr.size.width - 1) : 0.5;
    double ny = vr.size.height > 1 ? (NSMaxY(vr) - p.y - 0.5) / (vr.size.height - 1) : 0.5;
    if (nx < 0.0) nx = 0.0;
    if (nx > 1.0) nx = 1.0;
    if (ny < 0.0) ny = 0.0;
    if (ny > 1.0) ny = 1.0;
    return NSMakePoint(nx, ny);
}

- (void)dispatchMoveEvent:(NSEvent *)event {
    if (![self canControlMouse] || event.timestamp <= self.mouseModeChangedAt) return;
    if (self.cursorLocked) {
        CGEventRef raw = event.CGEvent;
        if (!raw) return;
        int dx = (int)CGEventGetIntegerValueField(raw, kCGMouseEventDeltaX);
        int dy = (int)CGEventGetIntegerValueField(raw, kCGMouseEventDeltaY);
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
    if (xdeskShadcnMenuContainsPointer()) return;
    if (!self.cursorLocked && self.revealToolbar && self.revealToolbar(event.locationInWindow)) return;
    self.pointerInside = YES;
    [self dispatchMoveEvent:event];
}

- (void)mouseDragged:(NSEvent *)event {
    if (!self.cursorLocked) {
        [self refreshVideoCursor];
    }
    [self dispatchMoveEvent:event];
}

- (void)rightMouseDragged:(NSEvent *)event {
    if (!self.cursorLocked) {
        [self refreshVideoCursor];
    }
    [self dispatchMoveEvent:event];
}

- (void)otherMouseDragged:(NSEvent *)event {
    if (!self.cursorLocked) {
        [self refreshVideoCursor];
    }
    [self dispatchMoveEvent:event];
}

- (void)mouseDown:(NSEvent *)event {
    if (!NSApp.isActive) {
        [NSApp activateIgnoringOtherApps:YES];
    }
    [self.window makeKeyAndOrderFront:nil];
    [self.window makeFirstResponder:self];
    if (!self.cursorLocked) {
        [self refreshVideoCursor];
    }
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
    if (!self.cursorLocked) {
        [self refreshVideoCursor];
    }
    [self dispatchButton:2 down:1 event:event];
}

- (void)rightMouseUp:(NSEvent *)event {
    [self dispatchButton:2 down:0 event:event];
}

- (void)otherMouseDown:(NSEvent *)event {
    [self.window makeFirstResponder:self];
    if (!self.cursorLocked) {
        [self refreshVideoCursor];
    }
    int btn = (event.buttonNumber == 3) ? 3 : (event.buttonNumber == 4 ? 4 : 1);
    [self dispatchButton:btn down:1 event:event];
}

- (void)otherMouseUp:(NSEvent *)event {
    int btn = (event.buttonNumber == 3) ? 3 : (event.buttonNumber == 4 ? 4 : 1);
    [self dispatchButton:btn down:0 event:event];
}

- (void)scrollWheel:(NSEvent *)event {
    if (xdeskShadcnMenuContainsPointer()) return;
    CGFloat dy = event.scrollingDeltaY;
    CGFloat dx = event.scrollingDeltaX;
    if (dy == 0 && dx == 0) return;
    int deltaY = 0;
    int deltaX = 0;
    if (dy != 0) {
        deltaY = dy > 0 ? 120 : -120;
        if (event.hasPreciseScrollingDeltas) {
            deltaY = (int)(dy * 4.0);
            if (deltaY == 0) deltaY = dy > 0 ? 20 : -20;
        }
    }
    if (dx != 0) {
        deltaX = dx > 0 ? -120 : 120;
        if (event.hasPreciseScrollingDeltas) {
            deltaX = (int)(-dx * 4.0);
            if (deltaX == 0) deltaX = dx > 0 ? -20 : 20;
        }
    }
    xdeskViewerOnWheelXY(deltaX, deltaY);
}

NSInteger xdeskLastSyncedChangeCount = -1;
BOOL xdeskSendPasteboardTextForce(BOOL force) {
    int mode = xdeskViewerClipboardMode();
    if (mode == XDeskClipOff) return NO;
    NSPasteboard *pb = NSPasteboard.generalPasteboard;
    NSInteger cnt = pb.changeCount;
    if (!force && cnt == xdeskLastSyncedChangeCount) return NO;
    NSString *text = [pb stringForType:NSPasteboardTypeString];
    if (text.length) {
        if (xdeskViewerOnClipboard((char *)text.UTF8String)) {
            xdeskLastSyncedChangeCount = cnt;
            return YES;
        }
        return NO;
    }
    if (mode != XDeskClipRich) return NO;
    NSData *pngData = [pb dataForType:NSPasteboardTypePNG];
    if (!pngData.length) {
        NSData *tiffData = [pb dataForType:NSPasteboardTypeTIFF];
        if (tiffData.length) {
            NSBitmapImageRep *rep = [NSBitmapImageRep imageRepWithData:tiffData];
            if (rep) {
                pngData = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
            }
        }
    }
    if (pngData.length > 0 && pngData.length <= (4 << 20)) {
        if (xdeskViewerOnClipboardImage((uint8_t *)pngData.bytes, (int)pngData.length)) {
            xdeskLastSyncedChangeCount = cnt;
            return YES;
        }
    }
    return NO;
}
BOOL xdeskSendPasteboardText(void) {
    return xdeskSendPasteboardTextForce(YES);
}

- (BOOL)performKeyEquivalent:(NSEvent *)event {
    NSEventModifierFlags mods = event.modifierFlags;
    if (self.window.isKeyWindow && (mods & NSEventModifierFlagCommand)) {
        BOOL localFullscreen = event.keyCode == kVK_ANSI_F && (mods & NSEventModifierFlagControl);
        BOOL localMetrics = event.keyCode == kVK_ANSI_I && (mods & NSEventModifierFlagShift);
        if (!self.viewOnly || localFullscreen || localMetrics) {
            [self keyDown:event];
            return YES;
        }
    }
    return [super performKeyEquivalent:event];
}

- (BOOL)handleViewerShortcut:(NSEvent *)event {
    NSEventModifierFlags flags = event.modifierFlags;
    BOOL ctrl = (flags & NSEventModifierFlagControl) != 0;
    BOOL option = (flags & NSEventModifierFlagOption) != 0;
    BOOL cmd = (flags & NSEventModifierFlagCommand) != 0;
    if (event.keyCode == kVK_ANSI_F && ctrl && (cmd || option)) {
        [self.window toggleFullScreen:nil];
        return YES;
    }
    if (event.keyCode == kVK_ANSI_I && (flags & NSEventModifierFlagShift) && (ctrl || cmd)) {
        [NSApp sendAction:@selector(toggleMetricsOverlay:) to:nil from:self];
        return YES;
    }
    if (ctrl && option) {
        switch (event.keyCode) {
            case kVK_ANSI_V:
                [NSApp sendAction:@selector(toggleViewOnly:) to:nil from:self];
                return YES;
            case kVK_ANSI_D:
                return xdeskViewerCycleDisplay() != 0;
            case kVK_ANSI_L:
                [NSApp sendAction:(flags & NSEventModifierFlagShift) ? @selector(autoMouseMode:) : @selector(toggleCursorLock:) to:nil from:self];
                return YES;
        }
    }
    return NO;
}

- (void)keyDown:(NSEvent *)event {
    if (!event.isARepeat) {
        [self.localKeys removeIndex:event.keyCode];
        if ([self handleViewerShortcut:event]) {
            [self.localKeys addIndex:event.keyCode];
            return;
        }
        if (!self.viewOnly && event.keyCode == kVK_ANSI_V &&
            (event.modifierFlags & (NSEventModifierFlagControl | NSEventModifierFlagCommand))) {
            xdeskSendPasteboardTextForce(NO);
        }
    } else if ([self.localKeys containsIndex:event.keyCode]) {
        return;
    }
    uint16_t vk = macKeyCodeToWindowsVK(event.keyCode);
    BOOL isMod = (vk == 0x10 || vk == 0x11 || vk == 0x12 || vk == 0x5B || vk == 0x5C);
    if (vk > 0 && (!event.isARepeat || !isMod)) {
        xdeskViewerOnKey(vk, 1);
    }
}

- (void)keyUp:(NSEvent *)event {
    if ([self.localKeys containsIndex:event.keyCode]) {
        [self.localKeys removeIndex:event.keyCode];
        return;
    }
    uint16_t vk = macKeyCodeToWindowsVK(event.keyCode);
    if (vk > 0) xdeskViewerOnKey(vk, 0);
}

- (void)flagsChanged:(NSEvent *)event {
    NSEventModifierFlags flags = event.modifierFlags;
    NSEventModifierFlags diff = flags ^ self.lastFlags;
    self.lastFlags = flags;
    // AppKit reports the lock transition through flagsChanged for keycode 57.
    if (event.keyCode == 57 && (diff & NSEventModifierFlagCapsLock)) {
        xdeskViewerOnKey(0x14, 1);
        xdeskViewerOnKey(0x14, 0);
    }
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



@end


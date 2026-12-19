#import "ui_darwin.h"
#import "ui_darwin_internal.h"

#import <Carbon/Carbon.h>
#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <CoreImage/CoreImage.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <IOSurface/IOSurface.h>
#import <QuartzCore/QuartzCore.h>
#import <VideoToolbox/VideoToolbox.h>
#include <stdlib.h>
#include <string.h>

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
    return self.remoteCursorMode ? xdeskInvisibleCursor() : (self.remoteCursor ?: [NSCursor arrowCursor]);
}

- (void)mouseEntered:(NSEvent *)event {
    self.pointerInside = YES;
    [[self effectiveVideoCursor] set];
}

- (void)mouseExited:(NSEvent *)event {
    self.pointerInside = NO;
    [[NSCursor arrowCursor] set];
}

- (void)cursorUpdate:(NSEvent *)event {
    self.pointerInside = YES;
    [[self effectiveVideoCursor] set];
}

- (void)applyRemoteCursorShape:(NSString *)shape {
    self.remoteCursor = cursorForRemoteShape(shape);
    if (!self.cursorLocked && self.pointerInside && self.window) {
        NSPoint loc = [self.window mouseLocationOutsideOfEventStream];
        NSView *hit = [self.window.contentView hitTest:loc];
        if (hit == self) {
            [[self effectiveVideoCursor] set];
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
            [[self effectiveVideoCursor] set];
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

static BOOL clipboardEnabled;
static NSInteger lastSyncedChangeCount = -1;
static BOOL sendPasteboardTextForce(BOOL force) {
    if (!clipboardEnabled) return NO;
    NSPasteboard *pb = NSPasteboard.generalPasteboard;
    NSInteger cnt = pb.changeCount;
    if (!force && cnt == lastSyncedChangeCount) return NO;
    NSString *text = [pb stringForType:NSPasteboardTypeString];
    if (text.length) {
        if (xdeskViewerOnClipboard((char *)text.UTF8String)) {
            lastSyncedChangeCount = cnt;
            return YES;
        }
        return NO;
    }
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
            lastSyncedChangeCount = cnt;
            return YES;
        }
    }
    return NO;
}
static BOOL sendPasteboardText(void) {
    return sendPasteboardTextForce(YES);
}

- (BOOL)performKeyEquivalent:(NSEvent *)event {
    if (self.window && self.window.isKeyWindow && (event.modifierFlags & NSEventModifierFlagCommand)) {
        // Keep Ctrl+Option+Q for local disconnect; forward all other Cmd+key shortcuts to the remote host.
        NSEventModifierFlags mods = event.modifierFlags & NSEventModifierFlagDeviceIndependentFlagsMask;
        if (event.keyCode == kVK_ANSI_Q && (mods & NSEventModifierFlagControl) && (mods & NSEventModifierFlagOption)) {
            return NO;
        }
        [self keyDown:event];
        return YES;
    }
    return [super performKeyEquivalent:event];
}

- (void)keyDown:(NSEvent *)event {
    NSEventModifierFlags flags = event.modifierFlags;
    if (!event.isARepeat) {
        if (event.keyCode == kVK_ANSI_L && (flags & NSEventModifierFlagControl) && (flags & NSEventModifierFlagOption)) {
            [self setCursorLockState:!self.cursorLocked];
            return;
        }
        if (event.keyCode == kVK_ANSI_I && (flags & NSEventModifierFlagShift) && ((flags & NSEventModifierFlagControl) || (flags & NSEventModifierFlagCommand))) {
            [NSApp sendAction:@selector(toggleMetricsOverlay:) to:nil from:self];
            return;
        }
        if (event.keyCode == kVK_ANSI_V && ((flags & NSEventModifierFlagControl) || (flags & NSEventModifierFlagCommand))) {
            sendPasteboardTextForce(NO);
        }
    }
    uint16_t vk = macKeyCodeToWindowsVK(event.keyCode);
    BOOL isMod = (vk == 0x10 || vk == 0x11 || vk == 0x12 || vk == 0x5B || vk == 0x5C);
    if (vk > 0 && (!event.isARepeat || !isMod)) {
        xdeskViewerOnKey(vk, 1);
    }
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
@property (nonatomic, strong) NSMenu *actionsMenu;
@property (nonatomic, strong) NSMenuItem *remoteCursorMenuItem;
@property (nonatomic, assign) BOOL chroma444Mode;
@property (nonatomic, strong) NSMenuItem *chroma444MenuItem;
@property (nonatomic, assign) BOOL privacyBlackoutMode;
@property (nonatomic, strong) NSMenuItem *privacyMenuItem;
@property (nonatomic, assign) BOOL cmdCtrlSwapMode;
@property (nonatomic, strong) NSMenuItem *cmdCtrlSwapMenuItem;
@property (nonatomic, strong) XDeskPassthroughBox *metricsOverlay;
@property (nonatomic, strong) NSTextField *metricsLabel;
@property (nonatomic, strong) NSWindow *fileManagerWindow;
@property (nonatomic, strong) WKWebView *fileManagerWebView;
@end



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
    if (clipboardEnabled) {
        sendPasteboardText();
    }
    if ([sender isKindOfClass:[NSButton class]]) {
        NSButton *button = (NSButton *)sender;
        button.title = !clipboardEnabled ? @"已关闭" : @"已发送";
        [self applyTitleBarTheme];
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 1500 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
            button.title = @"剪贴板";
            [self applyTitleBarTheme];
        });
    }
    [self.window makeFirstResponder:self.videoView];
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
- (void)toggleRemoteCursorMode:(NSMenuItem *)sender {
    if (!self.videoView) return;
    BOOL next = !self.videoView.remoteCursorMode;
    self.videoView.remoteCursorMode = next;
    if (self.remoteCursorMenuItem) {
        self.remoteCursorMenuItem.state = next ? NSControlStateValueOn : NSControlStateValueOff;
    }
    xdeskViewerOnRemoteCursor(next ? 1 : 0);
    if (!self.videoView.cursorLocked && self.videoView.pointerInside && self.window) {
        [[self.videoView effectiveVideoCursor] set];
    }
    [self.window makeFirstResponder:self.videoView];
}
- (void)toggleChroma444Mode:(id)sender {
    BOOL next = !self.chroma444Mode;
    self.chroma444Mode = next;
    if (self.chroma444MenuItem) {
        self.chroma444MenuItem.state = next ? NSControlStateValueOn : NSControlStateValueOff;
    }
    xdeskViewerOnChroma444(next ? 1 : 0);
    [self.window makeFirstResponder:self.videoView];
}
- (void)sendFileFromPanel:(id)sender {
    xdeskViewerOpenFileManager();
}
- (void)refreshStream:(id)sender {
    xdeskViewerRefreshStream();
    [self.window makeFirstResponder:self.videoView];
}
- (void)togglePrivacyBlackout:(id)sender {
    BOOL next = !self.privacyBlackoutMode;
    self.privacyBlackoutMode = next;
    if (self.privacyMenuItem) {
        self.privacyMenuItem.state = next ? NSControlStateValueOn : NSControlStateValueOff;
    }
    xdeskViewerSetPrivacyBlackout(next ? 1 : 0);
    [self.window makeFirstResponder:self.videoView];
}
- (void)toggleCmdCtrlSwap:(id)sender {
    BOOL next = !self.cmdCtrlSwapMode;
    self.cmdCtrlSwapMode = next;
    if (self.cmdCtrlSwapMenuItem) {
        self.cmdCtrlSwapMenuItem.state = next ? NSControlStateValueOn : NSControlStateValueOff;
    }
    xdeskViewerSetCmdCtrlSwap(next ? 1 : 0);
    [self.window makeFirstResponder:self.videoView];
}
- (void)takeScreenshot:(id)sender {
    if (!self.videoView || !self.videoView.latestPixelBuffer) {
        xdeskViewerNotifyStatus((char *)"暂无可截取的视频画面");
        return;
    }
    CVPixelBufferRef pb = CVPixelBufferRetain(self.videoView.latestPixelBuffer);
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        @autoreleasepool {
            CIImage *ci = [CIImage imageWithCVPixelBuffer:pb];
            CVPixelBufferRelease(pb);
            NSCIImageRep *ciRep = [NSCIImageRep imageRepWithCIImage:ci];
            NSSize sz = ciRep.size;
            if (sz.width <= 0 || sz.height <= 0) {
                xdeskViewerNotifyStatus((char *)"截图失败");
                return;
            }
            NSBitmapImageRep *bmp = [[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL
                                                                            pixelsWide:(NSInteger)sz.width
                                                                            pixelsHigh:(NSInteger)sz.height
                                                                         bitsPerSample:8
                                                                       samplesPerPixel:4
                                                                              hasAlpha:YES
                                                                              isPlanar:NO
                                                                        colorSpaceName:NSCalibratedRGBColorSpace
                                                                           bytesPerRow:0
                                                                          bitsPerPixel:0];
            [NSGraphicsContext saveGraphicsState];
            [NSGraphicsContext setCurrentContext:[NSGraphicsContext graphicsContextWithBitmapImageRep:bmp]];
            [ciRep drawInRect:NSMakeRect(0, 0, sz.width, sz.height)];
            [NSGraphicsContext restoreGraphicsState];
            NSData *pngData = [bmp representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
            if (!pngData.length) {
                xdeskViewerNotifyStatus((char *)"截图编码失败");
                return;
            }
            NSDateFormatter *df = [NSDateFormatter new];
            df.dateFormat = @"yyyyMMdd_HHmmss";
            NSString *fileName = [NSString stringWithFormat:@"XDesk_%@.png", [df stringFromDate:[NSDate date]]];
            NSString *desktop = [NSSearchPathForDirectoriesInDomains(NSDesktopDirectory, NSUserDomainMask, YES) firstObject] ?: NSHomeDirectory();
            NSString *dest = [desktop stringByAppendingPathComponent:fileName];
            [pngData writeToFile:dest atomically:YES];
            dispatch_async(dispatch_get_main_queue(), ^{
                NSPasteboard *board = NSPasteboard.generalPasteboard;
                [board clearContents];
                [board setData:pngData forType:NSPasteboardTypePNG];
                NSString *msg = [NSString stringWithFormat:@"已截图并复制: %@", fileName];
                xdeskViewerNotifyStatus((char *)msg.UTF8String);
            });
        }
    });
    [self.window makeFirstResponder:self.videoView];
}
- (void)triggerPowerAction:(const char *)action confirmLabel:(NSString *)confirmLabel {
    if (confirmLabel.length > 0) {
        NSAlert *alert = [NSAlert new];
        alert.messageText = [NSString stringWithFormat:@"确认%@远端设备？", confirmLabel];
        alert.informativeText = @"该操作会立即在远端主机生效。";
        [alert addButtonWithTitle:confirmLabel];
        [alert addButtonWithTitle:@"取消"];
        if ([alert runModal] != NSAlertFirstButtonReturn) {
            [self.window makeFirstResponder:self.videoView];
            return;
        }
    }
    xdeskViewerPowerAction((char *)action);
    [self.window makeFirstResponder:self.videoView];
}
- (void)powerLock:(id)sender { [self triggerPowerAction:"lock" confirmLabel:nil]; }
- (void)powerSleep:(id)sender { [self triggerPowerAction:"sleep" confirmLabel:nil]; }
- (void)powerRestart:(id)sender { [self triggerPowerAction:"restart" confirmLabel:@"重启"]; }
- (void)powerShutdown:(id)sender { [self triggerPowerAction:"shutdown" confirmLabel:@"关机"]; }
- (void)showActionsMenu:(id)sender {
    NSView *anchor = [sender isKindOfClass:[NSView class]] ? (NSView *)sender : nil;
    if (!self.actionsMenu || !anchor) return;
    for (NSMenuItem *item in self.actionsMenu.itemArray) {
        if (item.tag == 101 && self.videoView) {
            item.state = self.videoView.cursorLocked ? NSControlStateValueOn : NSControlStateValueOff;
        } else if (item.tag == 102 && self.videoView) {
            item.state = self.videoView.remoteCursorMode ? NSControlStateValueOn : NSControlStateValueOff;
        } else if (item.tag == 103) {
            item.state = self.chroma444Mode ? NSControlStateValueOn : NSControlStateValueOff;
        } else if (item.tag == 104) {
            item.state = self.privacyBlackoutMode ? NSControlStateValueOn : NSControlStateValueOff;
        } else if (item.tag == 105) {
            item.state = self.cmdCtrlSwapMode ? NSControlStateValueOn : NSControlStateValueOff;
        }
    }
    [self.actionsMenu popUpMenuPositioningItem:nil atLocation:NSMakePoint(0, -4) inView:anchor];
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
- (void)matchLocalResolution:(id)sender {
    if (!self.videoView || !self.window) return;
    NSRect backing = [self.videoView convertRectToBacking:self.videoView.bounds];
    int w = (int)llround(backing.size.width);
    int h = (int)llround(backing.size.height);
    if (w > 0 && h > 0) {
        xdeskViewerMatchResolution(w, h);
    }
    [self.window makeFirstResponder:self.videoView];
}
- (void)restoreRemoteResolution:(id)sender {
    xdeskViewerRestoreResolution();
    [self.window makeFirstResponder:self.videoView];
}
- (void)toggleMetricsOverlay:(id)sender {
    if (self.metricsOverlay) {
        self.metricsOverlay.hidden = !self.metricsOverlay.hidden;
    }
    [self.window makeFirstResponder:self.videoView];
}
- (void)toggleMetrics:(id)sender {
    [self toggleMetricsOverlay:sender];
}
- (void)toggleFullscreen:(id)sender {
    [self.window toggleFullScreen:nil];
}
@end

static XDeskViewerController *gController = nil;



void xdesk_viewer_set_clipboard(const char *text) {
    if (!text) return;
    @autoreleasepool {
        NSString *value = [NSString stringWithUTF8String:text];
        dispatch_async(dispatch_get_main_queue(), ^{
            if (!clipboardEnabled || !gController.window.isKeyWindow || !value.length) return;
            NSPasteboard *board = NSPasteboard.generalPasteboard;
            [board clearContents];
            [board setString:value forType:NSPasteboardTypeString];
            lastSyncedChangeCount = board.changeCount;
        });
    }
}

void xdesk_viewer_set_clipboard_image(const uint8_t *png, int len) {
    if (!png || len <= 0) return;
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:png length:(NSUInteger)len];
        dispatch_async(dispatch_get_main_queue(), ^{
            if (!clipboardEnabled || !gController.window.isKeyWindow || !data.length) return;
            NSPasteboard *board = NSPasteboard.generalPasteboard;
            [board clearContents];
            [board setData:data forType:NSPasteboardTypePNG];
            lastSyncedChangeCount = board.changeCount;
        });
    }
}

void xdesk_viewer_set_metrics_text(const char *text) {
    if (!text) return;
    @autoreleasepool {
        NSString *str = [NSString stringWithUTF8String:text];
        dispatch_async(dispatch_get_main_queue(), ^{
            if (!gController || !gController.metricsLabel) return;
            NSString *out = str;
            if (gController.videoView && gController.videoView.videoWidth > 0 && gController.videoView.videoHeight > 0) {
                out = [out stringByReplacingOccurrencesOfString:@"· —" withString:[NSString stringWithFormat:@"· %d×%d", gController.videoView.videoWidth, gController.videoView.videoHeight]];
            }
            gController.metricsLabel.stringValue = out;
        });
    }
}

void xdesk_viewer_stream_state(const char *quality, int fps, int bitrate, const char *pipeline) {
    @autoreleasepool {
        NSString *preset = quality ? [NSString stringWithUTF8String:quality] : @"";
        NSString *backend = pipeline ? [NSString stringWithUTF8String:pipeline] : @"";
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
}

void xdesk_viewer_display(const char *name) {
    @autoreleasepool {
        NSString *display = name ? [NSString stringWithUTF8String:name] : @"";
        dispatch_async(dispatch_get_main_queue(), ^{
            gController.tabLabel.stringValue = display.length ? display : @"—";
            gController.tabLabel.toolTip = [display stringByAppendingString:@" · 点击切换显示器"];
        });
    }
}

void xdesk_viewer_set_max_fps(int max_fps) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!gController || gController.fpsButtons.count < 3) return;
        BOOL allow120 = (max_fps <= 0 || max_fps + 5 >= 120);
        BOOL allow144 = (max_fps <= 0 || max_fps + 5 >= 144);
        gController.fpsButtons[1].hidden = !allow120;
        gController.fpsButtons[2].hidden = !allow144;
        if (gController.fpsTrack) {
            CGFloat trackW = 40.0; // 60 only (3 + 34 + 3)
            if (allow144) {
                trackW = 118.0;
            } else if (allow120) {
                trackW = 80.0; // 60 + 120 (3 + 34 + 3 + 37 + 3)
            }
            NSRect f = gController.fpsTrack.frame;
            f.size.width = trackW;
            gController.fpsTrack.frame = f;
        }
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
        NSMenuItem *quitItem = [appMenu addItemWithTitle:@"断开并关闭串流窗口" action:@selector(disconnectAndClose:) keyEquivalent:@"q"];
        quitItem.keyEquivalentModifierMask = NSEventModifierFlagControl | NSEventModifierFlagOption;
        quitItem.target = gController;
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
        NSMenuItem *remoteCurItem = [actMenu addItemWithTitle:@"远端光标模式 (防双鼠标)" action:@selector(toggleRemoteCursorMode:) keyEquivalent:@""];
        remoteCurItem.state = NSControlStateValueOff;
        remoteCurItem.target = gController;
        gController.remoteCursorMenuItem = remoteCurItem;
        NSMenuItem *chromaItem = [actMenu addItemWithTitle:@"4:4:4 清晰文字模式" action:@selector(toggleChroma444Mode:) keyEquivalent:@""];
        chromaItem.state = NSControlStateValueOff;
        chromaItem.target = gController;
        gController.chroma444MenuItem = chromaItem;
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
        NSMenuItem *privItem = [actMenu addItemWithTitle:@"远端隐私黑屏" action:@selector(togglePrivacyBlackout:) keyEquivalent:@""];
        privItem.state = NSControlStateValueOff;
        privItem.target = gController;
        gController.privacyMenuItem = privItem;
        NSMenuItem *swapItem = [actMenu addItemWithTitle:@"Cmd / Ctrl 键互换" action:@selector(toggleCmdCtrlSwap:) keyEquivalent:@""];
        swapItem.state = NSControlStateValueOff;
        swapItem.target = gController;
        gController.cmdCtrlSwapMenuItem = swapItem;
        [[actMenu addItemWithTitle:@"匹配本地分辨率" action:@selector(matchLocalResolution:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:@"恢复远端分辨率" action:@selector(restoreRemoteResolution:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:@"一键截图 (存至桌面并复制)" action:@selector(takeScreenshot:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:@"性能监控面板 (⌘⇧I)" action:@selector(toggleMetricsOverlay:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:@"文件传输…" action:@selector(sendFileFromPanel:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:@"同步本地剪贴板" action:@selector(syncClipboard:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:@"刷新画面" action:@selector(refreshStream:) keyEquivalent:@""] setTarget:gController];
        NSMenuItem *powerSubItem = [[NSMenuItem alloc] initWithTitle:@"远端电源" action:nil keyEquivalent:@""];
        NSMenu *powerSubMenu = [[NSMenu alloc] initWithTitle:@"远端电源"];
        [[powerSubMenu addItemWithTitle:@"锁屏" action:@selector(powerLock:) keyEquivalent:@""] setTarget:gController];
        [[powerSubMenu addItemWithTitle:@"睡眠" action:@selector(powerSleep:) keyEquivalent:@""] setTarget:gController];
        [[powerSubMenu addItemWithTitle:@"重启…" action:@selector(powerRestart:) keyEquivalent:@""] setTarget:gController];
        [[powerSubMenu addItemWithTitle:@"关机…" action:@selector(powerShutdown:) keyEquivalent:@""] setTarget:gController];
        [powerSubItem setSubmenu:powerSubMenu];
        [actMenu addItem:powerSubItem];
        [actMenu addItem:[NSMenuItem separatorItem]];
        [[actMenu addItemWithTitle:@"切换全屏" action:@selector(toggleFullscreen:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:@"显示/隐藏性能指标" action:@selector(toggleMetrics:) keyEquivalent:@""] setTarget:gController];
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
        CGFloat rightW = 588.0;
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

        NSMenu *actionsMenu = [[NSMenu alloc] initWithTitle:@"操作"];
        [[actionsMenu addItemWithTitle:@"发送 Ctrl+Alt+Del" action:@selector(sendCtrlAltDel:) keyEquivalent:@""] setTarget:gController];
        [[actionsMenu addItemWithTitle:@"发送 Ctrl+Shift+Esc (任务管理器)" action:@selector(sendCtrlShiftEsc:) keyEquivalent:@""] setTarget:gController];
        [[actionsMenu addItemWithTitle:@"发送 Win+D (显示桌面)" action:@selector(sendWinD:) keyEquivalent:@""] setTarget:gController];
        [[actionsMenu addItemWithTitle:@"发送 Alt+Tab (切换窗口)" action:@selector(sendAltTab:) keyEquivalent:@""] setTarget:gController];
        [actionsMenu addItem:[NSMenuItem separatorItem]];
        NSMenuItem *popLock = [actionsMenu addItemWithTitle:@"锁定/解锁鼠标 (Ctrl+Option+L)" action:@selector(toggleCursorLock:) keyEquivalent:@""];
        popLock.tag = 101;
        popLock.target = gController;
        NSMenuItem *popRemoteCur = [actionsMenu addItemWithTitle:@"远端光标模式 (防双鼠标)" action:@selector(toggleRemoteCursorMode:) keyEquivalent:@""];
        popRemoteCur.tag = 102;
        popRemoteCur.target = gController;
        NSMenuItem *popChroma444 = [actionsMenu addItemWithTitle:@"4:4:4 清晰文字模式" action:@selector(toggleChroma444Mode:) keyEquivalent:@""];
        popChroma444.tag = 103;
        popChroma444.target = gController;
        [actionsMenu addItem:[NSMenuItem separatorItem]];
        NSMenuItem *popPriv = [actionsMenu addItemWithTitle:@"远端隐私黑屏" action:@selector(togglePrivacyBlackout:) keyEquivalent:@""];
        popPriv.tag = 104;
        popPriv.target = gController;
        NSMenuItem *popSwap = [actionsMenu addItemWithTitle:@"Cmd / Ctrl 键互换" action:@selector(toggleCmdCtrlSwap:) keyEquivalent:@""];
        popSwap.tag = 105;
        popSwap.target = gController;
        [[actionsMenu addItemWithTitle:@"匹配本地分辨率" action:@selector(matchLocalResolution:) keyEquivalent:@""] setTarget:gController];
        [[actionsMenu addItemWithTitle:@"恢复远端分辨率" action:@selector(restoreRemoteResolution:) keyEquivalent:@""] setTarget:gController];
        [[actionsMenu addItemWithTitle:@"一键截图 (存至桌面并复制)" action:@selector(takeScreenshot:) keyEquivalent:@""] setTarget:gController];
        [[actionsMenu addItemWithTitle:@"性能监控面板 (⌘⇧I)" action:@selector(toggleMetricsOverlay:) keyEquivalent:@""] setTarget:gController];
        [[actionsMenu addItemWithTitle:@"文件传输…" action:@selector(sendFileFromPanel:) keyEquivalent:@""] setTarget:gController];
        [[actionsMenu addItemWithTitle:@"同步本地剪贴板" action:@selector(syncClipboard:) keyEquivalent:@""] setTarget:gController];
        [[actionsMenu addItemWithTitle:@"刷新画面" action:@selector(refreshStream:) keyEquivalent:@""] setTarget:gController];
        [actionsMenu addItem:[NSMenuItem separatorItem]];
        NSMenuItem *popPowerItem = [[NSMenuItem alloc] initWithTitle:@"远端电源" action:nil keyEquivalent:@""];
        NSMenu *popPowerMenu = [[NSMenu alloc] initWithTitle:@"远端电源"];
        [[popPowerMenu addItemWithTitle:@"锁屏" action:@selector(powerLock:) keyEquivalent:@""] setTarget:gController];
        [[popPowerMenu addItemWithTitle:@"睡眠" action:@selector(powerSleep:) keyEquivalent:@""] setTarget:gController];
        [[popPowerMenu addItemWithTitle:@"重启…" action:@selector(powerRestart:) keyEquivalent:@""] setTarget:gController];
        [[popPowerMenu addItemWithTitle:@"关机…" action:@selector(powerShutdown:) keyEquivalent:@""] setTarget:gController];
        [popPowerItem setSubmenu:popPowerMenu];
        [actionsMenu addItem:popPowerItem];
        gController.actionsMenu = actionsMenu;

        NSButton *bAct = makeChromeBtn(@"操作 ▾", NSMakeRect(272, 7, 72, 26), gController, @selector(showActionsMenu:));
        bAct.toolTip = @"快捷键、鼠标模式、剪贴板与刷新画面";
        NSButton *bClip = makeChromeBtn(@"文件", NSMakeRect(350, 7, 72, 26), gController, @selector(sendFileFromPanel:));
        bClip.toolTip = @"打开双栏文件传输窗口";
        [rightGroup addSubview:bClip];
        NSButton *sound = makeChromeBtn(@"声音", NSMakeRect(428, 7, 60, 26), gController, @selector(toggleAudio:));
        sound.tag = audio_enabled;
        gController.soundButton = sound;
        sound.toolTip = audio_enabled ? @"已开启，等待远端音频" : @"点击开启远端声音";
        [rightGroup addSubview:sound];
        NSButton *bFull = makeChromeBtn(@"全屏", NSMakeRect(494, 7, 42, 26), gController, @selector(toggleFullscreen:));
        NSButton *bDisc = makeChromeBtn(@"断开", NSMakeRect(542, 7, 46, 26), gController, @selector(disconnectAndClose:));
        [gController.actionButtons addObjectsFromArray:@[bAct, bClip, bFull]];
        gController.disconnectButton = bDisc;
        [rightGroup addSubview:bAct];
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

        XDeskPassthroughBox *metricsBox = [[XDeskPassthroughBox alloc] initWithFrame:NSMakeRect(14, videoView.bounds.size.height - 134, 300, 120)];
        metricsBox.wantsLayer = YES;
        CGColorRef mBg = CGColorCreateGenericRGB(0.06, 0.06, 0.08, 0.84);
        CGColorRef mBd = CGColorCreateGenericRGB(1.0, 1.0, 1.0, 0.14);
        metricsBox.layer.backgroundColor = mBg;
        metricsBox.layer.borderColor = mBd;
        metricsBox.layer.borderWidth = 1.0;
        metricsBox.layer.cornerRadius = 8.0;
        CGColorRelease(mBg);
        CGColorRelease(mBd);
        metricsBox.autoresizingMask = NSViewMaxXMargin | NSViewMinYMargin;
        metricsBox.hidden = YES;
        NSTextField *mLabel = [NSTextField wrappingLabelWithString:@"等待性能数据…"];
        mLabel.font = [NSFont monospacedSystemFontOfSize:11.0 weight:NSFontWeightRegular];
        mLabel.textColor = [NSColor colorWithSRGBRed:0.88 green:0.95 blue:0.90 alpha:1.0];
        mLabel.backgroundColor = [NSColor clearColor];
        mLabel.bordered = NO;
        mLabel.editable = NO;
        mLabel.selectable = NO;
        mLabel.frame = NSMakeRect(10, 8, 280, 104);
        [metricsBox addSubview:mLabel];
        [videoView addSubview:metricsBox];
        gController.metricsOverlay = metricsBox;
        gController.metricsLabel = mLabel;

        [win makeFirstResponder:videoView];
        [win makeKeyAndOrderFront:nil];
        [NSApp activateIgnoringOtherApps:YES];
        [NSApp run];
    }
}

void xdesk_viewer_enqueue_frame(const uint8_t *data, int len, int is_hevc) {
    if (!gController || !gController.videoView || !data || len <= 0) return;
    @autoreleasepool {
        NSData *copied = [NSData dataWithBytes:data length:(NSUInteger)len];
        [gController.videoView enqueueAnnexB:copied isHEVC:(is_hevc != 0)];
    }
}

void xdesk_viewer_set_status(const char *status_text, const char *stats_text) {
    @autoreleasepool {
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
}

void xdesk_viewer_set_cursor_shape(const char *shape) {
    @autoreleasepool {
        NSString *s = shape ? [NSString stringWithUTF8String:shape] : @"default";
        dispatch_async(dispatch_get_main_queue(), ^{
            if (gController && gController.videoView) {
                [gController.videoView applyRemoteCursorShape:s];
            }
        });
    }
}

void xdesk_viewer_set_cursor_image(const char *png_base64, int hot_x, int hot_y) {
    if (!png_base64 || png_base64[0] == '\0') return;
    @autoreleasepool {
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
                    [[gController.videoView effectiveVideoCursor] set];
                }
            }
        });
    }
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

void xdesk_viewer_open_file_manager(const char *url_str, const char *title_str) {
    NSString *urlString = url_str ? [NSString stringWithUTF8String:url_str] : @"";
    NSString *winTitle = title_str ? [NSString stringWithUTF8String:title_str] : @"XDesk 文件传输";
    if (!urlString.length) return;
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!gController) return;
        if (!gController.fileManagerWindow) {
            NSRect frame = NSMakeRect(0, 0, 980, 660);
            NSWindowStyleMask mask = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable;
            NSWindow *fmWin = [[NSWindow alloc] initWithContentRect:frame styleMask:mask backing:NSBackingStoreBuffered defer:NO];
            fmWin.title = winTitle;
            fmWin.minSize = NSMakeSize(760, 480);
            fmWin.releasedWhenClosed = NO;
            fmWin.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
            fmWin.backgroundColor = [NSColor colorWithSRGBRed:0.035 green:0.035 blue:0.043 alpha:1.0];
            [fmWin center];

            WKWebViewConfiguration *cfg = [[WKWebViewConfiguration alloc] init];
            WKWebView *wv = [[WKWebView alloc] initWithFrame:fmWin.contentView.bounds configuration:cfg];
            wv.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
            [wv setValue:@NO forKey:@"drawsBackground"];
            [fmWin.contentView addSubview:wv];

            gController.fileManagerWindow = fmWin;
            gController.fileManagerWebView = wv;

            NSURL *nsURL = [NSURL URLWithString:urlString];
            if (nsURL) {
                [wv loadRequest:[NSURLRequest requestWithURL:nsURL]];
            }
        } else {
            gController.fileManagerWindow.title = winTitle;
        }
        [gController.fileManagerWindow makeKeyAndOrderFront:nil];
        [NSApp activateIgnoringOtherApps:YES];
    });
}

void xdesk_viewer_stop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gController && gController.fileManagerWindow) {
            [gController.fileManagerWindow close];
        }
        [NSApp terminate:nil];
    });
}

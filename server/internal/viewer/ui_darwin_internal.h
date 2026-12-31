#ifndef XDESK_VIEWER_UI_DARWIN_INTERNAL_H
#define XDESK_VIEWER_UI_DARWIN_INTERNAL_H

#import <Cocoa/Cocoa.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <QuartzCore/QuartzCore.h>
#import <VideoToolbox/VideoToolbox.h>
#include <stdint.h>

// Anchor the two toolbar groups to each other even when the window controls
// disappear or a different set of FPS buttons changes the right group's width.
static inline NSRect xdeskLeftGroupFrame(CGFloat rightX, CGFloat height, BOOL fullscreen) {
    CGFloat left = fullscreen ? 16 : 78;
    return NSMakeRect(left, 0, MAX(0, rightX - 8 - left), height);
}

static inline CGFloat xdeskDeviceNameWidth(CGFloat room, CGFloat preferred, BOOL displays) {
    CGFloat reserved = 8 + 96 + (displays ? 24 + 8 : 0);
    return MIN(preferred, MAX(44, room - reserved));
}

// The exit margin keeps the bar visible without stealing movement from the video.
static inline BOOL xdeskToolbarMotion(CGFloat fromTop, CGFloat height, BOOL *hidden) {
    if (fromTop < 0) return NO;
    if (fromTop <= 4) *hidden = NO;
    if (fromTop > height + 8) *hidden = YES;
    return !*hidden && fromTop < height;
}

static inline CGFloat xdeskMetricsPanelY(CGFloat videoHeight, CGFloat panelHeight, CGFloat barHeight,
                                         BOOL fullscreen, BOOL hidden) {
    return MAX(0, videoHeight - panelHeight - 14 - (fullscreen && !hidden ? barHeight : 0));
}

static inline CGFloat xdeskMetricsFallbackHeight(BOOL hasFallback) {
    return hasFallback ? 16.0 : 0.0;
}

static inline CGFloat xdeskMetricsPanelHeight(BOOL hasFallback) {
    return 284.0 + xdeskMetricsFallbackHeight(hasFallback);
}

static inline NSRect xdeskMetricsChartRect(NSSize size, CGFloat pad, CGFloat chartTop, BOOL hasFallback) {
    CGFloat top = chartTop + xdeskMetricsFallbackHeight(hasFallback);
    return NSMakeRect(pad, top, MAX(0, size.width - 2 * pad), MAX(0, size.height - top - 10.0));
}

static inline void xdeskMetricsBadges(CGFloat right, CGFloat titleRight, CGFloat codecWidth,
                                       CGFloat modeWidth, NSRect *codec, NSRect *mode) {
    CGFloat available = MAX(0, right - titleRight - 8 - 6);
    CGFloat cw = MIN(MAX(0, available - 44), MAX(36, ceil(codecWidth) + 12));
    CGFloat mw = MIN(MIN(110, available - cw), MAX(44, ceil(modeWidth) + 14));
    *codec = NSMakeRect(right - cw, 7, cw, 18);
    *mode = NSMakeRect(right - cw - 6 - mw, 7, mw, 18);
}

@class AVSampleBufferDisplayLayer, XDeskDecodeRoute;

@interface XDeskVideoView : NSView
@property (nonatomic, strong) CALayer *videoLayer;
@property (nonatomic, assign) int videoRotation;
@property (nonatomic, assign) VTDecompressionSessionRef vtSession;
@property (nonatomic, assign) CVPixelBufferRef latestPixelBuffer;
@property (nonatomic, assign) BOOL awaitingIDR;
@property (nonatomic, assign) int consecutiveDecodeErrors;
@property (nonatomic, assign) int videoWidth;
@property (nonatomic, assign) int videoHeight;
@property (nonatomic, assign) CMVideoFormatDescriptionRef formatDesc;
@property (nonatomic, strong) NSData *cachedVPS;
@property (nonatomic, strong) NSData *cachedSPS;
@property (nonatomic, strong) NSData *cachedPPS;
@property (nonatomic, assign) int decodedFormat;
@property (nonatomic, strong) NSData *cachedAV1Config;
@property (nonatomic, strong) AVSampleBufferDisplayLayer *hdrLayer;
@property (nonatomic, strong) id hdrImageFormat;
@property (nonatomic, strong) dispatch_queue_t decodeQueue;
@property (atomic, strong) XDeskDecodeRoute *frameRoute; // newest submitted route
@property (nonatomic, strong) XDeskDecodeRoute *decoderRoute; // decode queue only
@property (nonatomic, assign) NSEventModifierFlags lastFlags;
@property (nonatomic, strong) NSTrackingArea *trackingArea;
@property (nonatomic, strong) NSCursor *remoteCursor;
@property (nonatomic, assign) BOOL pointerInside;
@property (nonatomic, assign) BOOL cursorLocked;
@property (nonatomic, copy) void (^cursorLockChanged)(void);
@property (nonatomic, copy) BOOL (^revealToolbar)(NSPoint location);
@property (nonatomic, assign) BOOL cursorHidden;
@property (nonatomic, assign) BOOL remoteCursorMode;
@property (nonatomic, assign) BOOL suppressVideoCursor;
@property (nonatomic, assign) BOOL viewOnly;
@property (nonatomic, assign) NSInteger mouseMode;
@property (nonatomic, assign) BOOL remoteWantsLock;
- (NSCursor *)effectiveVideoCursor;
- (void)refreshVideoCursor;
- (void)applyRemoteCursorShape:(NSString *)shape;
- (void)setCursorLockState:(BOOL)locked;
- (void)applyRemoteCursorLock:(BOOL)locked x:(int)x y:(int)y;
- (void)applyMouseMode:(NSInteger)mode;
- (void)applyVideoRotation:(int)degrees;
- (void)updateVideoLayerLayout;
@end

@interface XDeskVideoView (Decode)
- (void)enqueueFrame:(NSData *)data owner:(uint64_t)owner independent:(BOOL)independent format:(int)format config:(NSData *)config width:(int)width height:(int)height;
- (void)rebuildVTSession;
@end

uint16_t macKeyCodeToWindowsVK(unsigned short kc);
NSCursor *cursorForRemoteShape(NSString *shape);
BOOL isDarkAppearance(void);
void xdeskSetChromeBackground(NSView *view, CGColorRef color);
void xdeskAnimatePanelEntry(NSView *view);
void xdeskAnimatePress(NSView *view);
@interface XDeskChromePill : NSView
@property (nonatomic, readonly) NSView *statusDot;
@property (nonatomic, readonly) NSTextField *label;
@property (nonatomic, readonly) NSImageView *infoIcon;
- (void)fitAtX:(CGFloat)x availableWidth:(CGFloat)available;
@end
void styleSegmentButton(NSButton *btn, BOOL active, BOOL dark);
void styleActionButton(NSButton *btn, BOOL danger, BOOL dark);
void styleToggleButton(NSButton *btn, BOOL active, BOOL dark);
NSTextField *makeHudTextField(NSString *text, CGFloat size, NSColor *color);
NSButton *makeChromeBtn(NSString *title, NSRect frame, id target, SEL action);
void applyXDeskAppIcon(void);

@interface XDeskMenuItemSpec : NSObject
@property (nonatomic, copy) NSString *title;
@property (nonatomic, copy) NSString *hint;
@property (nonatomic, assign) BOOL checked;
@property (nonatomic, assign) BOOL danger;
@property (nonatomic, assign) BOOL isSeparator;
@property (nonatomic, assign) BOOL isHeader;
@property (nonatomic, copy) void (^handler)(void);
+ (instancetype)itemWithTitle:(NSString *)title hint:(NSString *)hint checked:(BOOL)checked danger:(BOOL)danger handler:(void (^)(void))handler;
+ (instancetype)separator;
+ (instancetype)header:(NSString *)title;
@end

void xdeskShowShadcnMenu(NSWindow *parentWindow, NSView *anchorView, NSArray<XDeskMenuItemSpec *> *items);
void xdeskShowShadcnSubmenu(NSWindow *parentWindow, NSView *anchorView, NSArray<XDeskMenuItemSpec *> *items);
void xdeskDismissShadcnMenu(void);
void xdeskDismissShadcnConfirm(void);
BOOL xdeskShadcnConfirmVisible(void);
BOOL xdeskShadcnMenuContainsPointer(void);
void xdeskShowShadcnConfirm(NSWindow *parentWindow, NSString *title, NSString *message, NSString *confirmTitle, BOOL danger, void (^onConfirm)(void));
void xdeskShowShadcnConfirmDefaultCancel(NSWindow *parentWindow, NSString *title, NSString *message, NSString *cancelTitle, NSString *confirmTitle, void (^onCancel)(void), void (^onConfirm)(void));

@interface XDeskMetricsCardView : NSView
- (void)updateWithJSON:(NSString *)jsonStr videoWidth:(int)vw videoHeight:(int)vh hdr10:(BOOL)hdr10;
- (CGFloat)preferredHeight;
@end

extern NSInteger xdeskLastSyncedChangeCount;
BOOL xdeskSendPasteboardTextForce(BOOL force);
BOOL xdeskSendPasteboardText(void);

#endif

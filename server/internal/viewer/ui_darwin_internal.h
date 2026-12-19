#ifndef XDESK_VIEWER_UI_DARWIN_INTERNAL_H
#define XDESK_VIEWER_UI_DARWIN_INTERNAL_H

#import <Cocoa/Cocoa.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <QuartzCore/QuartzCore.h>
#import <VideoToolbox/VideoToolbox.h>
#include <stdint.h>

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
@property (nonatomic, assign) BOOL remoteCursorMode;
@property (nonatomic, assign) NSInteger mouseMode;
@property (nonatomic, assign) BOOL remoteWantsLock;
- (void)applyRemoteCursorShape:(NSString *)shape;
- (void)setCursorLockState:(BOOL)locked;
- (void)applyMouseMode:(NSInteger)mode;
- (void)applyVideoRotation:(int)degrees;
- (void)updateVideoLayerLayout;
@end

@interface XDeskVideoView (Decode)
- (void)enqueueAnnexB:(NSData *)data isHEVC:(BOOL)isHEVC;
- (void)rebuildVTSession;
@end

uint16_t macKeyCodeToWindowsVK(unsigned short kc);
NSCursor *cursorForRemoteShape(NSString *shape);
BOOL isDarkAppearance(void);
void styleSegmentButton(NSButton *btn, BOOL active, BOOL dark);
void styleActionButton(NSButton *btn, BOOL danger, BOOL dark);
void styleToggleButton(NSButton *btn, BOOL active, BOOL dark);
NSTextField *makeHudTextField(NSString *text, CGFloat size, NSColor *color);
NSButton *makeChromeBtn(NSString *title, NSRect frame, id target, SEL action);
void applyXDeskAppIcon(void);

#endif

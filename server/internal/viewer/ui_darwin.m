#import "locale_darwin.h"
#import "ui_darwin.h"
#import "ui_darwin_internal.h"

#import <Carbon/Carbon.h>
#import <Cocoa/Cocoa.h>

#import <CoreImage/CoreImage.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <IOSurface/IOSurface.h>
#import <QuartzCore/QuartzCore.h>
#import <VideoToolbox/VideoToolbox.h>
#include <stdlib.h>
#include <string.h>

@interface XDeskPassthroughBox : NSVisualEffectView
@end

@implementation XDeskPassthroughBox
- (instancetype)initWithFrame:(NSRect)frame {
    self = [super initWithFrame:frame];
    if (self) {
        self.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
        self.material = NSVisualEffectMaterialHUDWindow;
        self.blendingMode = NSVisualEffectBlendingModeWithinWindow;
        self.state = NSVisualEffectStateActive;
        self.wantsLayer = YES;
        self.layer.masksToBounds = YES;
    }
    return self;
}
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





@interface XDeskDisplayTabCell : NSButtonCell
@property (nonatomic) BOOL reserveClose;
@end
@implementation XDeskDisplayTabCell
- (NSRect)drawTitle:(NSAttributedString *)title withFrame:(NSRect)frame inView:(NSView *)view {
    if (self.reserveClose) frame.size.width = MAX(0, frame.size.width - 16);
    return [super drawTitle:title withFrame:frame inView:view];
}
@end

@interface XDeskDisplayTabButton : NSButton
@property (nonatomic) uint32_t displayID;
@property (nonatomic, weak) NSView *toolbar;
@property (nonatomic, strong) NSButton *closeButton;
@property (nonatomic, strong) NSTrackingArea *hoverArea;
@property (nonatomic) BOOL removable;
@property (nonatomic) BOOL activeTab;
@property (nonatomic) BOOL hovered;
@end

@implementation XDeskDisplayTabButton
+ (Class)cellClass { return XDeskDisplayTabCell.class; }
- (void)updateCloseButton {
    self.closeButton.hidden = !self.removable || (!self.activeTab && !self.hovered);
    ((XDeskDisplayTabCell *)self.cell).reserveClose = self.removable;
    [self setNeedsDisplay:YES];
}
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (self.hoverArea) [self removeTrackingArea:self.hoverArea];
    self.hoverArea = [[NSTrackingArea alloc] initWithRect:NSZeroRect
        options:NSTrackingMouseEnteredAndExited | NSTrackingActiveInKeyWindow | NSTrackingInVisibleRect
        owner:self userInfo:nil];
    [self addTrackingArea:self.hoverArea];
}
- (void)mouseEntered:(NSEvent *)event { self.hovered = YES; [self updateCloseButton]; }
- (void)mouseExited:(NSEvent *)event { self.hovered = NO; [self updateCloseButton]; }
- (void)rightMouseDown:(NSEvent *)event {
    [NSApp sendAction:@selector(showDisplayTabMenu:) to:self.target from:self];
}
- (void)rightMouseUp:(NSEvent *)event {}
- (void)mouseDown:(NSEvent *)initial {
    if ((initial.modifierFlags & NSEventModifierFlagControl) != 0) {
        [self rightMouseDown:initial];
        return;
    }
    NSWindow *window = self.window;
    if (!window) return;
    NSPoint start = initial.locationInWindow;
    NSEventMask mask = NSEventMaskLeftMouseDragged | NSEventMaskLeftMouseUp;
    BOOL tearOff = NO;
    for (;;) {
        NSEvent *event = [window nextEventMatchingMask:mask];
        if (!event) break;
        NSPoint point = event.locationInWindow;
        NSPoint toolbarPoint = [self.toolbar convertPoint:point fromView:nil];
        tearOff = !NSPointInRect(toolbarPoint, self.toolbar.bounds) &&
            hypot(point.x - start.x, point.y - start.y) >= 48.0;
        if (event.type == NSEventTypeLeftMouseUp) {
            [[NSCursor arrowCursor] set];
            if (tearOff) xdeskViewerOpenDisplay(self.displayID);
            else [self performClick:self];
            break;
        }
        [(tearOff ? [NSCursor closedHandCursor] : [NSCursor arrowCursor]) set];
    }
}
@end

@interface XDeskViewerController : NSObject <NSWindowDelegate, NSMenuDelegate>
@property (nonatomic, strong) NSWindow *window;
@property (nonatomic, strong) XDeskVideoView *videoView;
@property (nonatomic, strong) XDeskTitleBar *titleBar;
@property (nonatomic, strong) XDeskPassthroughBox *toolbarBackdrop;
@property (nonatomic, assign) BOOL fullscreenHUD;
@property (nonatomic, strong) NSView *titleSeparator;
@property (nonatomic, strong) NSView *leftGroup;
@property (nonatomic, strong) NSView *rightGroup;
@property (nonatomic, strong) NSTextField *devLabel;
@property (nonatomic) CGFloat preferredDeviceWidth;
@property (nonatomic, strong) NSView *displayTabs;
@property (nonatomic) BOOL canAddDisplay;
@property (nonatomic, copy) NSArray *creationPresets;
@property (nonatomic, copy) NSArray *creationModes;
@property (nonatomic, strong) NSButton *displayMenu;
@property (nonatomic, strong) NSButton *displayAdd;
@property (nonatomic, copy) NSString *displayBusy;
@property (nonatomic, copy) NSArray *displayItems;
- (void)showCreateModeMenu:(NSView *)anchor;
- (void)showModes:(NSArray *)modes display:(uint32_t)displayID command:(int)command anchor:(NSView *)anchor;

@property (nonatomic, strong) NSView *hudPill;
@property (nonatomic, strong) NSView *statusDot;
@property (nonatomic, strong) NSTextField *hudLabel;
@property (nonatomic, strong) NSTextField *hudChevron;
@property (nonatomic, strong) NSView *qualityTrack;
@property (nonatomic, strong) NSView *fpsTrack;
@property (nonatomic, strong) NSMutableArray<NSButton *> *qualityButtons;
@property (nonatomic, strong) NSMutableArray<NSButton *> *fpsButtons;
@property (nonatomic, strong) NSButton *soundButton;
@property (nonatomic, strong) NSButton *fullscreenButton;
@property (nonatomic, strong) NSMutableArray<NSButton *> *actionButtons;
@property (nonatomic, strong) NSButton *disconnectButton;
@property (nonatomic, strong) XDeskPassthroughBox *statusBanner;
@property (nonatomic, strong) NSTextField *statusLabel;
@property (nonatomic, strong) NSVisualEffectView *streamHint;
@property (nonatomic, copy) NSString *currentQuality;
@property (nonatomic, assign) int currentFPS;
@property (nonatomic, copy) NSString *currentTransportMode;
@property (nonatomic, strong) NSMenu *transportMenu;
@property (nonatomic, strong) NSMenuItem *remoteCursorMenuItem;
@property (nonatomic, assign) BOOL chroma444Mode;
@property (nonatomic, strong) NSMenuItem *chroma444MenuItem;
@property (nonatomic, strong) NSMenu *mouseModeMenu;
@property (nonatomic, strong) NSMenu *clipboardMenu;
@property (nonatomic, strong) NSMenuItem *privacyMenuItem;
@property (nonatomic, assign) BOOL cmdCtrlSwapMode;
@property (nonatomic, strong) NSMenuItem *cmdCtrlSwapMenuItem;
@property (nonatomic, strong) XDeskMetricsCardView *metricsOverlay;
@property (nonatomic, strong) XDeskPassthroughBox *metricsPanel;
@end



@implementation XDeskViewerController
- (BOOL)darkChrome {
    return self.fullscreenHUD || isDarkAppearance();
}

- (void)applyTitleBarTheme {
    BOOL dark = self.darkChrome;
    if (self.titleBar) {
        self.toolbarBackdrop.hidden = !self.fullscreenHUD;
        CGColorRef barBg = dark
            ? CGColorCreateGenericRGB(0.094, 0.094, 0.106, self.fullscreenHUD ? 0.0 : 1.0)
            : CGColorCreateGenericRGB(1.0, 1.0, 1.0, 1.0); // #FFFFFF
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
    self.displayTabs.layer.backgroundColor = trackBg;
    if (self.qualityTrack) self.qualityTrack.layer.backgroundColor = trackBg;
    if (self.fpsTrack) self.fpsTrack.layer.backgroundColor = trackBg;
    CGColorRelease(trackBg);

    [self refreshHudSelections];
    for (NSButton *btn in self.actionButtons) {
        if (btn.action != @selector(openFileManager:)) styleActionButton(btn, NO, dark);
    }
    [self refreshViewModeButton];
    [self refreshActionsButton];
    if (self.soundButton) {
        styleToggleButton(self.soundButton, self.soundButton.tag != 0, dark);
    }
    if (self.disconnectButton) {
        styleActionButton(self.disconnectButton, YES, dark);
    }
}

- (void)refreshHudSelections {
    BOOL dark = self.darkChrome;
    styleSegmentButton(self.displayMenu, NO, dark);
    styleSegmentButton(self.displayAdd, NO, dark);
    for (NSView *view in self.displayTabs.subviews) {
        if (![view isKindOfClass:XDeskDisplayTabButton.class]) continue;
        XDeskDisplayTabButton *button = (XDeskDisplayTabButton *)view;
        button.activeTab = [self.displayItems[button.tag][@"active"] boolValue];
        styleSegmentButton(button, button.activeTab, dark);
        styleSegmentButton(button.closeButton, NO, dark);
        [button updateCloseButton];
    }
    NSArray<NSString *> *qualKeys = @[@"eco", @"balanced", @"original"];
    for (NSUInteger i = 0; i < self.qualityButtons.count && i < qualKeys.count; i++) {
        styleSegmentButton(self.qualityButtons[i], [self.currentQuality isEqualToString:qualKeys[i]], dark);
    }
    for (NSButton *button in self.fpsButtons) {
        styleSegmentButton(button, self.currentFPS == button.tag, dark);
    }
}

- (void)layoutHudPill {
    if (!self.hudPill || !self.hudLabel || !self.leftGroup) return;
    if (self.rightGroup) {
        self.leftGroup.frame = xdeskLeftGroupFrame(NSMinX(self.rightGroup.frame), NSHeight(self.titleBar.bounds),
                                                  self.fullscreenHUD);
    }
    NSInteger count = 0;
    BOOL managed = NO;
    for (NSDictionary *item in self.displayItems) {
        if (![item[@"hidden"] boolValue]) count++;
        if ([item[@"managed"] boolValue]) managed = YES;
    }
    NSInteger hidden = self.displayItems.count - count;
    BOOL hasAdd = self.canAddDisplay || self.displayBusy.length;
    BOOL show = self.displayItems.count > 1 || hasAdd || managed;
    NSRect name = self.devLabel.frame;
    name.size.width = xdeskDeviceNameWidth(NSWidth(self.leftGroup.bounds), self.preferredDeviceWidth, show);
    self.devLabel.frame = name;
    CGFloat tabX = NSMaxX(name) + 8;
    CGFloat available = MAX(0, NSWidth(self.leftGroup.bounds) - tabX);
    // Collapse tabs to the display menu before losing the transport control.
    if (show && available >= 24 + 8 + 96) available -= 8 + 96;
    CGFloat extra = hasAdd ? 54 : 30;
    BOOL compact = available < count * 38 + extra;
    CGFloat tabW = show ? MIN(available, compact ? 100 : count * 108 + extra) : 0;
    self.displayTabs.hidden = !show || tabW < 24;
    self.displayTabs.frame = NSMakeRect(tabX, 7, tabW, 26);
    CGFloat step = count > 0 && !compact ? (tabW - extra) / count : 0;
    NSString *current = @"";
    NSInteger index = 0;
    for (NSView *view in self.displayTabs.subviews) {
        if (![view isKindOfClass:XDeskDisplayTabButton.class]) continue;
        XDeskDisplayTabButton *btn = (XDeskDisplayTabButton *)view;
        NSDictionary *item = self.displayItems[btn.tag];
        btn.hidden = compact || [item[@"hidden"] boolValue];
        if (!btn.hidden) {
            btn.frame = NSMakeRect(3 + step * index++, 3, step - 2, 20);
            btn.closeButton.frame = NSMakeRect(MAX(0, step - 20), 1, 16, 18);
        } else {
            btn.hovered = NO;
            [btn updateCloseButton];
        }
        if ([item[@"active"] boolValue]) current = item[@"name"];
    }
    NSString *chevron = hidden ? @"• ▾" : @"▾";
    self.displayMenu.title = compact ? [NSString stringWithFormat:@"%@ %@", self.displayBusy.length ? @"…" : chevron, current] : chevron;
    self.displayMenu.frame = NSMakeRect(compact ? 3 : MAX(3, tabW - 27), 3, compact ? MAX(0, tabW - 6) : 24, 20);
    NSString *menuTip = XDText(@"选择显示器或在新窗口打开", @"Select a display or open in a new window");
    if (hidden) menuTip = [menuTip stringByAppendingFormat:XDText(@" · 有 %ld 块屏幕已隐藏", @" · %ld hidden displays"), (long)hidden];
    if (self.displayBusy.length) menuTip = [menuTip stringByAppendingFormat:@" · %@", self.displayBusy];
    self.displayMenu.toolTip = menuTip;
    self.displayAdd.hidden = compact || !hasAdd;
    self.displayAdd.enabled = self.canAddDisplay && !self.displayBusy.length;
    self.displayAdd.title = self.displayBusy.length ? @"…" : @"+";
    self.displayAdd.toolTip = self.displayBusy.length ? self.displayBusy : XDText(@"添加无线副屏", @"Add wireless display");
    self.displayAdd.frame = NSMakeRect(MAX(3, tabW - 51), 3, 24, 20);
    CGFloat pillX = tabX + (tabW ? tabW + 8 : 0);
    self.hudPill.hidden = self.leftGroup.bounds.size.width - pillX < 96;
    CGFloat maxW = MAX(96.0, self.leftGroup.bounds.size.width - pillX);
    NSSize fit = [self.hudLabel sizeThatFits:NSMakeSize(MAX(40.0, maxW - 41.0), 16.0)];
    CGFloat pillW = MIN(maxW, MAX(96.0, ceil(fit.width) + 42.0));
    self.hudPill.frame = NSMakeRect(pillX, 7.0, pillW, 26.0);
    self.hudLabel.frame = NSMakeRect(21.0, 5.0, MAX(40.0, pillW - 41.0), 16.0);
    if (self.hudChevron) {
        self.hudChevron.frame = NSMakeRect(pillW - 18.0, 5.0, 12.0, 16.0);
    }
}

- (void)layoutStatusBanner {
    if (!self.statusBanner || !self.videoView) return;
    NSRect vb = self.videoView.bounds;
    CGFloat bw = MIN(500.0, MAX(280.0, vb.size.width - 48.0));
    CGFloat bh = 38.0;
    CGFloat bx = floor((vb.size.width - bw) / 2.0);
    CGFloat by = floor((vb.size.height - bh) / 2.0);
    self.statusBanner.frame = NSMakeRect(bx, by, bw, bh);
    if (self.statusLabel) {
        self.statusLabel.frame = NSMakeRect(12.0, 9.0, MAX(40.0, bw - 24.0), 20.0);
    }
}

- (void)layoutMetricsPanel {
    if (!self.metricsPanel || !self.videoView) return;
    NSRect panel = self.metricsPanel.frame;
    panel.origin.y = xdeskMetricsPanelY(NSHeight(self.videoView.bounds), NSHeight(panel), NSHeight(self.titleBar.frame),
                                       self.fullscreenHUD, self.titleBar.hidden);
    self.metricsPanel.frame = panel;
}

- (void)setFullscreenToolbarHidden:(BOOL)hidden {
    if (self.titleBar.hidden == hidden) return;
    self.titleBar.hidden = hidden;
    [self layoutMetricsPanel];
}

- (void)dismissStreamHint:(id)sender {
    NSVisualEffectView *hint = self.streamHint;
    self.streamHint = nil;
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *context) {
        context.duration = 0.18;
        hint.animator.alphaValue = 0.0;
    } completionHandler:^{
        [hint removeFromSuperview];
    }];
}

- (void)windowDidResize:(NSNotification *)notification {
    [self layoutHudPill];
    [self layoutStatusBanner];
    [self layoutMetricsPanel];
    if (self.window && self.videoView) {
        [self.window invalidateCursorRectsForView:self.videoView];
    }
}

- (void)windowDidMove:(NSNotification *)notification {
    if (self.window && self.videoView) {
        [self.window invalidateCursorRectsForView:self.videoView];
    }
}

- (void)windowWillEnterFullScreen:(NSNotification *)notification {
    self.fullscreenHUD = YES;
    if (self.fullscreenButton) {
        self.fullscreenButton.title = XDText(@"退出全屏", @"Exit full");
        [self applyTitleBarTheme];
    }
    xdeskViewerNotifyStatus((char *)XDString("已进入全屏 · 按 ⌃⌘F 或移至顶部退出", "Full screen · Press ⌃⌘F or move to the top to exit"));
    [self layoutHudPill];
    [self layoutStatusBanner];
}

- (void)windowDidEnterFullScreen:(NSNotification *)notification {
    self.videoView.frame = self.window.contentView.bounds;
    self.titleBar.hidden = YES;
    [self layoutMetricsPanel];
    [self layoutStatusBanner];
    __weak typeof(self) weakSelf = self;
    self.videoView.revealToolbar = ^BOOL(NSPoint location) {
        XDeskViewerController *controller = weakSelf;
        CGFloat fromTop = NSMaxY(controller.window.contentView.bounds) - location.y;
        CGFloat barHeight = NSHeight(controller.titleBar.frame);
        BOOL hidden = controller.titleBar.hidden;
        BOOL consumed = xdeskToolbarMotion(fromTop, barHeight, &hidden);
        [controller setFullscreenToolbarHidden:hidden];
        return consumed;
    };
}

- (void)windowWillExitFullScreen:(NSNotification *)notification {
    self.fullscreenHUD = NO;
    self.videoView.revealToolbar = nil;
    self.titleBar.hidden = NO;
    NSRect bounds = self.window.contentView.bounds;
    bounds.size.height -= NSHeight(self.titleBar.frame);
    self.videoView.frame = bounds;
    [self layoutMetricsPanel];
    if (self.fullscreenButton) {
        self.fullscreenButton.title = XDText(@"全屏", @"Full");
        [self applyTitleBarTheme];
    }
    [self layoutHudPill];
    [self layoutStatusBanner];
}

- (void)windowDidBecomeKey:(NSNotification *)notification {
    xdeskViewerInputFocus(1);
    [self.videoView applyMouseMode:self.videoView.mouseMode];
    xdeskSendPasteboardTextForce(NO);
}

- (void)windowDidResignKey:(NSNotification *)notification {
    xdeskDismissShadcnMenu();
    [self.videoView setCursorLockState:NO];
    self.videoView.lastFlags = 0;
    xdeskViewerInputFocus(0);
}
- (void)windowDidMiniaturize:(NSNotification *)notification {
    [self.videoView setCursorLockState:NO];
    xdeskViewerHidden(1);
}
- (void)windowDidDeminiaturize:(NSNotification *)notification {
    xdeskViewerHidden(0);
}
- (void)saveCurrentWindowGeometry {
    if (!self.window) return;
    BOOL isFS = (self.window.styleMask & NSWindowStyleMaskFullScreen) != 0;
    if (isFS) return;
    NSRect f = self.window.frame;
    if (f.size.width >= 760 && f.size.height >= 460) {
        xdeskViewerSaveWindowState((int)llround(f.origin.x), (int)llround(f.origin.y), (int)llround(f.size.width), (int)llround(f.size.height), self.window.isZoomed ? 1 : 0);
    }
}
- (void)windowWillClose:(NSNotification *)notification {
    [self saveCurrentWindowGeometry];
    xdeskDismissShadcnMenu();
    [self.videoView setCursorLockState:NO];
    xdeskViewerOnWindowClosed();
    [NSApp terminate:nil];
}
- (void)disconnectAndClose:(id)sender {
    [self saveCurrentWindowGeometry];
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
- (void)selectFPS:(id)sender { [self requestQuality:"" fps:(int)[sender tag]]; }
- (void)selectDisplay:(NSButton *)sender {
    if (sender.tag >= self.displayItems.count) return;
    xdeskViewerSelectDisplay([self.displayItems[sender.tag][@"id"] unsignedIntValue]);
    [self.window makeFirstResponder:self.videoView];
}
- (NSDictionary *)displayForID:(uint32_t)displayID {
    for (NSDictionary *item in self.displayItems) {
        if ([item[@"id"] unsignedIntValue] == displayID) return item;
    }
    return nil;
}
- (void)confirmDisplayRemoval:(uint32_t)displayID {
    NSDictionary *item = [self displayForID:displayID];
    if (self.displayBusy.length || ![item[@"removable"] boolValue]) return;
    NSString *title = [NSString stringWithFormat:XDText(@"移除 %@？", @"Remove %@?"), item[@"name"]];
    NSString *message = XDText(@"此屏幕上的窗口将移到主屏或另一块可用屏幕。", @"Windows on this display will move to the primary or another available display.");
    xdeskShowShadcnConfirm(self.window, title, message, XDText(@"移除副屏", @"Remove display"), YES, ^{
        xdeskViewerDisplayCommand(2, displayID, 0, 0, 0);
    });
}
- (void)removeDisplayTab:(NSButton *)sender {
    XDeskDisplayTabButton *tab = (XDeskDisplayTabButton *)sender.superview;
    [self confirmDisplayRemoval:tab.displayID];
}
- (void)addDisplay:(NSButton *)sender { [self showCreateModeMenu:sender]; }
- (void)appendDisplayActions:(NSMutableArray *)items tab:(NSDictionary *)tab anchor:(NSView *)anchor {
    if (!tab) return;
    uint32_t displayID = [tab[@"id"] unsignedIntValue];
    NSInteger visible = 0;
    for (NSDictionary *item in self.displayItems) if (![item[@"hidden"] boolValue]) visible++;
    if (visible > 1) {
        [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"停止观看此屏幕", @"Stop viewing this display")
            hint:nil checked:NO danger:NO handler:^{ xdeskViewerStopViewing(displayID); }]];
    }
    if (self.displayBusy.length || ![tab[@"managed"] boolValue]) return;
    NSArray *modes = [tab[@"modes"] isKindOfClass:NSArray.class] ? tab[@"modes"] : @[];
    if (modes.count) {
        [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"调整分辨率与刷新率", @"Change resolution and refresh rate")
            hint:nil checked:NO danger:NO handler:^{
                dispatch_async(dispatch_get_main_queue(), ^{ [self showModes:modes display:displayID command:1 anchor:anchor]; });
            }]];
    }
    if ([tab[@"removable"] boolValue]) {
        [items addObject:[XDeskMenuItemSpec separator]];
        [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"移除副屏", @"Remove display")
            hint:nil checked:NO danger:YES handler:^{
                dispatch_async(dispatch_get_main_queue(), ^{ [self confirmDisplayRemoval:displayID]; });
            }]];
    }
}
- (void)showDisplayTabMenu:(XDeskDisplayTabButton *)sender {
    NSDictionary *tab = [self displayForID:sender.displayID];
    if (!tab) return;
    uint32_t displayID = sender.displayID;
    NSMutableArray *items = [NSMutableArray arrayWithObject:[XDeskMenuItemSpec header:tab[@"name"]]];
    if (self.displayBusy.length) [items addObject:[XDeskMenuItemSpec header:self.displayBusy]];
    if (self.displayItems.count > 1) {
        [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"在新窗口打开", @"Open in new window")
            hint:@"↗" checked:NO danger:NO handler:^{ xdeskViewerOpenDisplay(displayID); }]];
    }
    [self appendDisplayActions:items tab:tab anchor:sender];
    if (items.count > 1) xdeskShowShadcnMenu(self.window, sender, items);
}
- (void)showDisplayMenu:(NSButton *)sender {
    NSMutableArray *items = [NSMutableArray array];
    if (self.displayBusy.length) [items addObject:[XDeskMenuItemSpec header:self.displayBusy]];
    NSDictionary *active = nil;
    for (NSDictionary *tab in self.displayItems) {
        uint32_t displayID = [tab[@"id"] unsignedIntValue];
        if ([tab[@"active"] boolValue]) active = tab;
        NSString *title = [tab[@"hidden"] boolValue] ? [XDText(@"恢复观看 · ", @"Resume viewing · ") stringByAppendingString:tab[@"tip"]] : tab[@"tip"];
        [items addObject:[XDeskMenuItemSpec itemWithTitle:title hint:nil
            checked:[tab[@"active"] boolValue] danger:NO handler:^{ xdeskViewerSelectDisplay(displayID); }]];
    }
    if (self.displayItems.count > 1) {
        [items addObject:[XDeskMenuItemSpec header:XDText(@"在新窗口打开", @"Open in new window")]];
        for (NSDictionary *tab in self.displayItems) {
            uint32_t displayID = [tab[@"id"] unsignedIntValue];
            [items addObject:[XDeskMenuItemSpec itemWithTitle:tab[@"tip"] hint:@"↗" checked:NO
                danger:NO handler:^{ xdeskViewerOpenDisplay(displayID); }]];
        }
    }
    if (self.canAddDisplay && !self.displayBusy.length) {
        [items addObject:[XDeskMenuItemSpec separator]];
        [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"添加无线副屏", @"Add wireless display")
            hint:@"+" checked:NO danger:NO handler:^{
                dispatch_async(dispatch_get_main_queue(), ^{ [self showCreateModeMenu:sender]; });
            }]];
    }
    [self appendDisplayActions:items tab:active anchor:sender];
    xdeskShowShadcnMenu(self.window, sender, items);
}
- (void)showCreateModeMenu:(NSView *)anchor {
    if (self.displayBusy.length || !self.canAddDisplay) return;
    NSMutableArray *items = [NSMutableArray arrayWithObjects:
        [XDeskMenuItemSpec header:XDText(@"添加无线副屏", @"Add wireless display")],
        [XDeskMenuItemSpec itemWithTitle:XDText(@"使用被控端默认设置", @"Use host defaults")
            hint:nil checked:NO danger:NO handler:^{ xdeskViewerDisplayCommand(0, 0, 0, 0, 0); }], nil];
    for (NSDictionary *mode in self.creationPresets) {
        int w = [mode[@"width"] intValue], h = [mode[@"height"] intValue], hz = [mode[@"refresh_rate"] intValue];
        NSString *label = [NSString stringWithFormat:@"%d×%d @ %d Hz", w, h, hz];
        [items addObject:[XDeskMenuItemSpec itemWithTitle:label hint:nil checked:NO danger:NO handler:^{
            xdeskViewerDisplayCommand(0, 0, w, h, hz);
        }]];
    }
    if (self.creationModes.count) {
        [items addObject:[XDeskMenuItemSpec separator]];
        [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"更多分辨率…", @"More resolutions…")
            hint:nil checked:NO danger:NO handler:^{
                dispatch_async(dispatch_get_main_queue(), ^{ [self showModes:self.creationModes display:0 command:0 anchor:anchor]; });
            }]];
    }
    xdeskShowShadcnSubmenu(self.window, anchor, items);
}
- (void)showModes:(NSArray *)modes display:(uint32_t)displayID command:(int)command anchor:(NSView *)anchor {
    if (self.displayBusy.length) return;
    NSDictionary *current = command == 1 ? [self displayForID:displayID] : nil;
    NSString *currentSize = current ? [NSString stringWithFormat:@"%@×%@", current[@"width"], current[@"height"]] : nil;
    NSMutableArray *sizes = [NSMutableArray array];
    NSMutableDictionary<NSString *, NSMutableArray *> *rates = [NSMutableDictionary dictionary];
    for (NSDictionary *mode in modes) {
        NSString *size = [NSString stringWithFormat:@"%@×%@", mode[@"width"], mode[@"height"]];
        if (!rates[size]) { rates[size] = [NSMutableArray array]; [sizes addObject:size]; }
        [rates[size] addObject:mode];
    }
    NSMutableArray *items = [NSMutableArray array];
    if (command == 0) {
        [items addObject:[XDeskMenuItemSpec header:XDText(@"添加无线副屏", @"Add wireless display")]];
        [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"使用被控端默认设置", @"Use host defaults")
            hint:nil checked:NO danger:NO handler:^{ xdeskViewerDisplayCommand(0, 0, 0, 0, 0); }]];
    }
    for (NSString *size in sizes) {
        [items addObject:[XDeskMenuItemSpec itemWithTitle:size hint:nil checked:[size isEqualToString:currentSize] danger:NO handler:^{
            dispatch_async(dispatch_get_main_queue(), ^{
                NSMutableArray *refresh = [NSMutableArray array];
                for (NSDictionary *mode in rates[size]) {
                    NSString *hz = [NSString stringWithFormat:@"%@ Hz", mode[@"refresh_rate"]];
                    [refresh addObject:[XDeskMenuItemSpec itemWithTitle:hz hint:nil checked:[size isEqualToString:currentSize] && [mode[@"refresh_rate"] isEqual:current[@"refresh_rate"]] danger:NO handler:^{
                        xdeskViewerDisplayCommand(command, displayID, [mode[@"width"] intValue], [mode[@"height"] intValue], [mode[@"refresh_rate"] intValue]);
                    }]];
                }
                [self showModeItems:refresh anchor:anchor page:0];
            });
        }]];
    }
    [self showModeItems:items anchor:anchor page:0];
}
- (void)showModeItems:(NSArray<XDeskMenuItemSpec *> *)items anchor:(NSView *)anchor page:(NSUInteger)page {
    const NSUInteger pageSize = 8;
    NSUInteger start = page * pageSize;
    if (start >= items.count) return;
    NSUInteger end = MIN(items.count, start + pageSize);
    NSMutableArray *visible = [[items subarrayWithRange:NSMakeRange(start, end - start)] mutableCopy];
    if (page > 0) {
        [visible addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"上一页", @"Previous page") hint:nil checked:NO danger:NO handler:^{
            dispatch_async(dispatch_get_main_queue(), ^{ [self showModeItems:items anchor:anchor page:page-1]; });
        }]];
    }
    if (end < items.count) {
        [visible addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"下一页", @"Next page") hint:nil checked:NO danger:NO handler:^{
            dispatch_async(dispatch_get_main_queue(), ^{ [self showModeItems:items anchor:anchor page:page+1]; });
        }]];
    }
    xdeskShowShadcnSubmenu(self.window, anchor, visible);
}
- (void)toggleAudio:(NSButton *)button {
    button.tag = !button.tag;
    button.toolTip = button.tag ? XDText(@"已开启，等待远端音频", @"Enabled, waiting for remote audio") : XDText(@"点击开启远端声音", @"Enable remote audio");
    [self applyTitleBarTheme];
    xdeskViewerOnAudio((int)button.tag);
}
- (void)selectClipboardMode:(NSMenuItem *)sender {
    if (self.videoView.viewOnly || xdeskViewerFixedShare()) return;
    xdeskViewerSetClipboardMode((int)sender.tag);
    [self.window makeFirstResponder:self.videoView];
}
- (void)showClipboardMenu:(NSView *)anchor {
    if (self.videoView.viewOnly || xdeskViewerFixedShare()) return;
    __weak typeof(self) weakSelf = self;
    int mode = xdeskViewerClipboardMode();
    NSMutableArray *items = [NSMutableArray arrayWithObject:[XDeskMenuItemSpec header:self.clipboardMenu.title]];
    for (NSMenuItem *item in self.clipboardMenu.itemArray) {
        [items addObject:[XDeskMenuItemSpec itemWithTitle:item.title hint:nil checked:item.tag == mode danger:NO handler:^{
            [weakSelf selectClipboardMode:item];
        }]];
    }
    xdeskShowShadcnSubmenu(self.window, anchor, items);
}
- (void)syncClipboard:(id)sender {
    if (self.videoView.viewOnly || xdeskViewerClipboardMode() == XDeskClipOff) return;
    BOOL sent = xdeskSendPasteboardText();
    xdeskViewerNotifyStatus(sent ? (char *)XDString("剪贴板已发送", "Clipboard sent")
        : (char *)XDString("未能发送剪贴板，请检查内容或连接", "Clipboard not sent. Check the content or connection."));
    [self.window makeFirstResponder:self.videoView];
}

- (void)changeMouseMode:(NSInteger)mode {
    if (!self.videoView || self.videoView.viewOnly) return;
    [self.videoView applyMouseMode:mode];
    xdeskViewerOnMouseMode((int)mode);
    for (NSMenuItem *item in self.mouseModeMenu.itemArray) {
        item.state = (item.tag == mode) ? NSControlStateValueOn : NSControlStateValueOff;
    }
    [self.window makeFirstResponder:self.videoView];
}

- (void)toggleCursorLock:(id)sender {
    [self changeMouseMode:self.videoView.cursorLocked ? 2 : 1];
}

- (void)autoMouseMode:(id)sender {
    [self changeMouseMode:0];
}

- (void)refreshActionsButton {
    NSButton *button = self.actionButtons.firstObject;
    if (!button) return;
    BOOL locked = self.videoView.cursorLocked;
    if (locked && self.fullscreenHUD) [self setFullscreenToolbarHidden:YES];
    styleToggleButton(button, locked, self.darkChrome);
    button.toolTip = locked
        ? XDText(@"鼠标已锁定 · ⌃⌥L 解锁", @"Pointer locked · ⌃⌥L to unlock")
        : XDText(@"快捷键、显示、键鼠与电源操作", @"Shortcuts, display, input and power");
}
- (void)refreshViewModeButton {
    if (self.actionButtons.count < 2) return;
    NSButton *button = self.actionButtons[1];
    if (xdeskViewerFixedShare()) {
        self.videoView.viewOnly = YES;
        if (!button.hidden) {
            button.hidden = YES;
            self.qualityTrack.hidden = YES;
            self.fpsTrack.hidden = YES;
            [self resizeRightControl:button width:0];
            [self resizeRightControl:self.fpsTrack width:0];
            [self resizeRightControl:self.qualityTrack width:0];
        }
        return;
    }
    BOOL viewOnly = self.videoView.viewOnly;
    button.title = viewOnly ? XDText(@"仅观看", @"View only") : XDText(@"文件", @"Files");
    button.toolTip = viewOnly ? XDText(@"仅观看 · 点此恢复控制", @"View only · Click to resume control") : XDText(@"打开双栏文件传输窗口", @"Open dual-pane file manager");
    styleToggleButton(button, viewOnly, self.darkChrome);

    [self resizeRightControl:button width:MAX(48, ceil(button.attributedTitle.size.width) + 18)];
}

- (void)resizeRightControl:(NSView *)control width:(CGFloat)width {
    NSRect frame = control.frame;
    CGFloat delta = width - frame.size.width;
    if (delta == 0) return;

    CGFloat previousEnd = NSMaxX(frame);
    frame.size.width = width;
    control.frame = frame;
    for (NSView *view in self.rightGroup.subviews) {
        if (NSMinX(view.frame) < previousEnd) continue;
        NSRect shifted = view.frame;
        shifted.origin.x += delta;
        view.frame = shifted;
    }
    NSRect rightFrame = self.rightGroup.frame;
    rightFrame.origin.x -= delta;
    rightFrame.size.width += delta;
    self.rightGroup.frame = rightFrame;
    [self layoutHudPill];
}

- (void)toggleViewOnly:(id)sender {
    if (!self.videoView || xdeskViewerFixedShare()) return;
    BOOL next = !self.videoView.viewOnly;
    self.videoView.viewOnly = next;
    xdeskViewerSetViewOnly(next ? 1 : 0);
    [self.videoView applyMouseMode:self.videoView.mouseMode];
    [self refreshViewModeButton];
    [self.window invalidateCursorRectsForView:self.videoView];
    if (self.videoView.pointerInside) [self.videoView refreshVideoCursor];
}

- (void)toggleRemoteCursorMode:(NSMenuItem *)sender {
    if (!self.videoView || self.videoView.viewOnly) return;
    BOOL next = !self.videoView.remoteCursorMode;
    self.videoView.suppressVideoCursor = NO;
    self.videoView.remoteCursorMode = next;
    if (self.remoteCursorMenuItem) {
        self.remoteCursorMenuItem.state = next ? NSControlStateValueOn : NSControlStateValueOff;
    }
    xdeskViewerOnRemoteCursor(next ? 1 : 0);
    if (self.window) {
        [self.window invalidateCursorRectsForView:self.videoView];
    }
    if (!self.videoView.cursorLocked && self.videoView.pointerInside && self.window) {
        [self.videoView refreshVideoCursor];
    }
    [self.window makeFirstResponder:self.videoView];
}
- (void)toggleHiddenCursor:(id)sender {
    if (!self.videoView || self.videoView.viewOnly) return;
    self.videoView.suppressVideoCursor = !self.videoView.suppressVideoCursor;
    self.videoView.remoteCursorMode = NO;
    self.remoteCursorMenuItem.state = NSControlStateValueOff;
    xdeskViewerOnRemoteCursor(0);
    [self.window invalidateCursorRectsForView:self.videoView];
    if (!self.videoView.cursorLocked && self.videoView.pointerInside) [self.videoView refreshVideoCursor];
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
- (void)openFileManager:(id)sender {
    if (self.videoView.viewOnly && self.actionButtons.count > 1 && sender == self.actionButtons[1]) {
        [self toggleViewOnly:sender];
        return;
    }
    xdeskViewerOnShortcut((char *)"files");
}
- (void)refreshStream:(id)sender {
    xdeskViewerRefreshStream();
    [self.window makeFirstResponder:self.videoView];
}
- (void)togglePrivacyBlackout:(id)sender {
    if (self.videoView.viewOnly) return;
    xdeskViewerSetPrivacyBlackout(!xdeskViewerPrivacyEnabled());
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
        xdeskViewerNotifyStatus((char *)XDString("暂无可截取的视频画面", "No frame to capture"));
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
                xdeskViewerNotifyStatus((char *)XDString("截图失败", "Screenshot failed"));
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
                xdeskViewerNotifyStatus((char *)XDString("截图编码失败", "Screenshot encoding failed"));
                return;
            }
            NSDateFormatter *df = [NSDateFormatter new];
            df.dateFormat = @"yyyyMMdd_HHmmss.SSS";
            NSString *fileName = [NSString stringWithFormat:@"XDesk_%@.png", [df stringFromDate:[NSDate date]]];
            NSString *desktop = [NSSearchPathForDirectoriesInDomains(NSDesktopDirectory, NSUserDomainMask, YES) firstObject] ?: NSHomeDirectory();
            NSString *dest = [desktop stringByAppendingPathComponent:fileName];
            if (![pngData writeToFile:dest options:NSDataWritingWithoutOverwriting error:nil]) {
                xdeskViewerNotifyStatus((char *)XDString("截图保存失败，请检查桌面写入权限", "Could not save screenshot. Check desktop permissions."));
                return;
            }
            dispatch_async(dispatch_get_main_queue(), ^{
                NSPasteboard *board = NSPasteboard.generalPasteboard;
                [board clearContents];
                BOOL copied = [board setData:pngData forType:NSPasteboardTypePNG];
                NSString *format = copied ? XDText(@"已截图并复制: %@", @"Screenshot copied: %@")
                    : XDText(@"截图已保存，复制失败: %@", @"Screenshot saved, clipboard unavailable: %@");
                NSString *msg = [NSString stringWithFormat:format, fileName];
                xdeskViewerNotifyStatus((char *)msg.UTF8String);
            });
        }
    });
    [self.window makeFirstResponder:self.videoView];
}
- (void)triggerPowerAction:(const char *)action confirmLabel:(NSString *)confirmLabel {
    NSString *actStr = [NSString stringWithUTF8String:action];
    if (confirmLabel.length > 0 && self.window) {
        __weak typeof(self) weakSelf = self;
        xdeskShowShadcnConfirm(
            self.window,
            [NSString stringWithFormat:XDText(@"确认%@远端设备？", @"%@ remote device?"), confirmLabel],
            XDText(@"该操作会立即在远端主机生效，未保存的工作可能会丢失。", @"This takes effect immediately. Unsaved work on the remote device may be lost."),
            [NSString stringWithFormat:XDText(@"立即%@", @"%@ now"), confirmLabel],
            YES,
            ^{
                xdeskViewerPowerAction((char *)actStr.UTF8String);
                [weakSelf.window makeFirstResponder:weakSelf.videoView];
            }
        );
        return;
    }
    xdeskViewerPowerAction((char *)action);
    [self.window makeFirstResponder:self.videoView];
}
- (void)powerLock:(id)sender { [self triggerPowerAction:"lock" confirmLabel:nil]; }
- (void)powerSleep:(id)sender { [self triggerPowerAction:"sleep" confirmLabel:nil]; }
- (void)powerRestart:(id)sender { [self triggerPowerAction:"restart" confirmLabel:XDText(@"重启", @"Restart")]; }
- (void)powerShutdown:(id)sender { [self triggerPowerAction:"shutdown" confirmLabel:XDText(@"关机", @"Shut down")]; }
- (NSArray<XDeskMenuItemSpec *> *)remoteShortcuts {
    char *json = xdeskViewerRemoteShortcuts();
    if (!json) return @[];
    NSData *data = [NSData dataWithBytesNoCopy:json length:strlen(json) freeWhenDone:YES];
    NSArray *items = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    NSMutableArray *actions = [NSMutableArray arrayWithCapacity:items.count];
    for (NSDictionary *item in items) {
        NSString *combo = item[@"Combo"];
        [actions addObject:[XDeskMenuItemSpec itemWithTitle:item[@"Title"] hint:item[@"Hint"] checked:NO danger:NO handler:^{
            xdeskViewerOnShortcut((char *)combo.UTF8String);
        }]];
    }
    return actions;
}

- (void)sendRemoteShortcut:(NSMenuItem *)sender {
    XDeskMenuItemSpec *spec = sender.representedObject;
    if (spec.handler) spec.handler();
    [self.window makeFirstResponder:self.videoView];
}

// The host OS arrives after the application menu is created. Replace only the
// shortcut section on open, preserving the state of the remaining menu items.
- (BOOL)validateMenuItem:(NSMenuItem *)item {
    SEL action = item.action;
    if (xdeskViewerFixedShare() && (action == @selector(toggleChroma444Mode:) ||
        action == @selector(selectFPS:) || action == @selector(selectQualityEco:) ||
        action == @selector(selectQualityBalanced:) || action == @selector(selectQualityOriginal:))) return NO;
    if (action == @selector(selectClipboardMode:)) {
        item.state = item.tag == xdeskViewerClipboardMode() ? NSControlStateValueOn : NSControlStateValueOff;
        return !self.videoView.viewOnly && !xdeskViewerFixedShare();
    }
    if (action == @selector(syncClipboard:)) return xdeskViewerClipboardMode() != XDeskClipOff && !self.videoView.viewOnly;
    if (!self.videoView.viewOnly) return YES;
    return action != @selector(openFileManager:) && action != @selector(sendRemoteShortcut:)
        && action != @selector(toggleCursorLock:) && action != @selector(selectMouseMode:)
        && action != @selector(toggleRemoteCursorMode:) && action != @selector(toggleCmdCtrlSwap:)
        && action != @selector(togglePrivacyBlackout:) && action != @selector(powerLock:)
        && action != @selector(powerSleep:) && action != @selector(powerRestart:) && action != @selector(powerShutdown:);
}

- (void)menuNeedsUpdate:(NSMenu *)menu {
    self.privacyMenuItem.state = xdeskViewerPrivacyEnabled() ? NSControlStateValueOn : NSControlStateValueOff;
    while (menu.numberOfItems && [menu itemAtIndex:0].action == @selector(sendRemoteShortcut:)) {
        [menu removeItemAtIndex:0];
    }
    if (self.videoView.viewOnly) return;
    NSInteger index = 0;
    for (XDeskMenuItemSpec *spec in [self remoteShortcuts]) {
        NSString *label = spec.hint.length ? [NSString stringWithFormat:@"%@ (%@)", spec.title, spec.hint] : spec.title;
        NSMenuItem *item = [menu insertItemWithTitle:label action:@selector(sendRemoteShortcut:) keyEquivalent:@"" atIndex:index++];
        item.target = self;
        item.representedObject = spec;
    }
}

- (void)showActionsMenu:(id)sender {
    NSView *anchor = [sender isKindOfClass:[NSView class]] ? (NSView *)sender : nil;
    if (!anchor || !self.window) return;
    __weak typeof(self) weakSelf = self;
    BOOL locked = self.videoView ? self.videoView.cursorLocked : NO;
    BOOL remoteCur = self.videoView ? self.videoView.remoteCursorMode : NO;
    BOOL metricsOn = self.metricsPanel && !self.metricsPanel.hidden;
    NSMutableArray<XDeskMenuItemSpec *> *items = [NSMutableArray array];
    BOOL fixedShare = xdeskViewerFixedShare();
    if (!fixedShare) [items addObject:[XDeskMenuItemSpec itemWithTitle:self.videoView.viewOnly ? XDText(@"恢复控制", @"Resume control") : XDText(@"仅观看", @"View only")
                                                hint:@"⌃⌥V" checked:self.videoView.viewOnly danger:NO handler:^{ [weakSelf toggleViewOnly:nil]; }]];
    BOOL control = !fixedShare && !self.videoView.viewOnly;
    if (control) {
        [items addObject:[XDeskMenuItemSpec header:XDText(@"设备工具", @"Device tools")]];
        [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"文件管理", @"File manager") hint:@"" checked:NO danger:NO handler:^{ xdeskViewerOnShortcut((char *)"files"); }]];
        [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"远程终端", @"Remote terminal") hint:@"" checked:NO danger:NO handler:^{ xdeskViewerOnShortcut((char *)"terminal"); }]];
    }
    if (self.displayItems.count > 1) {
        [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"下一显示器", @"Next display") hint:@"⌃⌥D" checked:NO danger:NO handler:^{ xdeskViewerCycleDisplay(); }]];
    }
    if (control) {
        [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"多屏与启动器", @"Displays & launcher") hint:@"" checked:NO danger:NO handler:^{ xdeskViewerOnShortcut((char *)"workspace"); }]];
        NSArray<XDeskMenuItemSpec *> *shortcuts = [self remoteShortcuts];
        if (shortcuts.count) {
            [items addObject:[XDeskMenuItemSpec header:XDText(@"常用快捷键", @"Common shortcuts")]];
            [items addObjectsFromArray:shortcuts];
        }
    }
    if (!fixedShare) [items addObjectsFromArray:@[
        [XDeskMenuItemSpec separator],
        [XDeskMenuItemSpec header:XDText(@"显示与画面", @"Display & video")],
        [XDeskMenuItemSpec itemWithTitle:XDText(@"4:4:4 清晰文字模式", @"4:4:4 sharp text") hint:nil checked:self.chroma444Mode danger:NO handler:^{ [weakSelf toggleChroma444Mode:nil]; }],
    ]];
    [items addObjectsFromArray:@[
        [XDeskMenuItemSpec itemWithTitle:XDText(@"性能监控面板", @"Performance panel") hint:@"⌘⇧I" checked:metricsOn danger:NO handler:^{ [weakSelf toggleMetricsOverlay:nil]; }],
        [XDeskMenuItemSpec itemWithTitle:XDText(@"刷新画面", @"Refresh video") hint:nil checked:NO danger:NO handler:^{ [weakSelf refreshStream:nil]; }],
        [XDeskMenuItemSpec itemWithTitle:XDText(@"一键截图 (存至桌面)", @"Save screenshot to desktop") hint:nil checked:NO danger:NO handler:^{ [weakSelf takeScreenshot:nil]; }],
    ]];
    if (control) {
        [items addObjectsFromArray:@[
            [XDeskMenuItemSpec separator],
            [XDeskMenuItemSpec header:XDText(@"键鼠与工具", @"Input & tools")],
            [XDeskMenuItemSpec itemWithTitle:XDText(@"自动切换鼠标", @"Auto mouse mode") hint:@"⌃⌥⇧L" checked:self.videoView.mouseMode == 0 danger:NO handler:^{ [weakSelf autoMouseMode:nil]; }],
            [XDeskMenuItemSpec itemWithTitle:XDText(@"锁定/解锁鼠标", @"Lock/unlock pointer") hint:@"⌃⌥L" checked:locked danger:NO handler:^{ [weakSelf toggleCursorLock:nil]; }],
            [XDeskMenuItemSpec itemWithTitle:XDText(@"远端光标", @"Remote cursor") hint:nil checked:remoteCur danger:NO handler:^{ [weakSelf toggleRemoteCursorMode:nil]; }],
            [XDeskMenuItemSpec itemWithTitle:XDText(@"隐藏光标", @"Hide cursor") hint:nil checked:self.videoView.suppressVideoCursor danger:NO handler:^{ [weakSelf toggleHiddenCursor:nil]; }],
            [XDeskMenuItemSpec itemWithTitle:XDText(@"Cmd / Ctrl 键互换", @"Swap Cmd / Ctrl") hint:nil checked:self.cmdCtrlSwapMode danger:NO handler:^{ [weakSelf toggleCmdCtrlSwap:nil]; }],
            [XDeskMenuItemSpec itemWithTitle:XDText(@"剪贴板同步", @"Clipboard sync") hint:@"›" checked:NO danger:NO handler:^{ [weakSelf showClipboardMenu:anchor]; }],
        ]];
        if (xdeskViewerClipboardMode() != XDeskClipOff) [items addObject:[XDeskMenuItemSpec itemWithTitle:XDText(@"同步本地剪贴板", @"Sync local clipboard") hint:nil checked:NO danger:NO handler:^{ [weakSelf syncClipboard:nil]; }]];
        [items addObjectsFromArray:@[
            [XDeskMenuItemSpec itemWithTitle:XDText(@"远端隐私黑屏", @"Blank remote screen") hint:nil checked:xdeskViewerPrivacyEnabled() danger:NO handler:^{ [weakSelf togglePrivacyBlackout:nil]; }],
            [XDeskMenuItemSpec separator],
            [XDeskMenuItemSpec header:XDText(@"远端电源", @"Remote power")],
            [XDeskMenuItemSpec itemWithTitle:XDText(@"远端锁屏", @"Lock remote device") hint:nil checked:NO danger:NO handler:^{ [weakSelf powerLock:nil]; }],
            [XDeskMenuItemSpec itemWithTitle:XDText(@"远端睡眠", @"Sleep remote device") hint:nil checked:NO danger:NO handler:^{ [weakSelf powerSleep:nil]; }],
            [XDeskMenuItemSpec itemWithTitle:XDText(@"远端重启…", @"Restart remote device…") hint:nil checked:NO danger:YES handler:^{ [weakSelf powerRestart:nil]; }],
            [XDeskMenuItemSpec itemWithTitle:XDText(@"远端关机…", @"Shut down remote device…") hint:nil checked:NO danger:YES handler:^{ [weakSelf powerShutdown:nil]; }],
        ]];
    }
    xdeskShowShadcnMenu(self.window, anchor, items);
}
- (void)selectMouseMode:(NSMenuItem *)sender {
    [self changeMouseMode:sender.tag];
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
    xdeskAnimatePress(self.hudPill);
    NSView *anchor = self.hudPill ?: self.hudLabel;
    if (!anchor || !self.window) return;
    __weak typeof(self) weakSelf = self;
    NSString *cur = self.currentTransportMode ?: @"auto";
    void (^pick)(NSString *) = ^(NSString *mode) {
        weakSelf.currentTransportMode = mode;
        [weakSelf refreshTransportMenuStates];
        xdeskViewerOnTransportMode((char *)mode.UTF8String);
        [weakSelf.window makeFirstResponder:weakSelf.videoView];
    };
    NSArray<XDeskMenuItemSpec *> *items = @[
        [XDeskMenuItemSpec itemWithTitle:XDText(@"自动 (优先直连)", @"Auto (prefer direct)") hint:nil checked:[cur isEqualToString:@"auto"] danger:NO handler:^{ pick(@"auto"); }],
        [XDeskMenuItemSpec itemWithTitle:XDText(@"TURN 中继 (UDP)", @"TURN relay (UDP)") hint:nil checked:[cur isEqualToString:@"turn"] danger:NO handler:^{ pick(@"turn"); }],
        [XDeskMenuItemSpec itemWithTitle:XDText(@"WS 中转 (单端口)", @"WS relay (single port)") hint:nil checked:[cur isEqualToString:@"ws-relay"] danger:NO handler:^{ pick(@"ws-relay"); }],
    ];
    xdeskShowShadcnMenu(self.window, anchor, items);
}
- (void)toggleMetricsOverlay:(id)sender {
    if (self.metricsPanel) {
        self.metricsPanel.hidden = !self.metricsPanel.hidden;
        xdeskMetricsVisible(!self.metricsPanel.hidden);
        if (!self.metricsPanel.hidden) xdeskAnimatePanelEntry(self.metricsPanel);
    }
    [self.window makeFirstResponder:self.videoView];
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
            if (xdeskViewerClipboardMode() == XDeskClipOff || gController.videoView.viewOnly || !gController.window.isKeyWindow || !value.length) return;
            NSPasteboard *board = NSPasteboard.generalPasteboard;
            [board clearContents];
            [board setString:value forType:NSPasteboardTypeString];
            xdeskLastSyncedChangeCount = board.changeCount;
        });
    }
}

void xdesk_viewer_set_clipboard_image(const uint8_t *png, int len) {
    if (!png || len <= 0) return;
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:png length:(NSUInteger)len];
        dispatch_async(dispatch_get_main_queue(), ^{
            if (xdeskViewerClipboardMode() != XDeskClipRich || gController.videoView.viewOnly || !gController.window.isKeyWindow || !data.length) return;
            NSPasteboard *board = NSPasteboard.generalPasteboard;
            [board clearContents];
            [board setData:data forType:NSPasteboardTypePNG];
            xdeskLastSyncedChangeCount = board.changeCount;
        });
    }
}

void xdesk_viewer_set_metrics_text(const char *text) {
    if (!text) return;
    @autoreleasepool {
        NSString *str = [NSString stringWithUTF8String:text];
        dispatch_async(dispatch_get_main_queue(), ^{
            if (!gController || !gController.metricsOverlay || gController.metricsPanel.hidden) return;
            int vw = gController.videoView ? gController.videoView.videoWidth : 0;
            int vh = gController.videoView ? gController.videoView.videoHeight : 0;
            // Report the presentation path after checking decoded PQ/BT.2020
            // attachments, independent of what the user requested.
            BOOL hdr10 = gController.videoView.hdrLayer && gController.videoView.hdrImageFormat;
            [gController.metricsOverlay updateWithJSON:str videoWidth:vw videoHeight:vh hdr10:hdr10];
        });
    }
}

void xdesk_viewer_stream_state(const char *quality, int fps, int bitrate, const char *pipeline) {
    @autoreleasepool {
        NSString *preset = quality ? [NSString stringWithUTF8String:quality] : @"";
        NSString *backend = pipeline ? [NSString stringWithUTF8String:pipeline] : @"";
        dispatch_async(dispatch_get_main_queue(), ^{
            if (xdeskViewerFixedShare()) [gController refreshViewModeButton];
            gController.chroma444Mode = xdeskViewerChroma444();
            gController.chroma444MenuItem.state = gController.chroma444Mode ? NSControlStateValueOn : NSControlStateValueOff;
            gController.currentQuality = fps > 0 ? preset : nil;
            gController.currentFPS = fps;
            NSString *info = fps > 0 ?
                [NSString stringWithFormat:XDText(@"%@ · 上限 %d FPS · 目标 %d kbps", @"%@ · Limit %d FPS · Target %d kbps"), backend, fps, bitrate] : XDText(@"等待主机确认", @"Waiting for host confirmation");
            for (NSButton *button in gController.qualityButtons) button.toolTip = info;
            for (NSButton *button in gController.fpsButtons) button.toolTip = info;
            [gController refreshHudSelections];
        });
    }
}

void xdesk_viewer_display(const char *json) {
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:json length:strlen(json)];
        id value = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
        NSDictionary *snapshot = [value isKindOfClass:NSDictionary.class] ? value : @{};
        NSArray *items = [snapshot[@"displays"] isKindOfClass:NSArray.class] ? snapshot[@"displays"] : @[];
        dispatch_async(dispatch_get_main_queue(), ^{
            NSView *track = gController.displayTabs;
            BOOL rebuild = gController.displayItems.count != items.count;
            gController.displayItems = items;
            gController.canAddDisplay = [snapshot[@"canAdd"] boolValue];
            gController.displayBusy = snapshot[@"busy"];
            gController.creationPresets = [snapshot[@"creationPresets"] isKindOfClass:NSArray.class] ? snapshot[@"creationPresets"] : @[];
            gController.creationModes = [snapshot[@"creationModes"] isKindOfClass:NSArray.class] ? snapshot[@"creationModes"] : @[];
            if (rebuild) {
                for (NSButton *btn in track.subviews.copy) {
                    if ([btn isKindOfClass:XDeskDisplayTabButton.class]) [btn removeFromSuperview];
                }
                if (items.count > 0) {
                    for (NSInteger i = 0; i < items.count; ++i) {
                        XDeskDisplayTabButton *btn = [[XDeskDisplayTabButton alloc] initWithFrame:NSZeroRect];
                        btn.title = items[i][@"label"];
                        btn.bordered = NO;
                        btn.lineBreakMode = NSLineBreakByTruncatingTail;
                        btn.closeButton = makeChromeBtn(@"×", NSZeroRect, gController, @selector(removeDisplayTab:));
                        btn.closeButton.toolTip = XDText(@"移除副屏", @"Remove display");
                        [btn addSubview:btn.closeButton];
                        btn.wantsLayer = YES;
                        btn.target = gController;
                        btn.action = @selector(selectDisplay:);
                        btn.toolbar = gController.titleBar;
                        btn.displayID = [items[i][@"id"] unsignedIntValue];
                        btn.tag = i;
                        [track addSubview:btn];
                    }
                }
            }
            for (NSButton *btn in track.subviews) {
                if (![btn isKindOfClass:XDeskDisplayTabButton.class]) continue;
                NSDictionary *item = items[btn.tag];
                XDeskDisplayTabButton *tabButton = (XDeskDisplayTabButton *)btn;
                tabButton.displayID = [item[@"id"] unsignedIntValue];
                tabButton.removable = [item[@"removable"] boolValue] && !gController.displayBusy.length;
                if (![btn.title isEqualToString:item[@"label"]]) btn.title = item[@"label"];
                if (![btn.toolTip isEqualToString:item[@"tip"]]) {
                    btn.toolTip = item[@"tip"];
                    btn.accessibilityLabel = btn.toolTip;
                }
            }
            [gController refreshHudSelections];
            [gController layoutHudPill];
        });
    }
}

void xdesk_viewer_set_max_fps(int max_fps) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!gController.fpsTrack || xdeskViewerFixedShare()) return;
        CGFloat width = 0;
        for (NSButton *button in gController.fpsButtons) {
            button.hidden = button.tag > 60 && max_fps > 0 && button.tag > max_fps + 5;
            if (!button.hidden) width = NSMaxX(button.frame) + 3;
        }
        [gController resizeRightControl:gController.fpsTrack width:width];
    });
}

static NSString *gInitialTransportMode = @"auto";
static BOOL gHasInitWin = NO;
static BOOL gInitWinHasPos = NO;
static BOOL gInitWinMax = NO;
static NSRect gInitWinFrame;

void xdesk_viewer_set_initial_window(int x, int y, int w, int h, int has_pos, int maximized) {
    if (w >= 760 && h >= 460) {
        gHasInitWin = YES;
        gInitWinHasPos = (has_pos != 0);
        gInitWinMax = (maximized != 0);
        gInitWinFrame = NSMakeRect((CGFloat)x, (CGFloat)y, (CGFloat)w, (CGFloat)h);
    }
}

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

static void setViewerAppearance(int theme) {
    if (@available(macOS 10.14, *)) {
        NSApp.appearance = theme == 1 ? [NSAppearance appearanceNamed:NSAppearanceNameAqua]
            : theme == 2 ? [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua] : nil;
    }
}

void xdesk_viewer_refresh_theme(int theme) {
    dispatch_async(dispatch_get_main_queue(), ^{
        setViewerAppearance(theme);
        [gController applyTitleBarTheme];
    });
}

void xdesk_viewer_run(const char *title, const char *clipboard_labels, int audio_enabled, int theme) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        setViewerAppearance(theme);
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
        NSMenuItem *quitItem = [appMenu addItemWithTitle:XDText(@"断开并关闭串流窗口", @"Disconnect and close stream window") action:@selector(disconnectAndClose:) keyEquivalent:@"q"];
        quitItem.keyEquivalentModifierMask = NSEventModifierFlagControl | NSEventModifierFlagOption;
        quitItem.target = gController;
        [appMenuItem setSubmenu:appMenu];

        NSMenuItem *qualItem = [NSMenuItem new];
        [menubar addItem:qualItem];
        NSMenu *qualMenu = [[NSMenu alloc] initWithTitle:XDText(@"画质", @"Quality")];
        [[qualMenu addItemWithTitle:XDText(@"原画", @"Original") action:@selector(selectQualityOriginal:) keyEquivalent:@""] setTarget:gController];
        [[qualMenu addItemWithTitle:XDText(@"均衡", @"Balanced") action:@selector(selectQualityBalanced:) keyEquivalent:@""] setTarget:gController];
        [[qualMenu addItemWithTitle:XDText(@"省流", @"Data saver") action:@selector(selectQualityEco:) keyEquivalent:@""] setTarget:gController];
        [qualItem setSubmenu:qualMenu];

        NSMenuItem *fpsItem = [NSMenuItem new];
        [menubar addItem:fpsItem];
        NSMenu *fpsMenu = [[NSMenu alloc] initWithTitle:XDText(@"帧率", @"Frame rate")];
        NSArray<NSNumber *> *fpsOptions = @[@30, @60, @120, @144];
        for (NSNumber *rate in fpsOptions) {
            NSMenuItem *item = [fpsMenu addItemWithTitle:[NSString stringWithFormat:@"%@ FPS", rate] action:@selector(selectFPS:) keyEquivalent:@""];
            item.target = gController;
            item.tag = rate.integerValue;
        }
        [fpsItem setSubmenu:fpsMenu];

        NSMenuItem *actItem = [NSMenuItem new];
        [menubar addItem:actItem];
        NSMenu *actMenu = [[NSMenu alloc] initWithTitle:XDText(@"操作", @"Actions")];
        actMenu.delegate = gController;
        [[actMenu addItemWithTitle:XDText(@"锁定/解锁鼠标 (Ctrl+Option+L)", @"Lock/unlock pointer (Ctrl+Option+L)") action:@selector(toggleCursorLock:) keyEquivalent:@""] setTarget:gController];
        NSMenuItem *remoteCurItem = [actMenu addItemWithTitle:XDText(@"远端光标", @"Remote cursor") action:@selector(toggleRemoteCursorMode:) keyEquivalent:@""];
        remoteCurItem.state = NSControlStateValueOff;
        remoteCurItem.target = gController;
        gController.remoteCursorMenuItem = remoteCurItem;
        NSMenuItem *chromaItem = [actMenu addItemWithTitle:XDText(@"4:4:4 清晰文字模式", @"4:4:4 sharp text") action:@selector(toggleChroma444Mode:) keyEquivalent:@""];
        gController.chroma444Mode = xdeskViewerChroma444();
        chromaItem.state = gController.chroma444Mode ? NSControlStateValueOn : NSControlStateValueOff;
        chromaItem.target = gController;
        gController.chroma444MenuItem = chromaItem;
        NSMenuItem *mouseModeItem = [[NSMenuItem alloc] initWithTitle:XDText(@"鼠标模式", @"Mouse mode") action:nil keyEquivalent:@""];
        NSMenu *mouseModeMenu = [[NSMenu alloc] initWithTitle:XDText(@"鼠标模式", @"Mouse mode")];
        NSString *savedMouseMode = NSProcessInfo.processInfo.environment[@"XDESK_SMART_MOUSE"];
        NSInteger initialMouseMode = [savedMouseMode isEqualToString:@"relative"] ? 1 : [savedMouseMode isEqualToString:@"absolute"] ? 2 : 0;
        NSArray<NSString *> *modeTitles = @[XDText(@"自动 (跟随远端)", @"Auto (follow host)"), XDText(@"相对 (3D 游戏锁定)", @"Relative (3D games)"), XDText(@"绝对 (桌面指针)", @"Absolute (desktop)")];
        for (NSInteger i = 0; i < (NSInteger)modeTitles.count; i++) {
            NSMenuItem *mi = [mouseModeMenu addItemWithTitle:modeTitles[i] action:@selector(selectMouseMode:) keyEquivalent:@""];
            mi.tag = i;
            mi.state = (i == initialMouseMode) ? NSControlStateValueOn : NSControlStateValueOff;
            mi.target = gController;
        }
        gController.mouseModeMenu = mouseModeMenu;
        [mouseModeItem setSubmenu:mouseModeMenu];
        [actMenu addItem:mouseModeItem];

        NSMenuItem *transportMenuItem = [[NSMenuItem alloc] initWithTitle:XDText(@"连接模式", @"Connection mode") action:nil keyEquivalent:@""];
        NSMenu *transportMenu = [[NSMenu alloc] initWithTitle:XDText(@"连接模式", @"Connection mode")];
        NSArray<NSString *> *tTitles = @[XDText(@"自动 (优先直连)", @"Auto (prefer direct)"), XDText(@"TURN 中继 (UDP)", @"TURN relay (UDP)"), XDText(@"WS 中转 (单端口)", @"WS relay (single port)")];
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
        NSMenuItem *privItem = [actMenu addItemWithTitle:XDText(@"远端隐私黑屏", @"Blank remote screen") action:@selector(togglePrivacyBlackout:) keyEquivalent:@""];
        privItem.state = NSControlStateValueOff;
        privItem.target = gController;
        gController.privacyMenuItem = privItem;
        NSMenuItem *swapItem = [actMenu addItemWithTitle:XDText(@"Cmd / Ctrl 键互换", @"Swap Cmd / Ctrl") action:@selector(toggleCmdCtrlSwap:) keyEquivalent:@""];
        gController.cmdCtrlSwapMode = [NSProcessInfo.processInfo.environment[@"XDESK_CMD_CTRL_SWAP"] isEqualToString:@"1"];
        swapItem.state = gController.cmdCtrlSwapMode ? NSControlStateValueOn : NSControlStateValueOff;
        swapItem.target = gController;
        gController.cmdCtrlSwapMenuItem = swapItem;
        [[actMenu addItemWithTitle:XDText(@"一键截图 (存至桌面并复制)", @"Save screenshot to desktop and copy") action:@selector(takeScreenshot:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:XDText(@"性能监控面板 (⌘⇧I)", @"Performance panel (⌘⇧I)") action:@selector(toggleMetricsOverlay:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:XDText(@"文件管理…", @"File manager…") action:@selector(openFileManager:) keyEquivalent:@""] setTarget:gController];
        NSMenuItem *clipItem = [actMenu addItemWithTitle:XDText(@"剪贴板同步", @"Clipboard sync") action:nil keyEquivalent:@""];
        NSMenu *clipMenu = [[NSMenu alloc] initWithTitle:XDText(@"剪贴板同步 · 本次会话", @"Clipboard sync · This session")];
        NSData *clipData = [NSData dataWithBytes:clipboard_labels length:strlen(clipboard_labels)];
        NSArray *clipNames = [NSJSONSerialization JSONObjectWithData:clipData options:0 error:nil];
        for (NSInteger i = 0; i < (NSInteger)clipNames.count; i++) {
            NSMenuItem *item = [clipMenu addItemWithTitle:clipNames[i] action:@selector(selectClipboardMode:) keyEquivalent:@""];
            item.target = gController;
            item.tag = i;
        }
        clipItem.submenu = clipMenu;
        gController.clipboardMenu = clipMenu;
        [[actMenu addItemWithTitle:XDText(@"同步本地剪贴板", @"Sync local clipboard") action:@selector(syncClipboard:) keyEquivalent:@""] setTarget:gController];
        [[actMenu addItemWithTitle:XDText(@"刷新画面", @"Refresh video") action:@selector(refreshStream:) keyEquivalent:@""] setTarget:gController];
        NSMenuItem *powerSubItem = [[NSMenuItem alloc] initWithTitle:XDText(@"远端电源", @"Remote power") action:nil keyEquivalent:@""];
        NSMenu *powerSubMenu = [[NSMenu alloc] initWithTitle:XDText(@"远端电源", @"Remote power")];
        [[powerSubMenu addItemWithTitle:XDText(@"锁屏", @"Lock") action:@selector(powerLock:) keyEquivalent:@""] setTarget:gController];
        [[powerSubMenu addItemWithTitle:XDText(@"睡眠", @"Sleep") action:@selector(powerSleep:) keyEquivalent:@""] setTarget:gController];
        [[powerSubMenu addItemWithTitle:XDText(@"重启…", @"Restart…") action:@selector(powerRestart:) keyEquivalent:@""] setTarget:gController];
        [[powerSubMenu addItemWithTitle:XDText(@"关机…", @"Shut down…") action:@selector(powerShutdown:) keyEquivalent:@""] setTarget:gController];
        [powerSubItem setSubmenu:powerSubMenu];
        [actMenu addItem:powerSubItem];
        [actMenu addItem:[NSMenuItem separatorItem]];
        [[actMenu addItemWithTitle:XDText(@"切换全屏", @"Toggle full screen") action:@selector(toggleFullscreen:) keyEquivalent:@""] setTarget:gController];
        [actItem setSubmenu:actMenu];

        [NSApp setMainMenu:menubar];

        CGFloat titleBarH = 40.0;
        NSRect rect = gHasInitWin
            ? NSMakeRect(0, 0, MAX(920.0, gInitWinFrame.size.width), MAX(520.0, gInitWinFrame.size.height))
            : NSMakeRect(0, 0, 1280, 800 + titleBarH);
        NSWindowStyleMask mask = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable | NSWindowStyleMaskFullSizeContentView;
        NSWindow *win = [[NSWindow alloc] initWithContentRect:rect styleMask:mask backing:NSBackingStoreBuffered defer:NO];
        win.title = title ? [NSString stringWithUTF8String:title] : @"XDesk";
        win.titleVisibility = NSWindowTitleHidden;
        win.titlebarAppearsTransparent = YES;
        win.minSize = NSMakeSize(920, 520);
        win.collectionBehavior = NSWindowCollectionBehaviorFullScreenPrimary;
        win.acceptsMouseMovedEvents = YES;
        win.delegate = gController;
        BOOL placed = NO;
        if (gHasInitWin && gInitWinHasPos) {
            for (NSScreen *scr in [NSScreen screens]) {
                if (NSIntersectsRect(scr.visibleFrame, gInitWinFrame)) {
                    [win setFrame:gInitWinFrame display:NO];
                    placed = YES;
                    break;
                }
            }
        }
        if (!placed) {
            [win center];
        }
        if (gHasInitWin && gInitWinMax) {
            [win zoom:nil];
        }
        gController.window = win;

        // Restoring or zooming the window can change its content size.
        NSView *rootView = [[NSView alloc] initWithFrame:win.contentView.bounds];
        rootView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
        win.contentView = rootView;
        rect = rootView.bounds;

        XDeskVideoView *videoView = [[XDeskVideoView alloc] initWithFrame:NSMakeRect(0, 0, rect.size.width, rect.size.height - titleBarH)];
        videoView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
        videoView.viewOnly = xdeskViewerIsViewOnly() != 0;
        gController.videoView = videoView;
        [rootView addSubview:videoView];

        // Custom integrated 40px titlebar (compact layout + XDesk Web zinc palette)
        XDeskTitleBar *titleBar = [[XDeskTitleBar alloc] initWithFrame:NSMakeRect(0, rect.size.height - titleBarH, rect.size.width, titleBarH)];
        titleBar.wantsLayer = YES;
        titleBar.autoresizingMask = NSViewWidthSizable | NSViewMinYMargin;
        titleBar.onAppearanceChange = ^{
            if (gController) [gController applyTitleBarTheme];
        };
        gController.titleBar = titleBar;
        XDeskPassthroughBox *backdrop = [[XDeskPassthroughBox alloc] initWithFrame:titleBar.bounds];
        backdrop.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
        backdrop.hidden = YES;
        [titleBar addSubview:backdrop];
        gController.toolbarBackdrop = backdrop;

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
        gController.preferredDeviceWidth = devW;
        devLbl.toolTip = shortName;

        CGFloat tabX = devW + 10.0;
        NSView *tabs = [[NSView alloc] initWithFrame:NSMakeRect(tabX, 7, 72, 26)];
        tabs.wantsLayer = YES;
        tabs.layer.cornerRadius = 6;
        tabs.hidden = YES;
        NSButton *displayMenu = makeChromeBtn(@"▾", NSZeroRect, gController, @selector(showDisplayMenu:));
        displayMenu.toolTip = XDText(@"选择显示器或在新窗口打开", @"Select a display or open in a new window");
        [tabs addSubview:displayMenu];
        gController.displayMenu = displayMenu;
        gController.displayAdd = makeChromeBtn(@"+", NSZeroRect, gController, @selector(addDisplay:));
        [tabs addSubview:gController.displayAdd];
        [leftGroup addSubview:tabs];
        gController.displayTabs = tabs;
        CGFloat pillX = tabX;
        NSString *actionsTitle = XDText(@"操作 ▾", @"Tools ▾");
        CGFloat actionsWidth = MAX(48, ceil([actionsTitle sizeWithAttributes:@{
            NSFontAttributeName: [NSFont systemFontOfSize:11.0 weight:NSFontWeightSemibold],
        }].width) + 20);
        CGFloat actionsDelta = actionsWidth - 66;
        CGFloat rightW = 566.0 + actionsDelta;
        leftGroup.frame = NSMakeRect(78, 0, rect.size.width - rightW - 98, titleBarH);
        leftGroup.autoresizingMask = NSViewWidthSizable;

        NSView *hudPill = [[XDeskChromePill alloc] initWithFrame:NSMakeRect(pillX, 7, 120, 26)];
        hudPill.wantsLayer = YES;
        hudPill.layer.cornerRadius = 6.0;
        hudPill.layer.borderWidth = 1.0;
        hudPill.toolTip = XDText(@"点击实时切换连接模式（自动 / TURN 中继 / WS 中转）", @"Change connection mode (Auto / TURN / WS relay)");
        [hudPill addGestureRecognizer:[[NSClickGestureRecognizer alloc] initWithTarget:gController action:@selector(showTransportMenu:)]];

        NSView *dot = [[NSView alloc] initWithFrame:NSMakeRect(8, 9.5, 7, 7)];
        dot.wantsLayer = YES;
        CGColorRef dotColor = CGColorCreateGenericRGB(0.55, 0.55, 0.55, 1.0);
        dot.layer.backgroundColor = dotColor;
        CGColorRelease(dotColor);
        dot.layer.cornerRadius = 3.5;
        [hudPill addSubview:dot];
        gController.statusDot = dot;

        NSTextField *hudLabel = makeHudTextField(XDText(@"连接中...", @"Connecting…"), 11.0, [NSColor secondaryLabelColor]);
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
        NSButton *bEco = makeChromeBtn(XDText(@"省流", @"Eco"), NSMakeRect(3, 3, 42, 20), gController, @selector(selectQualityEco:));
        NSButton *bBal = makeChromeBtn(XDText(@"均衡", @"Bal."), NSMakeRect(48, 3, 42, 20), gController, @selector(selectQualityBalanced:));
        NSButton *bOrg = makeChromeBtn(XDText(@"原画", @"Orig."), NSMakeRect(93, 3, 42, 20), gController, @selector(selectQualityOriginal:));
        [gController.qualityButtons addObjectsFromArray:@[bEco, bBal, bOrg]];
        [qualTrack addSubview:bEco];
        [qualTrack addSubview:bBal];
        [qualTrack addSubview:bOrg];
        [rightGroup addSubview:qualTrack];
        gController.qualityTrack = qualTrack;

        NSView *fpsTrack = [[NSView alloc] initWithFrame:NSMakeRect(146, 7, 118, 26)];
        fpsTrack.wantsLayer = YES;
        fpsTrack.layer.cornerRadius = 6.0;
        CGFloat fpsX = 3;
        for (NSNumber *rate in fpsOptions) {
            CGFloat width = rate.integerValue < 100 ? 25 : 28;
            NSButton *button = makeChromeBtn(rate.stringValue, NSMakeRect(fpsX, 3, width, 20), gController, @selector(selectFPS:));
            button.tag = rate.integerValue;
            [gController.fpsButtons addObject:button];
            [fpsTrack addSubview:button];
            fpsX += width + 2;
        }
        [rightGroup addSubview:fpsTrack];
        gController.fpsTrack = fpsTrack;

        NSButton *bAct = makeChromeBtn(actionsTitle, NSMakeRect(272, 7, actionsWidth, 26), gController, @selector(showActionsMenu:));
        bAct.accessibilityLabel = XDText(@"操作", @"Tools");
        NSButton *bClip = makeChromeBtn(XDText(@"文件", @"Files"), NSMakeRect(344 + actionsDelta, 7, 48, 26), gController, @selector(openFileManager:));
        [rightGroup addSubview:bClip];
        NSButton *sound = makeChromeBtn(XDText(@"声音", @"Audio"), NSMakeRect(398 + actionsDelta, 7, 48, 26), gController, @selector(toggleAudio:));
        sound.tag = audio_enabled;
        gController.soundButton = sound;
        sound.toolTip = audio_enabled ? XDText(@"已开启，等待远端音频", @"Enabled, waiting for remote audio") : XDText(@"点击开启远端声音", @"Enable remote audio");
        [rightGroup addSubview:sound];
        NSButton *bFull = makeChromeBtn(XDText(@"全屏", @"Full"), NSMakeRect(452 + actionsDelta, 7, 62, 26), gController, @selector(toggleFullscreen:));
        bFull.toolTip = XDText(@"切换全屏 (⌃⌘F / ⌃⌥F)", @"Toggle full screen (⌃⌘F / ⌃⌥F)");
        gController.fullscreenButton = bFull;
        NSButton *bDisc = makeChromeBtn(XDText(@"断开", @"End"), NSMakeRect(520 + actionsDelta, 7, 46, 26), gController, @selector(disconnectAndClose:));
        [gController.actionButtons addObjectsFromArray:@[bAct, bClip, bFull]];
        __weak typeof(gController) weakController = gController;
        videoView.cursorLockChanged = ^{ [weakController refreshActionsButton]; };
        gController.disconnectButton = bDisc;
        [rightGroup addSubview:bAct];
        [rightGroup addSubview:bFull];
        [rightGroup addSubview:bDisc];
        [titleBar addSubview:rightGroup];

        [rootView addSubview:titleBar];
        [gController applyTitleBarTheme];
        for (NSButton *button in gController.qualityButtons) button.toolTip = XDText(@"等待主机确认", @"Waiting for host confirmation");
        for (NSButton *button in gController.fpsButtons) button.toolTip = XDText(@"等待主机确认", @"Waiting for host confirmation");

        // Click-through centered status banner (hidden once frames arrive)
        XDeskPassthroughBox *banner = [[XDeskPassthroughBox alloc] initWithFrame:NSMakeRect(0, 0, 500, 38)];
        banner.wantsLayer = YES;
        CGColorRef banBg = CGColorCreateGenericRGB(0.094, 0.094, 0.106, 0.94); // #18181B
        CGColorRef banBd = CGColorCreateGenericRGB(0.247, 0.247, 0.275, 1.0); // #3F3F46
        banner.layer.backgroundColor = banBg;
        banner.layer.borderColor = banBd;
        banner.layer.borderWidth = 1.0;
        CGColorRelease(banBg);
        CGColorRelease(banBd);
        banner.layer.cornerRadius = 8.0;
        banner.autoresizingMask = NSViewMinXMargin | NSViewMaxXMargin | NSViewMinYMargin | NSViewMaxYMargin;

        NSTextField *stLabel = makeHudTextField(XDText(@"等待视频流…", @"Waiting for video…"), 12.5, [NSColor colorWithSRGBRed:0.980 green:0.980 blue:0.980 alpha:1.0]);
        stLabel.alignment = NSTextAlignmentCenter;
        [banner addSubview:stLabel];
        [videoView addSubview:banner];
        gController.statusBanner = banner;
        gController.statusLabel = stLabel;
        [gController layoutStatusBanner];

        XDeskPassthroughBox *metricsPanel = [[XDeskPassthroughBox alloc] initWithFrame:NSMakeRect(14, videoView.bounds.size.height - 252, 326, 238)];
        metricsPanel.autoresizingMask = NSViewMaxXMargin | NSViewMinYMargin;
        metricsPanel.layer.cornerRadius = 10.0;
        metricsPanel.hidden = YES;
        XDeskMetricsCardView *metricsBox = [[XDeskMetricsCardView alloc] initWithFrame:metricsPanel.bounds];
        metricsBox.wantsLayer = YES;
        [metricsPanel addSubview:metricsBox];
        [videoView addSubview:metricsPanel];
        gController.metricsPanel = metricsPanel;
        gController.metricsOverlay = metricsBox;

        [win makeFirstResponder:videoView];
        [win makeKeyAndOrderFront:nil];
        [videoView applyMouseMode:initialMouseMode];
        [NSApp activateIgnoringOtherApps:YES];
        [NSApp run];
    }
}

void xdesk_viewer_enqueue_frame(uint64_t owner, int independent, const uint8_t *data, int len, int format, const uint8_t *config, int configLen, int width, int height) {
    if (!gController || !gController.videoView || !data || len <= 0) return;
    @autoreleasepool {
        NSData *copied = [NSData dataWithBytes:data length:(NSUInteger)len];
        NSData *av1C = configLen > 0 ? [NSData dataWithBytes:config length:(NSUInteger)configLen] : nil;
        [gController.videoView enqueueFrame:copied owner:owner independent:independent != 0 format:format config:av1C width:width height:height];
    }
}

void xdesk_viewer_show_stream_hint(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        XDeskVideoView *video = gController.videoView;
        if (!video || gController.streamHint) return;
        CGFloat width = MIN(450.0, video.bounds.size.width - 32.0);
        if (width < 180.0) return;
        NSVisualEffectView *hint = [[NSVisualEffectView alloc] initWithFrame:
            NSMakeRect((video.bounds.size.width - width) / 2.0, 18.0, width, 42.0)];
        hint.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
        hint.material = NSVisualEffectMaterialHUDWindow;
        hint.blendingMode = NSVisualEffectBlendingModeWithinWindow;
        hint.state = NSVisualEffectStateActive;
        hint.wantsLayer = YES;
        hint.layer.cornerRadius = 10.0;
        hint.layer.borderWidth = 1.0;
        hint.layer.borderColor = [NSColor colorWithWhite:1.0 alpha:0.14].CGColor;
        hint.layer.masksToBounds = YES;
        hint.autoresizingMask = NSViewWidthSizable | NSViewMinXMargin | NSViewMaxXMargin | NSViewMaxYMargin;
        NSTextField *label = makeHudTextField(XDText(@"移至顶部显示工具栏 · ⌃⌘F 全屏", @"Move to the top for the toolbar · ⌃⌘F full screen"),
            12.0, [NSColor colorWithWhite:0.98 alpha:1.0]);
        label.font = [NSFont systemFontOfSize:12.0];
        label.lineBreakMode = NSLineBreakByTruncatingTail;
        label.frame = NSMakeRect(12.0, 11.0, width - 95.0, 20.0);
        label.autoresizingMask = NSViewWidthSizable;
        [hint addSubview:label];
        NSButton *dismiss = makeChromeBtn(XDText(@"知道了", @"Got it"), NSMakeRect(width - 75.0, 8.0, 64.0, 26.0),
            gController, @selector(dismissStreamHint:));
        styleActionButton(dismiss, NO, YES);
        dismiss.refusesFirstResponder = YES;
        dismiss.autoresizingMask = NSViewMinXMargin;
        [hint addSubview:dismiss];
        [video addSubview:hint];
        gController.streamHint = hint;
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 8 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
            if (gController.streamHint == hint) [gController dismissStreamHint:nil];
        });
    });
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
                    gController.statusDot.layer.backgroundColor = [NSColor colorWithSRGBRed:0.443 green:0.443 blue:0.478 alpha:1.0].CGColor;
                    gController.statusLabel.stringValue = stStr;
                    [gController layoutStatusBanner];
                    gController.statusBanner.hidden = NO;
                }
            }
            if (hdStr != nil && hdStr.length > 0) {
                if (gController.soundButton.tag) {
                    gController.soundButton.toolTip = xdesk_played_audio() ? XDText(@"正在播放远端声音（点击静音）", @"Playing remote audio (click to mute)") : XDText(@"已开启，等待远端音频", @"Enabled, waiting for remote audio");
                }
                NSString *displayHud = hdStr;
                if (gController.videoView && gController.videoView.videoWidth > 0 && gController.videoView.videoHeight > 0) {
                    displayHud = [NSString stringWithFormat:@"%@ · %d×%d", hdStr, gController.videoView.videoWidth, gController.videoView.videoHeight];
                }
                gController.hudLabel.stringValue = displayHud;
                gController.hudPill.toolTip = [displayHud stringByAppendingString:XDText(@"\n点击切换连接模式（自动 / TURN 中继 / WS 中转）", @"\nChange connection mode (Auto / TURN / WS relay)")];
                [gController layoutHudPill];
                gController.statusDot.layer.backgroundColor = [NSColor colorWithSRGBRed:0.063 green:0.725 blue:0.506 alpha:1.0].CGColor;
            }
        });
    }
}

void xdesk_viewer_restore_pointer(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!gController.videoView.remoteCursorMode) return;
        gController.videoView.remoteCursorMode = NO;
        gController.remoteCursorMenuItem.state = NSControlStateValueOff;
        [gController.window invalidateCursorRectsForView:gController.videoView];
        if (!gController.videoView.cursorLocked && gController.videoView.pointerInside) [gController.videoView refreshVideoCursor];
    });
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
                    [gController.videoView refreshVideoCursor];
                }
            }
        });
    }
}

void xdesk_viewer_set_cursor_lock(int locked, int x, int y) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [gController.videoView applyRemoteCursorLock:locked != 0 x:x y:y];
    });
}

void xdesk_viewer_set_rotation(int degrees) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gController && gController.videoView) {
            [gController.videoView applyVideoRotation:degrees];
        }
    });
}

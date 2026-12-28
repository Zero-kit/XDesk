#import "ui_darwin_toolbar.h"
#import "ui_darwin.h"
#import <QuartzCore/QuartzCore.h>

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

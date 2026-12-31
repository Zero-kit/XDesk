#import "ui_darwin_internal.h"
#import <Carbon/Carbon.h>
#import "motion.h"
#include <stdlib.h>
#include <string.h>

uint16_t macKeyCodeToWindowsVK(unsigned short kc) {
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
        case kVK_ANSI_Keypad0: return 0x60;
        case kVK_ANSI_Keypad1: return 0x61;
        case kVK_ANSI_Keypad2: return 0x62;
        case kVK_ANSI_Keypad3: return 0x63;
        case kVK_ANSI_Keypad4: return 0x64;
        case kVK_ANSI_Keypad5: return 0x65;
        case kVK_ANSI_Keypad6: return 0x66;
        case kVK_ANSI_Keypad7: return 0x67;
        case kVK_ANSI_Keypad8: return 0x68;
        case kVK_ANSI_Keypad9: return 0x69;
        case kVK_ANSI_KeypadMultiply: return 0x6A;
        case kVK_ANSI_KeypadPlus: return 0x6B;
        case kVK_ANSI_KeypadMinus: return 0x6D;
        case kVK_ANSI_KeypadDecimal: return 0x6E;
        case kVK_ANSI_KeypadDivide: return 0x6F;
        case kVK_ANSI_KeypadEnter: return 0x0D;
        case kVK_ANSI_KeypadEquals: return 0xBB;
        case kVK_ANSI_KeypadClear: return 0x90;
        default: return 0;
    }
}

NSCursor *cursorForRemoteShape(NSString *shape) {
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

BOOL isDarkAppearance(void) {
    if (@available(macOS 10.14, *)) {
        NSAppearanceName best = [[NSApp effectiveAppearance] bestMatchFromAppearancesWithNames:@[
            NSAppearanceNameAqua,
            NSAppearanceNameDarkAqua,
        ]];
        return [best isEqualToString:NSAppearanceNameDarkAqua];
    }
    return NO;
}

// Match the device page's 150 ms control transitions and 180 ms panel entrance.
// Keep hit testing and the video layer independent of presentation transforms.
static CAMediaTimingFunction *chromeEase(void) {
    const float curve[] = {XD_CURVE};
    return [CAMediaTimingFunction functionWithControlPoints:curve[0] :curve[1] :curve[2] :curve[3]];
}

static BOOL reduceMotion(void) {
    return NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion;
}

static CABasicAnimation *chromeAnimation(NSString *path, id from, id to, CFTimeInterval duration) {
    CABasicAnimation *animation = [CABasicAnimation animationWithKeyPath:path];
    animation.fromValue = from;
    animation.toValue = to;
    animation.duration = duration;
    animation.timingFunction = chromeEase();
    return animation;
}

void xdeskSetChromeBackground(NSView *view, CGColorRef color) {
    CALayer *layer = view.layer;
    if (layer.backgroundColor && CGColorEqualToColor(layer.backgroundColor, color)) return;
    CGColorRef start = layer.presentationLayer.backgroundColor ?: layer.backgroundColor;
    if (start && view.window.isVisible && !reduceMotion()) {
        [layer addAnimation:chromeAnimation(@"backgroundColor", (__bridge id)start, (__bridge id)color, XD_CONTROL_MS / 1000.0)
                     forKey:@"xdesk.background"];
    }
    [CATransaction begin];
    [CATransaction setDisableActions:YES];
    layer.backgroundColor = color;
    [CATransaction commit];
}

// AppKit may put the anchor at the origin. Scale around the visual center
// without changing the anchor or the frame managed by the title bar.
static NSValue *chromeScale(CALayer *layer, CGFloat scale, CGFloat dy) {
    CGFloat dx = (0.5 - layer.anchorPoint.x) * layer.bounds.size.width * (1 - scale);
    dy += (0.5 - layer.anchorPoint.y) * layer.bounds.size.height * (1 - scale);
    CATransform3D t = CATransform3DMakeTranslation(dx, dy, 0);
    return [NSValue valueWithCATransform3D:CATransform3DScale(t, scale, scale, 1)];
}

void xdeskAnimatePanelEntry(NSView *view) {
    if (reduceMotion()) return;
    CALayer *layer = view.layer;
    [layer addAnimation:chromeAnimation(@"opacity", @0, @1, XD_PANEL_MS / 1000.0) forKey:@"xdesk.fade"];
    [layer addAnimation:chromeAnimation(@"transform", chromeScale(layer, XD_PANEL_SCALE, layer.geometryFlipped ? XD_OFFSET : -XD_OFFSET),
                                        [NSValue valueWithCATransform3D:CATransform3DIdentity], XD_PANEL_MS / 1000.0)
                 forKey:@"xdesk.enter"];
}

void xdeskAnimatePress(NSView *view) {
    if (reduceMotion()) return;
    CALayer *layer = view.layer;
    CAKeyframeAnimation *press = [CAKeyframeAnimation animationWithKeyPath:@"transform"];
    NSValue *rest = [NSValue valueWithCATransform3D:CATransform3DIdentity];
    press.values = @[rest, chromeScale(layer, XD_PRESSED_SCALE, 0), rest];
    press.keyTimes = @[@0, @0.35, @1];
    press.timingFunctions = @[chromeEase(), chromeEase()];
    press.duration = XD_PRESS_MS / 1000.0;
    [layer addAnimation:press forKey:@"xdesk.press"];
}

static void chromeHover(NSView *view, BOOL hovered) {
    CGFloat alpha = hovered ? 0.82 : 1.0;
    if (reduceMotion()) {
        view.alphaValue = alpha;
        return;
    }
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *context) {
        context.duration = XD_CONTROL_MS / 1000.0;
        context.timingFunction = chromeEase();
        view.animator.alphaValue = alpha;
    } completionHandler:nil];
}

void styleSegmentButton(NSButton *btn, BOOL active, BOOL dark) {
    btn.wantsLayer = YES;
    btn.bordered = NO;
    btn.layer.cornerRadius = 4.5;
    NSColor *fg = nil;
    if (active) {
        CGColorRef bg = dark
            ? CGColorCreateGenericRGB(0.980, 0.980, 0.980, 1.0)  // #FAFAFA
            : CGColorCreateGenericRGB(0.094, 0.094, 0.106, 1.0); // #18181B
        xdeskSetChromeBackground(btn, bg);
        CGColorRelease(bg);
        fg = dark
            ? [NSColor colorWithSRGBRed:0.035 green:0.035 blue:0.043 alpha:1.0]
            : [NSColor whiteColor];
    } else {
        xdeskSetChromeBackground(btn, NSColor.clearColor.CGColor);
        fg = dark
            ? [NSColor colorWithSRGBRed:0.631 green:0.631 blue:0.667 alpha:1.0]  // #A1A1AA
            : [NSColor colorWithSRGBRed:0.322 green:0.322 blue:0.357 alpha:1.0]; // #52525B
    }
    btn.attributedTitle = [[NSAttributedString alloc] initWithString:btn.title attributes:@{
        NSForegroundColorAttributeName: fg,
        NSFontAttributeName: [NSFont systemFontOfSize:11.0 weight:(active ? NSFontWeightSemibold : NSFontWeightMedium)],
    }];
}

void styleActionButton(NSButton *btn, BOOL danger, BOOL dark) {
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
        xdeskSetChromeBackground(btn, bg);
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
        xdeskSetChromeBackground(btn, bg);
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

void styleToggleButton(NSButton *btn, BOOL active, BOOL dark) {
    if (!active) {
        styleActionButton(btn, NO, dark);
        return;
    }
    styleSegmentButton(btn, YES, dark);
    btn.layer.cornerRadius = 5.5;
    btn.layer.borderWidth = 1.0;
    btn.layer.borderColor = btn.layer.backgroundColor;

}

NSTextField *makeHudTextField(NSString *text, CGFloat size, NSColor *color) {
    NSTextField *tf = [NSTextField labelWithString:text];
    tf.font = [NSFont monospacedSystemFontOfSize:size weight:NSFontWeightMedium];
    tf.textColor = color;
    tf.backgroundColor = [NSColor clearColor];
    tf.bordered = NO;
    tf.editable = NO;
    tf.selectable = NO;
    return tf;
}

static void trackChromeHover(NSView *view) {
    NSTrackingAreaOptions opts = NSTrackingMouseEnteredAndExited | NSTrackingActiveInKeyWindow | NSTrackingInVisibleRect;
    [view addTrackingArea:[[NSTrackingArea alloc] initWithRect:NSZeroRect options:opts owner:view userInfo:nil]];
}

@implementation XDeskChromePill
- (instancetype)initWithFrame:(NSRect)frame {
    self = [super initWithFrame:frame];
    if (!self) return nil;
    trackChromeHover(self);
    self.wantsLayer = YES;
    self.layer.cornerRadius = 6;
    self.layer.borderWidth = 1;

    _statusDot = [[NSView alloc] initWithFrame:NSZeroRect];
    _statusDot.wantsLayer = YES;
    _statusDot.layer.backgroundColor = [NSColor colorWithWhite:0.55 alpha:1].CGColor;
    [self addSubview:_statusDot];

    _label = makeHudTextField(@"", 11, NSColor.secondaryLabelColor);
    _label.font = [NSFont monospacedDigitSystemFontOfSize:11 weight:NSFontWeightMedium];
    _label.lineBreakMode = NSLineBreakByTruncatingTail;
    [self addSubview:_label];

    _infoIcon = [[NSImageView alloc] initWithFrame:NSZeroRect];
    _infoIcon.image = [NSImage imageWithSystemSymbolName:@"info.circle" accessibilityDescription:nil];
    _infoIcon.imageScaling = NSImageScaleProportionallyUpOrDown;
    [self addSubview:_infoIcon];
    return self;
}

- (void)fitAtX:(CGFloat)x availableWidth:(CGFloat)available {
    self.hidden = available < 96;
    if (self.hidden) return;

    // Reserve both ends first. Only the summary can truncate.
    const CGFloat pad = 8, gap = 7, dot = 7, icon = 14, height = 26;
    CGFloat fixed = 2 * (pad + gap) + dot + icon;
    CGFloat width = MIN(available, MAX(96, ceil(self.label.cell.cellSize.width) + fixed));
    self.frame = NSMakeRect(x, 7, width, height);
    self.statusDot.frame = NSMakeRect(pad, (height - dot) / 2, dot, dot);
    self.statusDot.layer.cornerRadius = dot / 2;
    self.label.frame = NSMakeRect(pad + dot + gap, 5, width - fixed, 16);
    self.infoIcon.frame = NSMakeRect(width - pad - icon, (height - icon) / 2, icon, icon);
}

- (void)mouseEntered:(NSEvent *)event { chromeHover(self, YES); }
- (void)mouseExited:(NSEvent *)event { chromeHover(self, NO); }
@end

@interface XDeskChromeButton : NSButton
@end

@implementation XDeskChromeButton
- (void)resetChromeHover {
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *context) {
        context.duration = 0;
        self.animator.alphaValue = 1.0;
    } completionHandler:nil];
    self.alphaValue = 1.0;
}
- (void)setEnabled:(BOOL)enabled {
    [super setEnabled:enabled];
    if (!enabled) [self resetChromeHover];
}
- (void)setHidden:(BOOL)hidden {
    [super setHidden:hidden];
    if (hidden) [self resetChromeHover];
}
- (void)mouseEntered:(NSEvent *)event { if (self.enabled && !self.hidden) chromeHover(self, YES); }
- (void)mouseExited:(NSEvent *)event { chromeHover(self, NO); }
- (void)mouseDown:(NSEvent *)event {
    if (self.enabled) xdeskAnimatePress(self);
    [super mouseDown:event];
}
@end

NSButton *makeChromeBtn(NSString *title, NSRect frame, id target, SEL action) {
    XDeskChromeButton *btn = [[XDeskChromeButton alloc] initWithFrame:frame];
    trackChromeHover(btn);
    btn.title = title;
    btn.target = target;
    btn.action = action;
    btn.focusRingType = NSFocusRingTypeNone;
    return btn;
}

void applyXDeskAppIcon(void) {
    NSString *exeDir = [[NSBundle mainBundle].executablePath stringByDeletingLastPathComponent];
    NSArray<NSString *> *candidates = @[
        [exeDir stringByAppendingPathComponent:@"icon.icns"],
        [exeDir stringByAppendingPathComponent:@"../Resources/icon.icns"],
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

//go:build darwin && cgo

#import "locale_darwin.h"
#import "ui_darwin_internal.h"
#import <Cocoa/Cocoa.h>
#import <QuartzCore/QuartzCore.h>

@implementation XDeskMenuItemSpec
+ (instancetype)itemWithTitle:(NSString *)title hint:(NSString *)hint checked:(BOOL)checked danger:(BOOL)danger handler:(void (^)(void))handler {
    XDeskMenuItemSpec *s = [XDeskMenuItemSpec new];
    s.title = title ?: @"";
    s.hint = hint;
    s.checked = checked;
    s.danger = danger;
    s.handler = handler;
    return s;
}
+ (instancetype)separator {
    XDeskMenuItemSpec *s = [XDeskMenuItemSpec new];
    s.isSeparator = YES;
    return s;
}
+ (instancetype)header:(NSString *)title {
    XDeskMenuItemSpec *s = [XDeskMenuItemSpec new];
    s.isHeader = YES;
    s.title = title ?: @"";
    return s;
}
@end

@interface XDeskShadcnMenuRow : NSView
@property (nonatomic, strong) XDeskMenuItemSpec *spec;
@property (nonatomic, assign) BOOL hovered;
@property (nonatomic, assign) BOOL dark;
@property (nonatomic, strong) NSTrackingArea *trackArea;
@property (nonatomic, copy) void (^onSelect)(XDeskMenuItemSpec *spec);
@property (nonatomic, copy) void (^onHover)(XDeskShadcnMenuRow *row, BOOL inside);
@end

@implementation XDeskShadcnMenuRow
- (instancetype)initWithFrame:(NSRect)frame spec:(XDeskMenuItemSpec *)spec dark:(BOOL)dark {
    self = [super initWithFrame:frame];
    if (self) {
        _spec = spec;
        _dark = dark;
        self.wantsLayer = YES;
        self.layer.cornerRadius = 5.0;
        self.layer.backgroundColor = NSColor.clearColor.CGColor;

        if (spec.checked) {
            NSTextField *chk = [NSTextField labelWithString:@"✓"];
            chk.font = [NSFont systemFontOfSize:11.5 weight:NSFontWeightSemibold];
            chk.textColor = [NSColor colorWithWhite:dark ? 0.98 : 0.10 alpha:1.0];
            chk.alignment = NSTextAlignmentCenter;
            chk.frame = NSMakeRect(4, 5, 16, 16);
            [self addSubview:chk];
        }

        CGFloat rightMargin = 10.0;
        if (spec.hint.length > 0) {
            NSTextField *hintLbl = [NSTextField labelWithString:spec.hint];
            hintLbl.font = [NSFont monospacedSystemFontOfSize:10.5 weight:NSFontWeightRegular];
            hintLbl.textColor = dark
                ? [NSColor colorWithSRGBRed:0.631 green:0.631 blue:0.667 alpha:1.0]
                : [NSColor colorWithSRGBRed:0.443 green:0.443 blue:0.478 alpha:1.0];
            NSSize hsz = [hintLbl sizeThatFits:NSMakeSize(120, 16)];
            CGFloat hw = ceil(hsz.width) + 4.0;
            hintLbl.frame = NSMakeRect(frame.size.width - hw - 8.0, 5.5, hw, 15.0);
            [self addSubview:hintLbl];
            rightMargin = hw + 14.0;
        }

        NSTextField *lbl = [NSTextField labelWithString:spec.title ?: @""];
        lbl.font = [NSFont systemFontOfSize:12.0 weight:spec.danger ? NSFontWeightMedium : NSFontWeightRegular];
        lbl.lineBreakMode = NSLineBreakByTruncatingTail;
        if (spec.danger) {
            lbl.textColor = dark
                ? [NSColor colorWithSRGBRed:0.973 green:0.443 blue:0.443 alpha:1.0] // #F87171
                : [NSColor colorWithSRGBRed:0.863 green:0.149 blue:0.149 alpha:1.0]; // #DC2626
        } else {
            lbl.textColor = dark
                ? [NSColor colorWithSRGBRed:0.980 green:0.980 blue:0.980 alpha:1.0] // #FAFAFA
                : [NSColor colorWithSRGBRed:0.094 green:0.094 blue:0.106 alpha:1.0]; // #18181B
        }
        lbl.frame = NSMakeRect(22.0, 5.0, MAX(40.0, frame.size.width - 22.0 - rightMargin), 16.0);
        [self addSubview:lbl];
    }
    return self;
}

- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (self.trackArea) [self removeTrackingArea:self.trackArea];
    self.trackArea = [[NSTrackingArea alloc] initWithRect:self.bounds
                                                  options:(NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways)
                                                    owner:self
                                                 userInfo:nil];
    [self addTrackingArea:self.trackArea];
}

- (void)applyHoverColor {
    if (!self.hovered) {
        xdeskSetChromeBackground(self, NSColor.clearColor.CGColor);
        return;
    }
    CGColorRef bg = NULL;
    if (self.spec.danger) {
        bg = self.dark
            ? CGColorCreateGenericRGB(0.231, 0.094, 0.110, 1.0) // #3B181C
            : CGColorCreateGenericRGB(0.996, 0.949, 0.949, 1.0); // #FEF2F2
    } else {
        bg = self.dark
            ? CGColorCreateGenericRGB(0.153, 0.153, 0.165, 1.0) // #27272A
            : CGColorCreateGenericRGB(0.957, 0.957, 0.961, 1.0); // #F4F4F5
    }
    xdeskSetChromeBackground(self, bg);
    CGColorRelease(bg);
}

- (void)mouseEntered:(NSEvent *)event {
    if (self.onHover) self.onHover(self, YES);
}

- (void)mouseExited:(NSEvent *)event {
    if (self.onHover) self.onHover(self, NO);
}

- (void)mouseUp:(NSEvent *)event {
    if (self.onSelect) {
        self.onSelect(self.spec);
    }
}
@end

@interface XDeskShadcnMenuSurface : NSView
@property (nonatomic, strong) NSTrackingArea *cursorTrackingArea;
@end

@implementation XDeskShadcnMenuSurface
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (self.cursorTrackingArea) [self removeTrackingArea:self.cursorTrackingArea];
    // The menu is a nonactivating panel, so its cursor must work while
    // the underlying video window stays key.
    NSTrackingAreaOptions opts = NSTrackingCursorUpdate | NSTrackingMouseEnteredAndExited |
        NSTrackingActiveAlways | NSTrackingInVisibleRect;
    self.cursorTrackingArea = [[NSTrackingArea alloc] initWithRect:NSZeroRect options:opts owner:self userInfo:nil];
    [self addTrackingArea:self.cursorTrackingArea];
}

- (void)resetCursorRects {
    [super resetCursorRects];
    [self addCursorRect:self.bounds cursor:[NSCursor arrowCursor]];
}

- (void)mouseEntered:(NSEvent *)event {
    [[NSCursor arrowCursor] set];
}

- (void)cursorUpdate:(NSEvent *)event {
    [[NSCursor arrowCursor] set];
}
@end

static NSPanel *gShadcnMenuPanel = nil;
static id gShadcnMenuLocalMon = nil;
static id gShadcnMenuGlobalMon = nil;
static CFAbsoluteTime gLastMenuDismissAt = 0;

BOOL xdeskShadcnMenuContainsPointer(void) {
    // A content-view hit test in the video window cannot detect this panel
    // because it is a separate window.
    return gShadcnMenuPanel.isVisible && NSPointInRect(NSEvent.mouseLocation, gShadcnMenuPanel.frame);
}

void xdeskDismissShadcnMenu(void) {
    if (gShadcnMenuLocalMon) {
        [NSEvent removeMonitor:gShadcnMenuLocalMon];
        gShadcnMenuLocalMon = nil;
    }
    if (gShadcnMenuGlobalMon) {
        [NSEvent removeMonitor:gShadcnMenuGlobalMon];
        gShadcnMenuGlobalMon = nil;
    }
    if (gShadcnMenuPanel) {
        [gShadcnMenuPanel orderOut:nil];
        gShadcnMenuPanel = nil;
        gLastMenuDismissAt = CFAbsoluteTimeGetCurrent();
    }
}

void xdeskShowShadcnSubmenu(NSWindow *parentWindow, NSView *anchorView, NSArray<XDeskMenuItemSpec *> *items) {
    // This handoff follows a deliberate menu selection, so it should not
    // inherit the click-through debounce used by the toolbar button.
    gLastMenuDismissAt = 0;
    xdeskShowShadcnMenu(parentWindow, anchorView, items);
}

void xdeskShowShadcnMenu(NSWindow *parentWindow, NSView *anchorView, NSArray<XDeskMenuItemSpec *> *items) {
    if (!parentWindow || !anchorView || !items.count) return;
    if (gShadcnMenuPanel) {
        xdeskDismissShadcnMenu();
        return;
    }
    if (CFAbsoluteTimeGetCurrent() - gLastMenuDismissAt < 0.18) {
        return;
    }

    BOOL dark = (parentWindow.styleMask & NSWindowStyleMaskFullScreen) || isDarkAppearance();
    CGFloat pad = 5.0;
    CGFloat rowH = 24.0;
    CGFloat hdrH = 19.0;
    CGFloat sepH = 7.0;
    CGFloat menuW = XDUseEnglish() ? 292.0 : 246.0;
    CGFloat totalH = pad * 2.0;
    for (XDeskMenuItemSpec *sp in items) {
        if (sp.isSeparator) totalH += sepH;
        else if (sp.isHeader) totalH += hdrH;
        else totalH += rowH;
    }

    NSRect anchorInWin = [anchorView convertRect:anchorView.bounds toView:nil];
    NSRect anchorOnScreen = [parentWindow convertRectToScreen:anchorInWin];
    CGFloat px = anchorOnScreen.origin.x;
    CGFloat menuH = totalH;
    CGFloat py = anchorOnScreen.origin.y - menuH - 4.0;

    NSScreen *scr = parentWindow.screen ?: NSScreen.mainScreen;
    if (scr) {
        NSRect vf = scr.visibleFrame;
        if (px + menuW > NSMaxX(vf) - 8.0) px = NSMaxX(vf) - menuW - 8.0;
        if (px < NSMinX(vf) + 8.0) px = NSMinX(vf) + 8.0;
        menuH = MIN(totalH, MAX(rowH, NSHeight(vf) - 16.0));
        CGFloat above = NSMaxY(anchorOnScreen) + 4.0;
        if (py < NSMinY(vf) + 8.0 && above + menuH <= NSMaxY(vf) - 8.0) py = above;
        py = MAX(NSMinY(vf) + 8.0, MIN(py, NSMaxY(vf) - menuH - 8.0));
    }

    NSPanel *panel = [[NSPanel alloc] initWithContentRect:NSMakeRect(px, py, menuW, menuH)
                                                styleMask:(NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel)
                                                  backing:NSBackingStoreBuffered
                                                    defer:NO];
    panel.opaque = NO;
    panel.backgroundColor = [NSColor clearColor];
    panel.hasShadow = YES;
    panel.level = NSPopUpMenuWindowLevel;
    panel.collectionBehavior |= NSWindowCollectionBehaviorFullScreenAuxiliary | NSWindowCollectionBehaviorMoveToActiveSpace;
    panel.hidesOnDeactivate = YES;

    NSView *box = [[XDeskShadcnMenuSurface alloc] initWithFrame:NSMakeRect(0, 0, menuW, totalH)];
    box.wantsLayer = YES;
    CGColorRef bg = dark
        ? CGColorCreateGenericRGB(0.094, 0.094, 0.106, 0.98) // #18181B
        : CGColorCreateGenericRGB(1.0, 1.0, 1.0, 0.98);
    CGColorRef bd = dark
        ? CGColorCreateGenericRGB(0.247, 0.247, 0.275, 1.0) // #3F3F46
        : CGColorCreateGenericRGB(0.894, 0.894, 0.906, 1.0); // #E4E4E7
    box.layer.backgroundColor = bg;
    box.layer.borderColor = bd;
    box.layer.borderWidth = 1.0;
    box.layer.cornerRadius = 8.0;
    CGColorRelease(bg);
    CGColorRelease(bd);

    __block __weak XDeskShadcnMenuRow *selectedRow = nil;
    __block BOOL pointerSelection = NO;
    void (^selectRow)(XDeskShadcnMenuRow *, BOOL) = ^(XDeskShadcnMenuRow *row, BOOL fromPointer) {
        XDeskShadcnMenuRow *previous = selectedRow;
        pointerSelection = fromPointer;
        if (previous == row) return;
        previous.hovered = NO;
        [previous applyHoverColor];
        selectedRow = row;
        row.hovered = YES;
        [row applyHoverColor];
    };

    CGFloat curY = totalH - pad;
    for (XDeskMenuItemSpec *sp in items) {
        if (sp.isSeparator) {
            curY -= sepH;
            NSView *line = [[NSView alloc] initWithFrame:NSMakeRect(1.0, curY + 4.0, menuW - 2.0, 1.0)];
            line.wantsLayer = YES;
            CGColorRef sc = dark
                ? CGColorCreateGenericRGB(0.153, 0.153, 0.165, 1.0)
                : CGColorCreateGenericRGB(0.894, 0.894, 0.906, 1.0);
            line.layer.backgroundColor = sc;
            CGColorRelease(sc);
            [box addSubview:line];
            continue;
        }
        if (sp.isHeader) {
            curY -= hdrH;
            NSTextField *hdr = [NSTextField labelWithString:sp.title ?: @""];
            hdr.font = [NSFont systemFontOfSize:10.5 weight:NSFontWeightSemibold];
            hdr.textColor = dark
                ? [NSColor colorWithSRGBRed:0.631 green:0.631 blue:0.667 alpha:1.0]
                : [NSColor colorWithSRGBRed:0.443 green:0.443 blue:0.478 alpha:1.0];
            hdr.frame = NSMakeRect(pad + 8.0, curY + 3.0, menuW - pad * 2.0 - 16.0, 14.0);
            [box addSubview:hdr];
            continue;
        }
        curY -= rowH;
        XDeskShadcnMenuRow *row = [[XDeskShadcnMenuRow alloc] initWithFrame:NSMakeRect(pad, curY, menuW - pad * 2.0, rowH) spec:sp dark:dark];
        row.onHover = ^(XDeskShadcnMenuRow *hovered, BOOL inside) {
            if (inside) selectRow(hovered, YES);
            else if (pointerSelection && selectedRow == hovered) selectRow(nil, YES);
        };
        row.onSelect = ^(XDeskMenuItemSpec *chosen) {
            void (^fn)(void) = chosen.handler;
            xdeskDismissShadcnMenu();
            if (fn) fn();
        };
        [box addSubview:row];
    }

    panel.animationBehavior = NSWindowAnimationBehaviorNone;
    if (menuH < totalH) {
        NSScrollView *scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, menuW, menuH)];
        scroll.hasVerticalScroller = YES;
        scroll.scrollerStyle = NSScrollerStyleOverlay;
        scroll.drawsBackground = NO;
        scroll.documentView = box;
        scroll.wantsLayer = YES;
        scroll.layer.cornerRadius = 7;
        scroll.layer.masksToBounds = YES;
        panel.contentView = scroll;
        [box scrollPoint:NSMakePoint(0, totalH - menuH)];
    } else {
        panel.contentView = box;
    }
    xdeskAnimatePanelEntry(panel.contentView);
    gShadcnMenuPanel = panel;
    [panel orderFront:nil];
    if (xdeskShadcnMenuContainsPointer()) [[NSCursor arrowCursor] set];

    gShadcnMenuLocalMon = [NSEvent addLocalMonitorForEventsMatchingMask:(NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown | NSEventMaskKeyDown)
                                                                handler:^NSEvent *(NSEvent *ev) {
        if (!gShadcnMenuPanel) return ev;
        if (ev.type == NSEventTypeKeyDown) {
            if (ev.keyCode == 53) { // Escape
                xdeskDismissShadcnMenu();
                return nil;
            }
            BOOL up = ev.keyCode == 126, down = ev.keyCode == 125;
            if (up || down) {
                NSArray *rows = [box.subviews filteredArrayUsingPredicate:[NSPredicate predicateWithBlock:^BOOL(NSView *view, NSDictionary *bindings) {
                    return [view isKindOfClass:XDeskShadcnMenuRow.class];
                }]];
                if (rows.count == 0) return nil;
                NSInteger n = (NSInteger)rows.count;
                XDeskShadcnMenuRow *current = selectedRow;
                NSUInteger index = current ? [rows indexOfObjectIdenticalTo:current] : NSNotFound;
                NSInteger i = index == NSNotFound ? (up ? 0 : -1) : (NSInteger)index;
                XDeskShadcnMenuRow *next = rows[(i + n + (up ? -1 : 1)) % n];
                selectRow(next, NO);
                [next scrollRectToVisible:next.bounds];
                return nil;
            }
            if (ev.keyCode == 36 || ev.keyCode == 49 || ev.keyCode == 76) {
                XDeskShadcnMenuRow *current = selectedRow;
                if (current.onSelect && !ev.isARepeat) current.onSelect(current.spec);
                return nil;
            }
            return ev;
        }
        if (ev.window != gShadcnMenuPanel) {
            xdeskDismissShadcnMenu();
        }
        return ev;
    }];
    gShadcnMenuGlobalMon = [NSEvent addGlobalMonitorForEventsMatchingMask:(NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown)
                                                                  handler:^(__unused NSEvent *ev) {
        xdeskDismissShadcnMenu();
    }];
}

@interface XDeskKeyPanel : NSPanel
@property (nonatomic, copy) void (^onEscape)(void);
@end

@implementation XDeskKeyPanel
- (BOOL)canBecomeKeyWindow { return YES; }
- (BOOL)canBecomeMainWindow { return NO; }
- (BOOL)performKeyEquivalent:(NSEvent *)event {
    if (self.onEscape && [event.charactersIgnoringModifiers isEqualToString:@"\033"]) {
        self.onEscape();
        return YES;
    }
    return [super performKeyEquivalent:event];
}
@end

@interface XDeskShadcnConfirmTarget : NSObject
@property (nonatomic, strong) NSPanel *panel;
@property (nonatomic, copy) void (^onConfirm)(void);
@property (nonatomic, copy) void (^onCancel)(void);
@end

static XDeskShadcnConfirmTarget *gConfirmTarget = nil;

@implementation XDeskShadcnConfirmTarget
- (void)cancelAction:(id)sender {
    void (^fn)(void) = self.onCancel;
    [self closeDialog];
    if (fn) fn();
}
- (void)confirmAction:(id)sender {
    void (^fn)(void) = self.onConfirm;
    [self closeDialog];
    if (fn) fn();
}
- (void)closeDialog {
    NSPanel *panel = self.panel;
    self.panel = nil;
    self.onConfirm = nil;
    if (gConfirmTarget == self) gConfirmTarget = nil;
    [panel orderOut:nil];
}
@end

void xdeskDismissShadcnConfirm(void) {
    [gConfirmTarget closeDialog];
}

BOOL xdeskShadcnConfirmVisible(void) {
    return gConfirmTarget.panel.isVisible;
}

static void showShadcnConfirm(NSWindow *parentWindow, NSString *title, NSString *message, NSString *safeCancelTitle, NSString *confirmTitle, BOOL danger, void (^onCancel)(void), void (^onConfirm)(void)) {
    if (!parentWindow) return;
    xdeskDismissShadcnConfirm();

    BOOL dark = (parentWindow.styleMask & NSWindowStyleMaskFullScreen) || isDarkAppearance();
    CGFloat w = XDUseEnglish() ? 400.0 : 360.0, h = 148.0;
    NSRect pf = parentWindow.frame;
    NSRect frame = NSMakeRect(NSMidX(pf) - w * 0.5, NSMidY(pf) - h * 0.5, w, h);

    XDeskKeyPanel *panel = [[XDeskKeyPanel alloc] initWithContentRect:frame
                                                      styleMask:NSWindowStyleMaskBorderless
                                                        backing:NSBackingStoreBuffered
                                                          defer:NO];
    panel.opaque = NO;
    panel.backgroundColor = [NSColor clearColor];
    panel.hasShadow = YES;
    panel.level = NSFloatingWindowLevel;
    panel.collectionBehavior |= NSWindowCollectionBehaviorFullScreenAuxiliary | NSWindowCollectionBehaviorMoveToActiveSpace;

    XDeskShadcnConfirmTarget *target = [XDeskShadcnConfirmTarget new];
    target.panel = panel;
    target.onConfirm = onConfirm;
    target.onCancel = onCancel;
    gConfirmTarget = target;

    NSView *box = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, w, h)];
    box.wantsLayer = YES;
    CGColorRef bg = dark
        ? CGColorCreateGenericRGB(0.094, 0.094, 0.106, 1.0)
        : CGColorCreateGenericRGB(1.0, 1.0, 1.0, 1.0);
    CGColorRef bd = dark
        ? CGColorCreateGenericRGB(0.247, 0.247, 0.275, 1.0)
        : CGColorCreateGenericRGB(0.894, 0.894, 0.906, 1.0);
    box.layer.backgroundColor = bg;
    box.layer.borderColor = bd;
    box.layer.borderWidth = 1.0;
    box.layer.cornerRadius = 12.0;
    CGColorRelease(bg);
    CGColorRelease(bd);

    NSTextField *tLbl = [NSTextField labelWithString:title ?: @""];
    tLbl.font = [NSFont systemFontOfSize:14.5 weight:NSFontWeightSemibold];
    tLbl.textColor = dark
        ? [NSColor colorWithSRGBRed:0.980 green:0.980 blue:0.980 alpha:1.0]
        : [NSColor colorWithSRGBRed:0.094 green:0.094 blue:0.106 alpha:1.0];
    tLbl.frame = NSMakeRect(20, h - 42, w - 40, 20);
    [box addSubview:tLbl];

    NSTextField *mLbl = [NSTextField wrappingLabelWithString:message ?: @""];
    mLbl.font = [NSFont systemFontOfSize:12.5 weight:NSFontWeightRegular];
    mLbl.textColor = dark
        ? [NSColor colorWithSRGBRed:0.631 green:0.631 blue:0.667 alpha:1.0]
        : [NSColor colorWithSRGBRed:0.443 green:0.443 blue:0.478 alpha:1.0];
    mLbl.frame = NSMakeRect(20, 56, w - 40, 44);
    [box addSubview:mLbl];

    CGFloat okWidth = XDUseEnglish() ? 120.0 : 74.0;
    CGFloat cancelWidth = safeCancelTitle ? (XDUseEnglish() ? 120.0 : 86.0) : 70.0;
    NSButton *cancelBtn = makeChromeBtn(safeCancelTitle ?: XDText(@"取消", @"Cancel"), NSMakeRect(w - 28 - okWidth - cancelWidth, 16, cancelWidth, 30), target, @selector(cancelAction:));
    styleActionButton(cancelBtn, NO, dark);
    cancelBtn.keyEquivalent = safeCancelTitle ? @"\r" : @"\033";
    [box addSubview:cancelBtn];

    NSButton *okBtn = makeChromeBtn(confirmTitle ?: XDText(@"确认", @"Confirm"), NSMakeRect(w - 20 - okWidth, 16, okWidth, 30), target, @selector(confirmAction:));
    styleActionButton(okBtn, danger, dark);
    okBtn.keyEquivalent = safeCancelTitle ? @"" : @"\r";
    [box addSubview:okBtn];

    panel.animationBehavior = NSWindowAnimationBehaviorNone;
    panel.contentView = box;
    if (safeCancelTitle) {
        __weak XDeskShadcnConfirmTarget *weakTarget = target;
        panel.onEscape = ^{ [weakTarget cancelAction:nil]; };
        panel.defaultButtonCell = cancelBtn.cell;
        panel.initialFirstResponder = cancelBtn;
    }
    xdeskAnimatePanelEntry(box);
    [panel makeKeyAndOrderFront:nil];
    if (safeCancelTitle) [panel makeFirstResponder:cancelBtn];
}

void xdeskShowShadcnConfirm(NSWindow *parentWindow, NSString *title, NSString *message, NSString *confirmTitle, BOOL danger, void (^onConfirm)(void)) {
    showShadcnConfirm(parentWindow, title, message, nil, confirmTitle, danger, nil, onConfirm);
}

void xdeskShowShadcnConfirmDefaultCancel(NSWindow *parentWindow, NSString *title, NSString *message, NSString *cancelTitle, NSString *confirmTitle, void (^onCancel)(void), void (^onConfirm)(void)) {
    showShadcnConfirm(parentWindow, title, message, cancelTitle, confirmTitle, YES, onCancel, onConfirm);
}

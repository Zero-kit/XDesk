#pragma once

#import <Cocoa/Cocoa.h>

@interface XDeskPassthroughBox : NSVisualEffectView
@end

@interface XDeskTitleBar : NSView
@property (nonatomic, strong) NSTrackingArea *barTrackingArea;
@property (nonatomic, copy) void (^onAppearanceChange)(void);
@end

@interface XDeskDisplayTabButton : NSButton
@property (nonatomic) uint32_t displayID;
@property (nonatomic, weak) NSView *toolbar;
@property (nonatomic, strong) NSButton *closeButton;
@property (nonatomic, strong) NSTrackingArea *hoverArea;
@property (nonatomic) BOOL removable;
@property (nonatomic) BOOL activeTab;
@property (nonatomic) BOOL hovered;
- (void)updateCloseButton;
@end

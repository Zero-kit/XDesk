#import "locale_darwin.h"
#import "ui_darwin.h"
#import "ui_darwin_internal.h"

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

@interface XDeskFMBridge : NSObject <WKScriptMessageHandler>
@property (nonatomic, weak) NSWindow *window;
@end

@implementation XDeskFMBridge
- (void)userContentController:(WKUserContentController *)userContentController didReceiveScriptMessage:(WKScriptMessage *)message {
    (void)userContentController;
    if (!self.window || ![message.body isKindOfClass:[NSString class]]) return;
    NSString *act = (NSString *)message.body;
    if ([act isEqualToString:@"drag"]) {
        NSEvent *ev = [NSApp currentEvent];
        if (ev) {
            [self.window performWindowDragWithEvent:ev];
        }
    } else if ([act isEqualToString:@"zoom"]) {
        [self.window performZoom:nil];
    }
}
@end

static NSWindow *gFileManagerWindow = nil;
static WKWebView *gFileManagerWebView = nil;

void xdesk_viewer_open_file_manager(const char *url_str, const char *title_str) {
    NSString *urlString = url_str ? [NSString stringWithUTF8String:url_str] : @"";
    NSString *winTitle = title_str ? [NSString stringWithUTF8String:title_str] : XDText(@"XDesk 文件传输", @"XDesk File Transfer");
    if (!urlString.length) return;
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!gFileManagerWindow) {
            NSRect frame = NSMakeRect(0, 0, 980, 660);
            NSWindowStyleMask mask = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable | NSWindowStyleMaskFullSizeContentView;
            NSWindow *fmWin = [[NSWindow alloc] initWithContentRect:frame styleMask:mask backing:NSBackingStoreBuffered defer:NO];
            fmWin.title = winTitle;
            fmWin.titleVisibility = NSWindowTitleHidden;
            fmWin.titlebarAppearsTransparent = YES;
            fmWin.movableByWindowBackground = YES;
            fmWin.minSize = NSMakeSize(760, 480);
            fmWin.releasedWhenClosed = NO;
            fmWin.backgroundColor = isDarkAppearance()
                ? [NSColor colorWithSRGBRed:0.035 green:0.035 blue:0.043 alpha:1.0]
                : [NSColor colorWithSRGBRed:0.980 green:0.980 blue:0.980 alpha:1.0];
            [fmWin center];

            WKWebViewConfiguration *cfg = [[WKWebViewConfiguration alloc] init];
            XDeskFMBridge *bridge = [XDeskFMBridge new];
            bridge.window = fmWin;
            [cfg.userContentController addScriptMessageHandler:bridge name:@"xdeskWindow"];
            WKWebView *wv = [[WKWebView alloc] initWithFrame:fmWin.contentView.bounds configuration:cfg];
            wv.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
            [wv setValue:@NO forKey:@"drawsBackground"];
            [fmWin.contentView addSubview:wv];

            gFileManagerWindow = fmWin;
            gFileManagerWebView = wv;

            NSString *finalURL = urlString;
            if (![finalURL containsString:@"mac_inset="]) {
                finalURL = [finalURL containsString:@"?"]
                    ? [finalURL stringByAppendingString:@"&mac_inset=1"]
                    : [finalURL stringByAppendingString:@"?mac_inset=1"];
            }
            NSURL *nsURL = [NSURL URLWithString:finalURL];
            if (nsURL) {
                [wv loadRequest:[NSURLRequest requestWithURL:nsURL]];
            }
        } else {
            gFileManagerWindow.title = winTitle;
        }
        [gFileManagerWindow makeKeyAndOrderFront:nil];
        [NSApp activateIgnoringOtherApps:YES];
    });
}

void xdesk_viewer_close_file_manager(void) {
    if (gFileManagerWindow) {
        [gFileManagerWindow close];
        gFileManagerWindow = nil;
        gFileManagerWebView = nil;
    }
}

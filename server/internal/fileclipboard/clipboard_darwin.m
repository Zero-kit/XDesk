//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <CoreFoundation/CoreFoundation.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

extern char *xdeskFileClipResolve(uint64_t generation, int index);
static NSPasteboardType const XDeskClipboardMarker = @"io.xdesk.clipboard-files";
static NSArray *XDeskFileProviders;
static NSInteger XDeskClipboardChange;

@interface XDeskFilePasteboardProvider : NSObject<NSPasteboardItemDataProvider>
@property uint64_t generation;
@property int index;
@end

@implementation XDeskFilePasteboardProvider
- (void)pasteboard:(NSPasteboard *)pasteboard item:(NSPasteboardItem *)item provideDataForType:(NSPasteboardType)type {
    if (![type isEqualToString:NSPasteboardTypeFileURL]) return;
    char *path = xdeskFileClipResolve(self.generation, self.index);
    if (!path) return;
    NSString *file = [[NSFileManager defaultManager] stringWithFileSystemRepresentation:path length:strlen(path)];
    free(path);
    if (file) [item setString:[NSURL fileURLWithPath:file].absoluteString forType:type];
}
@end

long xdesk_file_clip_sequence(void) {
    @autoreleasepool { return NSPasteboard.generalPasteboard.changeCount; }
}

char *xdesk_file_clip_read(void) {
    @autoreleasepool {
        NSPasteboard *board = NSPasteboard.generalPasteboard;
        if (!board) return NULL;
        if ([board availableTypeFromArray:@[XDeskClipboardMarker]]) return strdup("[]");
        NSArray *urls = [board readObjectsForClasses:@[NSURL.class]
                                             options:@{ NSPasteboardURLReadingFileURLsOnlyKey: @YES }];
        if (!urls.count || urls.count > 32) return strdup("[]");
        NSMutableArray<NSString *> *paths = [NSMutableArray arrayWithCapacity:urls.count];
        for (NSURL *url in urls) if (url.isFileURL && url.path) [paths addObject:url.path];
        NSData *data = [NSJSONSerialization dataWithJSONObject:paths options:0 error:NULL];
        NSString *json = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
        return json ? strdup(json.UTF8String) : NULL;
    }
}

int xdesk_file_clip_offer(uint64_t generation, int count) {
    @autoreleasepool {
        NSPasteboard *board = NSPasteboard.generalPasteboard;
        if (!board || count <= 0 || count > 32) return 0;
        NSMutableArray<NSPasteboardItem *> *items = [NSMutableArray arrayWithCapacity:(NSUInteger)count];
        NSMutableArray *providers = [NSMutableArray arrayWithCapacity:(NSUInteger)count];
        for (int i = 0; i < count; i++) {
            XDeskFilePasteboardProvider *provider = [XDeskFilePasteboardProvider new];
            provider.generation = generation;
            provider.index = i;
            NSPasteboardItem *item = [NSPasteboardItem new];
            [item setString:@"1" forType:XDeskClipboardMarker];
            [item setDataProvider:provider forTypes:@[NSPasteboardTypeFileURL]];
            [items addObject:item];
            [providers addObject:provider];
        }
        [board clearContents];
        if (![board writeObjects:items]) return 0;
        XDeskFileProviders = providers;
        XDeskClipboardChange = board.changeCount;
        return 1;
    }
}

void xdesk_file_clip_clear(void) {
    @autoreleasepool {
        if (!XDeskFileProviders) return;
        NSPasteboard *board = NSPasteboard.generalPasteboard;
        if (board.changeCount == XDeskClipboardChange) [board clearContents];
        XDeskFileProviders = nil;
    }
}

void xdesk_file_clip_service(void) {
    @autoreleasepool {
        CFRunLoopRunInMode(kCFRunLoopDefaultMode, 0.001, false);
    }
}

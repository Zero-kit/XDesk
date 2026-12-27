#import "ui_darwin_internal.h"
#include <assert.h>

int main(void) {
    @autoreleasepool {
        for (CGFloat rightX = 300; rightX <= 900; rightX += 60) {
            NSRect normal = xdeskLeftGroupFrame(rightX, 40, NO);
            NSRect full = xdeskLeftGroupFrame(rightX, 40, YES);
            assert(NSMaxX(normal) == rightX - 8 && NSMaxX(full) == NSMaxX(normal));
            assert(NSWidth(full) == NSWidth(normal) + 62);
        }
        // A long name, multiple displays and the wider View only button.
        assert(xdeskDeviceNameWidth(220, 116, YES) + 8 + 24 + 8 + 96 <= 220);
        assert(xdeskDeviceNameWidth(282, 116, YES) == 116);

        BOOL hidden = YES;
        for (int i = 0; i < 3; ++i) {
            assert(xdeskMetricsPanelY(800, 238, 40, YES, hidden) == 548);
            assert(xdeskToolbarMotion(4, 40, &hidden) && !hidden);
            assert(xdeskMetricsPanelY(800, 238, 40, YES, hidden) == 508);
            assert(!xdeskToolbarMotion(43, 40, &hidden) && !hidden);
            assert(!xdeskToolbarMotion(49, 40, &hidden) && hidden);
        }
        assert(xdeskMetricsPanelY(760, 238, 40, NO, NO) == 508);

        NSFont *titleFont = [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold];
        NSFont *codecFont = [NSFont monospacedSystemFontOfSize:10 weight:NSFontWeightSemibold];
        CGFloat hdr = [@"H.265 · HDR10" sizeWithAttributes:@{NSFontAttributeName: codecFont}].width;
        for (NSString *title in @[@"性能监控", @"Metrics"]) {
            CGFloat end = 25 + ceil([title sizeWithAttributes:@{NSFontAttributeName: titleFont}].width) + 2;
            NSRect codec, mode;
            xdeskMetricsBadges(326 - 12, end, hdr, 300, &codec, &mode);
            assert(NSWidth(codec) >= hdr + 8 && NSWidth(mode) >= 44);
            assert(NSMinX(mode) >= end + 8 && NSMaxX(mode) + 6 == NSMinX(codec));
            xdeskMetricsBadges(326 - 12, end, 300, 300, &codec, &mode);
            assert(NSMinX(mode) >= end + 8 && NSWidth(mode) == 44);
        }
    }
    return 0;
}

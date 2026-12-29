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
        CGFloat plainHeight = xdeskMetricsPanelHeight(NO);
        CGFloat fallbackHeight = xdeskMetricsPanelHeight(YES);
        for (int i = 0; i < 3; ++i) {
            assert(xdeskMetricsPanelY(800, plainHeight, 40, YES, hidden) == 502);
            assert(xdeskToolbarMotion(4, 40, &hidden) && !hidden);
            assert(xdeskMetricsPanelY(800, fallbackHeight, 40, YES, hidden) == 446);
            assert(!xdeskToolbarMotion(43, 40, &hidden) && !hidden);
            assert(!xdeskToolbarMotion(49, 40, &hidden) && hidden);
        }
        assert(xdeskMetricsPanelY(760, plainHeight, 40, NO, NO) == 462);

        NSRect plainChart = xdeskMetricsChartRect(NSMakeSize(326, plainHeight), 12, 172, NO);
        NSRect fallbackChart = xdeskMetricsChartRect(NSMakeSize(326, fallbackHeight), 12, 172, YES);
        assert(NSHeight(plainChart) == 102 && NSHeight(fallbackChart) == NSHeight(plainChart));
        assert(NSMinY(fallbackChart) == NSMinY(plainChart) + 16);
        assert(NSHeight(xdeskMetricsChartRect(NSMakeSize(326, 170), 12, 172, YES)) == 0);
        XDeskMetricsCardView *card = [[XDeskMetricsCardView alloc] initWithFrame:NSZeroRect];
        assert([card preferredHeight] == plainHeight);
        [card updateWithJSON:@"{\"fallback_reason\":\"Fallback\"}" videoWidth:0 videoHeight:0 hdr10:NO];
        assert([card preferredHeight] == fallbackHeight);
        [card updateWithJSON:@"{}" videoWidth:0 videoHeight:0 hdr10:NO];
        assert([card preferredHeight] == plainHeight);

        NSButton *button = makeChromeBtn(@"Add", NSMakeRect(0, 0, 30, 24), nil, NULL);
        button.alphaValue = 0.82;
        button.enabled = NO;
        assert(button.alphaValue == 1.0);
        button.enabled = YES;
        button.alphaValue = 0.82;
        button.hidden = YES;
        assert(button.alphaValue == 1.0);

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

//go:build darwin && cgo

#import "locale_darwin.h"
#import "ui_darwin_internal.h"
#import <Cocoa/Cocoa.h>

@interface XDeskMetricsCardView ()
@property (nonatomic, copy) NSDictionary *metricsData;
@property (nonatomic, assign) BOOL hdr10;
@property (nonatomic, assign) int fallbackW;
@property (nonatomic, assign) int fallbackH;
@end

@implementation XDeskMetricsCardView

- (NSView *)hitTest:(NSPoint)point {
    return nil; // Click-through overlay
}

- (BOOL)isFlipped {
    return YES;
}

- (NSString *)fallbackReason {
    id value = self.metricsData[@"fallback_reason"];
    return [value isKindOfClass:[NSString class]] ? value : nil;
}

- (CGFloat)preferredHeight {
    return xdeskMetricsPanelHeight(self.fallbackReason.length > 0);
}

- (void)updateWithJSON:(NSString *)jsonStr videoWidth:(int)vw videoHeight:(int)vh hdr10:(BOOL)hdr10 {
    self.hdr10 = hdr10;
    self.fallbackW = vw;
    self.fallbackH = vh;
    if (jsonStr.length > 0) {
        NSData *data = [jsonStr dataUsingEncoding:NSUTF8StringEncoding];
        id parsed = data ? [NSJSONSerialization JSONObjectWithData:data options:0 error:nil] : nil;
        if ([parsed isKindOfClass:[NSDictionary class]]) {
            self.metricsData = (NSDictionary *)parsed;
        }
    }
    [self setNeedsDisplay:YES];
}

static void drawMetricsText(NSString *str, NSRect rect, NSFont *font, NSColor *color, NSTextAlignment align) {
    if (!str.length) return;
    NSMutableParagraphStyle *ps = [NSMutableParagraphStyle new];
    ps.alignment = align;
    ps.lineBreakMode = NSLineBreakByTruncatingTail;
    [str drawInRect:rect withAttributes:@{
        NSFontAttributeName: font,
        NSForegroundColorAttributeName: color,
        NSParagraphStyleAttributeName: ps,
    }];
}

- (void)drawRect:(NSRect)dirtyRect {
    (void)dirtyRect;
    NSRect b = self.bounds;
    CGFloat w = b.size.width;

    NSColor *cBg = [NSColor colorWithSRGBRed:0.094 green:0.094 blue:0.106 alpha:0.68];
    NSColor *cBorder = [NSColor colorWithSRGBRed:0.247 green:0.247 blue:0.275 alpha:1.0];
    NSColor *cSep = [NSColor colorWithSRGBRed:0.153 green:0.153 blue:0.165 alpha:1.0];
    NSColor *cSubtle = [NSColor colorWithSRGBRed:0.141 green:0.141 blue:0.157 alpha:1.0];
    NSColor *cText = [NSColor colorWithSRGBRed:0.980 green:0.980 blue:0.980 alpha:1.0];
    NSColor *cMuted = [NSColor colorWithSRGBRed:0.631 green:0.631 blue:0.667 alpha:1.0];
    NSColor *cGreen = [NSColor colorWithSRGBRed:0.063 green:0.725 blue:0.506 alpha:1.0];
    NSColor *cAmber = [NSColor colorWithSRGBRed:0.961 green:0.620 blue:0.043 alpha:1.0];
    NSColor *cRed = [NSColor colorWithSRGBRed:0.973 green:0.443 blue:0.443 alpha:1.0];

    // Card background + border
    NSBezierPath *card = [NSBezierPath bezierPathWithRoundedRect:NSInsetRect(b, 0.5, 0.5) xRadius:10.0 yRadius:10.0];
    [cBg setFill];
    [card fill];
    [cBorder setStroke];
    card.lineWidth = 1.0;
    [card stroke];

    NSDictionary *m = self.metricsData ?: @{};
    NSString *modeStr = [m[@"mode"] isKindOfClass:[NSString class]] ? m[@"mode"] : XDText(@"连接中", @"Connecting");
    NSString *codecStr = [m[@"codec"] isKindOfClass:[NSString class]] ? m[@"codec"] : @"—";
    if ([codecStr isEqualToString:@"H.265"]) {
        codecStr = self.hdr10 ? @"H.265 · HDR10" : @"H.265 · SDR";
    }
    int fps = m[@"fps"] ? [m[@"fps"] intValue] : -1;
    int fpsCap = [m[@"fps_cap"] intValue];
    int kbps = m[@"bitrate_kbps"] ? [m[@"bitrate_kbps"] intValue] : -1;
    long long rttMs = m[@"rtt_ms"] ? [m[@"rtt_ms"] longLongValue] : -1;
    long long dropped = [m[@"dropped"] longLongValue];
    int vw = [m[@"width"] intValue] > 0 ? [m[@"width"] intValue] : self.fallbackW;
    int vh = [m[@"height"] intValue] > 0 ? [m[@"height"] intValue] : self.fallbackH;
    BOOL audioOn = [m[@"audio_on"] boolValue];
    NSArray<NSNumber *> *fpsHist = [m[@"fps_history"] isKindOfClass:[NSArray class]] ? m[@"fps_history"] : nil;

    NSFont *fontTitle = [NSFont systemFontOfSize:12.0 weight:NSFontWeightSemibold];
    NSFont *fontLbl = [NSFont systemFontOfSize:10.0 weight:NSFontWeightMedium];
    NSFont *fontVal = [NSFont monospacedSystemFontOfSize:13.0 weight:NSFontWeightSemibold];
    NSFont *fontPill = [NSFont monospacedSystemFontOfSize:10.0 weight:NSFontWeightSemibold];

    // --- Header Row (32px) ---
    CGFloat pad = 12.0;
    CGFloat hdrH = 32.0;
    NSBezierPath *dot = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(pad, (hdrH - 7.0) * 0.5, 7.0, 7.0)];
    [(rttMs < 0 ? cMuted : rttMs <= 35 ? cGreen : rttMs <= 80 ? cAmber : cRed) setFill];
    [dot fill];
    NSString *title = XDText(@"性能监控", @"Metrics");
    CGFloat titleX = pad + 13;
    CGFloat titleW = ceil([title sizeWithAttributes:@{NSFontAttributeName: fontTitle}].width) + 2;
    drawMetricsText(title, NSMakeRect(titleX, 8, titleW, 16), fontTitle, cText, NSTextAlignmentLeft);

    // Codec badge
    NSRect codecRC, modeRC;
    xdeskMetricsBadges(w - pad, titleX + titleW,
                       [codecStr sizeWithAttributes:@{NSFontAttributeName: fontPill}].width,
                       [modeStr sizeWithAttributes:@{NSFontAttributeName: fontLbl}].width, &codecRC, &modeRC);
    NSBezierPath *codecPill = [NSBezierPath bezierPathWithRoundedRect:codecRC xRadius:4.0 yRadius:4.0];
    [cSubtle setFill];
    [codecPill fill];
    [cBorder setStroke];
    [codecPill stroke];
    drawMetricsText(codecStr, NSInsetRect(codecRC, 4, 2), fontPill, cText, NSTextAlignmentCenter);

    // Mode badge
    NSBezierPath *modePill = [NSBezierPath bezierPathWithRoundedRect:modeRC xRadius:4.0 yRadius:4.0];
    [cSubtle setFill];
    [modePill fill];
    [cBorder setStroke];
    [modePill stroke];
    drawMetricsText(modeStr, NSInsetRect(modeRC, 4, 2), fontLbl, cText, NSTextAlignmentCenter);

    // Divider
    [cSep setFill];
    NSRectFill(NSMakeRect(1.0, hdrH, w - 2.0, 1.0));

    // --- 3x3 Metric Grid ---
    CGFloat gridTop = hdrH + 10.0;
    CGFloat colW = (w - pad * 2.0) / 3.0;
    CGFloat rowH = 42.0;

    NSString *fpsStr = fps >= 0 ? [NSString stringWithFormat:@"%d FPS", fps] : @"—";
    NSString *rttStr = @"—";
    NSColor *rttCol = cText;
    if (rttMs >= 0) {
        rttStr = [NSString stringWithFormat:@"%lld ms", rttMs];
        if (rttMs <= 35) rttCol = cGreen;
        else if (rttMs <= 80) rttCol = cAmber;
        else rttCol = cRed;
    }
    NSString *(^rate)(int) = ^NSString *(int value) {
        if (value < 0) return @"—";
        if (value >= 1000) return [NSString stringWithFormat:@"%.1f Mbps", (double)value / 1000.0];
        return [NSString stringWithFormat:@"%d kbps", value];
    };
    int target = [m[@"target_kbps"] intValue], encoder = [m[@"encoder_kbps"] intValue];
    int hostSend = m[@"video_send_kbps"] ? [m[@"video_send_kbps"] intValue] : -1;

    NSString *resStr = (vw > 0 && vh > 0) ? [NSString stringWithFormat:@"%d×%d", vw, vh] : @"—";
    NSString *dropStr = [NSString stringWithFormat:@"%lld", dropped];
    NSColor *dropCol = dropped > 0 ? cRed : cText;
    NSString *audioStr = audioOn ? XDText(@"开启", @"On") : XDText(@"静音", @"Muted");
    NSColor *audioCol = audioOn ? cGreen : cMuted;

    NSArray<NSString *> *labels = @[XDText(@"实时帧率", @"FPS"), XDText(@"网络延迟", @"Latency"), XDText(@"视频接收", @"Video RX"), XDText(@"画面分辨率", @"Resolution"), XDText(@"累计丢帧", @"Dropped"), XDText(@"远端音频", @"Remote audio"), XDText(@"视频目标", @"Target"), XDText(@"编码设置", @"Encoder"), XDText(@"主机发送", @"Host TX")];
    NSArray<NSString *> *values = @[fpsStr, rttStr, rate(kbps), resStr, dropStr, audioStr, rate(target > 0 ? target : -1), rate(encoder > 0 ? encoder : -1), rate(hostSend)];
    NSArray<NSColor *> *colors = @[cText, rttCol, cText, cText, dropCol, audioCol, cText, cText, cText];

    for (NSUInteger i = 0; i < labels.count; i++) {
        CGFloat cx = pad + (CGFloat)(i % 3) * colW;
        CGFloat cy = gridTop + (CGFloat)(i / 3) * rowH;
        drawMetricsText(labels[i], NSMakeRect(cx, cy, colW - 4.0, 14.0), fontLbl, cMuted, NSTextAlignmentLeft);
        drawMetricsText(values[i], NSMakeRect(cx, cy + 16.0, colW - 4.0, 18.0), fontVal, colors[i], NSTextAlignmentLeft);
    }

    // --- 30s Live FPS Sparkline Chart ---
    CGFloat chartTop = gridTop + rowH * 3.0 + 4.0;
    NSString *fallback = self.fallbackReason;
    if (fallback.length) {
        drawMetricsText(fallback, NSMakeRect(pad, chartTop - 2, w - 2 * pad, 14), fontLbl, cMuted, NSTextAlignmentLeft);
    }
    NSRect chartRC = xdeskMetricsChartRect(b.size, pad, chartTop, fallback.length > 0);
    if (NSHeight(chartRC) < 18 || NSWidth(chartRC) < 88) return;
    NSBezierPath *chartBox = [NSBezierPath bezierPathWithRoundedRect:chartRC xRadius:6.0 yRadius:6.0];
    [cSubtle setFill];
    [chartBox fill];
    [cBorder setStroke];
    chartBox.lineWidth = 1.0;
    [chartBox stroke];

    NSString *usage = [NSString stringWithFormat:XDText(@"FPS (30s) · 接收 %.1f MiB", @"FPS (30s) · RX %.1f MiB"), [m[@"media_bytes"] doubleValue] / 1048576.0];
    drawMetricsText(usage, NSMakeRect(chartRC.origin.x + 8.0, chartRC.origin.y + 4.0, NSWidth(chartRC) - 80.0, 13.0), fontLbl, cMuted, NSTextAlignmentLeft);
    if (fpsCap > 0) {
        NSString *capStr = [NSString stringWithFormat:XDText(@"上限 %d", @"Limit %d"), fpsCap];
        drawMetricsText(capStr, NSMakeRect(NSMaxX(chartRC) - 68.0, chartRC.origin.y + 4.0, 60.0, 13.0), fontLbl, cMuted, NSTextAlignmentRight);
    }

    if (fpsHist.count >= 2) {
        int maxV = MAX(60, fpsCap);
        for (NSNumber *n in fpsHist) {
            if (n.intValue > maxV) maxV = n.intValue;
        }
        CGFloat plotL = chartRC.origin.x + 8.0;
        CGFloat plotR = NSMaxX(chartRC) - 8.0;
        CGFloat plotT = chartRC.origin.y + 20.0;
        CGFloat plotB = NSMaxY(chartRC) - 6.0;
        CGFloat plotW = plotR - plotL;
        CGFloat plotH = plotB - plotT;
        if (plotW > 4.0 && plotH > 4.0) {
            NSBezierPath *line = [NSBezierPath bezierPath];
            NSBezierPath *fill = [NSBezierPath bezierPath];
            NSUInteger count = fpsHist.count;
            for (NSUInteger i = 0; i < count; i++) {
                int v = MAX(0, MIN(maxV, fpsHist[i].intValue));
                CGFloat px = plotL + plotW * ((CGFloat)i / (CGFloat)(count - 1));
                CGFloat py = plotB - plotH * ((CGFloat)v / (CGFloat)maxV);
                if (i == 0) {
                    [line moveToPoint:NSMakePoint(px, py)];
                    [fill moveToPoint:NSMakePoint(px, plotB)];
                    [fill lineToPoint:NSMakePoint(px, py)];
                } else {
                    [line lineToPoint:NSMakePoint(px, py)];
                    [fill lineToPoint:NSMakePoint(px, py)];
                }
            }
            [fill lineToPoint:NSMakePoint(plotR, plotB)];
            [fill closePath];

            [[cGreen colorWithAlphaComponent:0.16] setFill];
            [fill fill];
            [cGreen setStroke];
            line.lineWidth = 1.6;
            line.lineJoinStyle = NSLineJoinStyleRound;
            [line stroke];
        }
    }
}

@end

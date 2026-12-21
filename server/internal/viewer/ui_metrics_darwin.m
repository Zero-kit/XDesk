//go:build darwin && cgo

#import "locale_darwin.h"
#import "ui_darwin_internal.h"
#import <Cocoa/Cocoa.h>

@interface XDeskMetricsCardView ()
@property (nonatomic, copy) NSDictionary *metricsData;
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

- (void)updateWithJSON:(NSString *)jsonStr videoWidth:(int)vw videoHeight:(int)vh {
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
    BOOL dark = isDarkAppearance();
    NSRect b = self.bounds;
    CGFloat w = b.size.width;
    CGFloat h = b.size.height;

    NSColor *cBg = dark
        ? [NSColor colorWithSRGBRed:0.094 green:0.094 blue:0.106 alpha:0.92]
        : [NSColor colorWithSRGBRed:1.0 green:1.0 blue:1.0 alpha:0.94];
    NSColor *cBorder = dark
        ? [NSColor colorWithSRGBRed:0.247 green:0.247 blue:0.275 alpha:1.0]
        : [NSColor colorWithSRGBRed:0.894 green:0.894 blue:0.906 alpha:1.0];
    NSColor *cSep = dark
        ? [NSColor colorWithSRGBRed:0.153 green:0.153 blue:0.165 alpha:1.0]
        : [NSColor colorWithSRGBRed:0.894 green:0.894 blue:0.906 alpha:1.0];
    NSColor *cSubtle = dark
        ? [NSColor colorWithSRGBRed:0.141 green:0.141 blue:0.157 alpha:1.0]
        : [NSColor colorWithSRGBRed:0.957 green:0.957 blue:0.961 alpha:1.0];
    NSColor *cText = dark
        ? [NSColor colorWithSRGBRed:0.980 green:0.980 blue:0.980 alpha:1.0]
        : [NSColor colorWithSRGBRed:0.094 green:0.094 blue:0.106 alpha:1.0];
    NSColor *cMuted = dark
        ? [NSColor colorWithSRGBRed:0.631 green:0.631 blue:0.667 alpha:1.0]
        : [NSColor colorWithSRGBRed:0.443 green:0.443 blue:0.478 alpha:1.0];
    NSColor *cGreen = dark
        ? [NSColor colorWithSRGBRed:0.063 green:0.725 blue:0.506 alpha:1.0]
        : [NSColor colorWithSRGBRed:0.016 green:0.471 blue:0.341 alpha:1.0];
    NSColor *cGreenBg = dark
        ? [NSColor colorWithSRGBRed:0.063 green:0.725 blue:0.506 alpha:0.15]
        : [NSColor colorWithSRGBRed:0.925 green:0.992 blue:0.961 alpha:1.0];
    NSColor *cGreenBd = dark
        ? [NSColor colorWithSRGBRed:0.063 green:0.725 blue:0.506 alpha:0.35]
        : [NSColor colorWithSRGBRed:0.655 green:0.953 blue:0.816 alpha:1.0];
    NSColor *cAmber = dark
        ? [NSColor colorWithSRGBRed:0.961 green:0.620 blue:0.043 alpha:1.0]
        : [NSColor colorWithSRGBRed:0.706 green:0.325 blue:0.035 alpha:1.0];
    NSColor *cRed = dark
        ? [NSColor colorWithSRGBRed:0.973 green:0.443 blue:0.443 alpha:1.0]
        : [NSColor colorWithSRGBRed:0.863 green:0.149 blue:0.149 alpha:1.0];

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
    drawMetricsText(XDText(@"性能监控", @"Metrics"), NSMakeRect(pad + 13.0, 8.0, 80.0, 16.0), fontTitle, cText, NSTextAlignmentLeft);

    // Codec badge
    CGFloat rx = w - pad;
    CGFloat cw = MAX(36.0, ceil([codecStr sizeWithAttributes:@{NSFontAttributeName: fontPill}].width) + 12.0);
    rx -= cw;
    NSRect codecRC = NSMakeRect(rx, 7.0, cw, 18.0);
    NSBezierPath *codecPill = [NSBezierPath bezierPathWithRoundedRect:codecRC xRadius:4.0 yRadius:4.0];
    [cSubtle setFill];
    [codecPill fill];
    [cBorder setStroke];
    [codecPill stroke];
    drawMetricsText(codecStr, NSMakeRect(codecRC.origin.x, 9.0, cw, 14.0), fontPill, cText, NSTextAlignmentCenter);

    // Mode badge
    CGFloat mw = MIN(110.0, MAX(44.0, ceil([modeStr sizeWithAttributes:@{NSFontAttributeName: fontLbl}].width) + 14.0));
    rx -= mw + 6.0;
    NSRect modeRC = NSMakeRect(rx, 7.0, mw, 18.0);
    NSBezierPath *modePill = [NSBezierPath bezierPathWithRoundedRect:modeRC xRadius:4.0 yRadius:4.0];
    [cGreenBg setFill];
    [modePill fill];
    [cGreenBd setStroke];
    [modePill stroke];
    drawMetricsText(modeStr, NSMakeRect(modeRC.origin.x, 9.0, mw, 14.0), fontLbl, cGreen, NSTextAlignmentCenter);

    // Divider
    [cSep setFill];
    NSRectFill(NSMakeRect(1.0, hdrH, w - 2.0, 1.0));

    // --- 2x3 Metric Grid ---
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
    NSString *brStr = @"—";
    if (kbps >= 1000) brStr = [NSString stringWithFormat:@"%.1f Mbps", (double)kbps / 1000.0];
    else if (kbps >= 0) brStr = [NSString stringWithFormat:@"%d kbps", kbps];

    NSString *resStr = (vw > 0 && vh > 0) ? [NSString stringWithFormat:@"%d×%d", vw, vh] : @"—";
    NSString *dropStr = [NSString stringWithFormat:@"%lld", dropped];
    NSColor *dropCol = dropped > 0 ? cRed : cText;
    NSString *audioStr = audioOn ? XDText(@"开启", @"On") : XDText(@"静音", @"Muted");
    NSColor *audioCol = audioOn ? cGreen : cMuted;

    NSArray<NSString *> *labels = @[XDText(@"实时帧率", @"FPS"), XDText(@"网络延迟", @"Latency"), XDText(@"实时码率", @"Bitrate"), XDText(@"画面分辨率", @"Resolution"), XDText(@"累计丢帧", @"Dropped"), XDText(@"远端音频", @"Remote audio")];
    NSArray<NSString *> *values = @[fpsStr, rttStr, brStr, resStr, dropStr, audioStr];
    NSArray<NSColor *> *colors = @[cText, rttCol, cText, cText, dropCol, audioCol];

    for (NSUInteger i = 0; i < 6; i++) {
        CGFloat cx = pad + (CGFloat)(i % 3) * colW;
        CGFloat cy = gridTop + (CGFloat)(i / 3) * rowH;
        drawMetricsText(labels[i], NSMakeRect(cx, cy, colW - 4.0, 14.0), fontLbl, cMuted, NSTextAlignmentLeft);
        drawMetricsText(values[i], NSMakeRect(cx, cy + 16.0, colW - 4.0, 18.0), fontVal, colors[i], NSTextAlignmentLeft);
    }

    // --- 30s Live FPS Sparkline Chart ---
    CGFloat chartTop = gridTop + rowH * 2.0 + 4.0;
    NSRect chartRC = NSMakeRect(pad, chartTop, w - pad * 2.0, h - chartTop - 10.0);
    NSBezierPath *chartBox = [NSBezierPath bezierPathWithRoundedRect:chartRC xRadius:6.0 yRadius:6.0];
    [cSubtle setFill];
    [chartBox fill];
    [cBorder setStroke];
    chartBox.lineWidth = 1.0;
    [chartBox stroke];

    drawMetricsText(XDText(@"FPS 趋势 (30s)", @"FPS trend (30s)"), NSMakeRect(chartRC.origin.x + 8.0, chartRC.origin.y + 4.0, 120.0, 13.0), fontLbl, cMuted, NSTextAlignmentLeft);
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

            [[cGreen colorWithAlphaComponent:dark ? 0.16 : 0.14] setFill];
            [fill fill];
            [cGreen setStroke];
            line.lineWidth = 1.6;
            line.lineJoinStyle = NSLineJoinStyleRound;
            [line stroke];
        }
    }
}

@end

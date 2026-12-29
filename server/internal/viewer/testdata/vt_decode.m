#import "ui_decode_darwin.m"
// Exercise the actual decoder and presentation code without opening a window.
@implementation XDeskVideoView
- (void)updateVideoLayerLayout { self.videoLayer.bounds = CGRectMake(0, 0, self.videoWidth, self.videoHeight); }
@end
static XDeskVideoView *source;
static int stage, testErrors, rejectedHEVC, rejectedAV1, rejectedChroma, rejectedHDR;
static BOOL burst, switching;
static NSArray<NSData *> *samples;
static void submit(void) {
    int format[] = { XDeskAVC, XDeskHDR10, XDeskHDR10, XDeskAVC, XDeskHDR10 };
    [source enqueueFrame:samples[stage] owner:1 independent:YES format:format[stage] config:nil width:0 height:0];
}
void xdeskViewerPresented(uint64_t owner) {
    if (switching) exit(owner == 2 && source.latestPixelBuffer ? 0 : 20);
    if (owner != 1) exit(21);
    CVPixelBufferRef image = source.latestPixelBuffer;
    if (burst) {
        if (CVPixelBufferLockBaseAddress(image, kCVPixelBufferLock_ReadOnly) != kCVReturnSuccess) exit(13);
        const uint8_t *y = CVPixelBufferGetBaseAddressOfPlane(image, 0);
        BOOL white = y && y[0] > 200;
        CVPixelBufferUnlockBaseAddress(image, kCVPixelBufferLock_ReadOnly);
        if (white) exit(0);
        return;
    }
    BOOL hdr = source.hdrLayer != nil;
    OSType type = CVPixelBufferGetPixelFormatType(image);
    printf("frame=%d size=%zux%zu format=%c%c%c%c hdrLayer=%d pq=%d BT2020=%d\n", stage,
        CVPixelBufferGetWidth(image),CVPixelBufferGetHeight(image),
        type>>24, type>>16, type>>8, type, hdr,
        matchesAttachment(image,kCVImageBufferTransferFunctionKey,kCVImageBufferTransferFunction_SMPTE_ST_2084_PQ),
        matchesAttachment(image,kCVImageBufferColorPrimariesKey,kCVImageBufferColorPrimaries_ITU_R_2020));
    if (hdr != (stage == 1 || stage == 2) || stage >= 4 || hdr != (source.hdrImageFormat != nil) || CVPixelBufferGetWidth(image) != 640 || CVPixelBufferGetHeight(image) != 360) exit(4);
    stage++;
    submit();
}
void xdeskViewerOnDecoderUnavailable(uint64_t owner, int format) {
    if (owner != 1) exit(22);
    if (testErrors) {
        if (format == XDeskAVC) ++rejectedChroma;
        else if (format == XDeskHDR10) ++rejectedHDR;
        else if (format == XDeskAV1) ++rejectedAV1;
        else if (format == XDeskHEVC) ++rejectedHEVC;
        else exit(32);
        return;
    }
    if (format != XDeskHDR10) exit(10);
    printf("SDR fallback at stage=%d\n",stage);
    exit(stage==4 ? 0 : 9);
}
void xdeskViewerOnAV1Backlog(uint64_t owner) { exit(31); }
void xdeskViewerOnRequestKeyframe(uint64_t owner) { exit(5); }

// Simulate a full decode queue, with time expressed as a large uptime.
// This checks the scheduler's opportunities, not actual display refresh.
static BOOL cadence(int fps, double jitter) {
    const CFTimeInterval start = 86400.0;
    CFTimeInterval last = start;
    CFTimeInterval due = nextVTOutput(2, YES, start, 0);
    int outputs = 0;
    for (int i = 1; i <= fps * 10; i++) {
        CFTimeInterval now = start + i / (double)fps + (i % 3 - 1) * jitter;
        CFTimeInterval next = nextVTOutput(2, NO, now, due);
        if (!next) continue;
        CFTimeInterval gap = now - last;
        if (gap < 0.008 || gap > 1.0 / MIN(fps, 60) + 1.0 / fps + 0.001) {
            fprintf(stderr, "%d Hz: unexpected output gap %.6f\n", fps, gap);
            return NO;
        }
        due = next;
        outputs++;
        last = now;
    }
    int expected = MIN(fps, 60) * 10;
    // Wider jitter can shift one output beyond the sampling boundary.
    if (outputs == expected || (jitter > 0.001 && outputs == expected - 1)) return YES;
    fprintf(stderr, "%d Hz, jitter %.6f: %d outputs, expected %d\n", fps, jitter, outputs, expected);
    return NO;
}

int main(int argc, const char **argv) {
    @autoreleasepool {
        if (argc == 2 && strcmp(argv[1], "errors") == 0) {
            testErrors = 1;
            source = [[XDeskVideoView alloc] initWithFrame:NSZeroRect];
            XDeskDecodeRoute *route = [XDeskDecodeRoute new];
            route.view = source;
            route.owner = 1;
            source.frameRoute = route;
            NSData *full = [NSData dataWithBytes:(uint8_t[]){0x67,244} length:2];
            NSData *normal = [NSData dataWithBytes:(uint8_t[]){0x67,100} length:2];
            if (!rejectVTFormat(1, XDeskAVC, full) || rejectVTFormat(1, XDeskAVC, normal) || rejectVTFormat(1, XDeskAVC, nil)) return 11;
            xdeskVTDecodeCallback((__bridge void *)route, (void *)&avc444FrameKey, -1, 0, NULL, kCMTimeZero, kCMTimeZero);
            xdeskVTDecodeCallback((__bridge void *)route, (void *)&hevcFrameKey, -1, 0, NULL, kCMTimeZero, kCMTimeZero);
            xdeskVTDecodeCallback((__bridge void *)route, (void *)&av1FrameKey, -1, 0, NULL, kCMTimeZero, kCMTimeZero);
            xdeskVTDecodeCallback((__bridge void *)route, NULL, -1, 0, NULL, kCMTimeZero, kCMTimeZero);
            if (!rejectVTFormat(1, XDeskHDR10, nil)) return 13;
            xdeskVTDecodeCallback((__bridge void *)route, (void *)&hdrFrameKey, -1, 0, NULL, kCMTimeZero, kCMTimeZero);
            source.frameRoute = nil;
            xdeskVTDecodeCallback((__bridge void *)route, (void *)&hevcFrameKey, -1, 0, NULL, kCMTimeZero, kCMTimeZero);
            return rejectedChroma == 2 && rejectedHEVC == 1 && rejectedAV1 == 1 && rejectedHDR == 2 ? 0 : 12;
        }
        if (argc == 2 && strcmp(argv[1], "backlog") == 0) {
            BOOL passed = YES;
            const int rates[] = {30, 60, 75, 90, 120};
            for (size_t i = 0; i < sizeof(rates) / sizeof(*rates); i++) {
                passed &= cadence(rates[i], 0);
                passed &= cadence(rates[i], 0.0004);
                passed &= cadence(rates[i], 0.002);
            }
            if (!passed) return 28;
            // A stall must not create output debt. IDR and the tail of a
            // burst bypass the scheduler even before the next deadline.
            CFTimeInterval due = nextVTOutput(3, NO, 1.0, 0.2);
            if (!due || nextVTOutput(3, NO, 1.001, due)) return 23;
            if (!nextVTOutput(3, YES, 1.001, due) || !nextVTOutput(1, NO, 1.001, due)) return 24;
            return 0;
        }
        switching = argc == 3 && strcmp(argv[1], "switch") == 0;
        BOOL hevcBurst = argc == 10 && strcmp(argv[1], "hevc-burst") == 0;
        burst = hevcBurst || (argc == 10 && strcmp(argv[1], "burst") == 0);
        if (!switching && !burst && argc != 4) return 2;
        if (!switching && !burst && !VTIsHardwareDecodeSupported(kCMVideoCodecType_HEVC)) return 77;
        source = [[XDeskVideoView alloc] initWithFrame:NSZeroRect];
        source.videoLayer = [CALayer layer];
        source.decodeQueue = dispatch_queue_create("xdesk-test", DISPATCH_QUEUE_SERIAL);
        if (switching) {
            NSData *idr = [NSData dataWithContentsOfFile:@(argv[2])];
            // Finish real VT decode while the main queue cannot display it.
            [source enqueueFrame:idr owner:1 independent:YES format:XDeskAVC config:nil width:0 height:0];
            dispatch_sync(source.decodeQueue, ^{});
            XDeskDecodeRoute *old = source.frameRoute;
            if (!old || !atomic_load(&old->pendingImage)) return 25;
            dispatch_suspend(source.decodeQueue);
            [source enqueueFrame:idr owner:2 independent:YES format:XDeskAVC config:nil width:0 height:0];
            [source enqueueFrame:idr owner:1 independent:YES format:XDeskAVC config:nil width:0 height:0];
            dispatch_async(dispatch_get_main_queue(), ^{
                // The stale presentation block has now run. Its pixel buffer
                // must be released, without display or acknowledgement.
                if (atomic_load(&old->pendingImage) || source.latestPixelBuffer || source.frameRoute.owner != 2) exit(26);
                dispatch_resume(source.decodeQueue);
            });
            [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:3]];
            return 27;
        }
        if (burst) {
            dispatch_suspend(source.decodeQueue);
            int format = hevcBurst ? XDeskHEVC : XDeskAVC;
            // The old GOP must not even initialize the decoder if a newer
            // independent IDR is already waiting behind it.
            [source enqueueFrame:[NSData dataWithContentsOfFile:@(argv[2])] owner:1 independent:YES format:format config:nil width:0 height:0];
            dispatch_async(source.decodeQueue, ^{ if (source.decoderRoute) exit(29); });
            for (int i = 2; i < argc; i++) {
                [source enqueueFrame:[NSData dataWithContentsOfFile:@(argv[i])] owner:1 independent:(i == 2) format:format config:nil width:0 height:0];
            }
            // Simulate a slow cold start. A complete burst must still drain
            // even after waiting longer than the steady-state queue budget.
            [NSThread sleepForTimeInterval:0.12];
            dispatch_resume(source.decodeQueue);
            [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:3]];
            return 14;
        }
        NSData *avc = [NSData dataWithContentsOfFile:@(argv[1])];
        NSData *hdr = [NSData dataWithContentsOfFile:@(argv[2])];
        NSData *sdr = [NSData dataWithContentsOfFile:@(argv[3])];
        samples = @[avc,hdr,hdr,avc,sdr];
        printf("hardware AV1=%d HEVC=%d\n", xdesk_av1_supported(),VTIsHardwareDecodeSupported(kCMVideoCodecType_HEVC));
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW,5*NSEC_PER_SEC),dispatch_get_main_queue(),^{exit(6);});
        submit();
        [[NSRunLoop mainRunLoop] run];
        return 7;
    }
}

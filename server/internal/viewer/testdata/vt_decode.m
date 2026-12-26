#import "ui_decode_darwin.m"
// Exercise the actual decoder and presentation code without opening a window.
@implementation XDeskVideoView
- (void)updateVideoLayerLayout { self.videoLayer.bounds = CGRectMake(0, 0, self.videoWidth, self.videoHeight); }
@end
static XDeskVideoView *source;
static int stage, testErrors, rejectedCodec, rejectedChroma;
static NSArray<NSData *> *samples;
static void submit(void) {
    int format[] = { XDeskAVC, XDeskHDR10, XDeskHDR10, XDeskAVC, XDeskHDR10 };
    [source enqueueFrame:samples[stage] format:format[stage] config:nil width:0 height:0];
}
void xdeskViewerPresented(void) {
    CVPixelBufferRef image = source.latestPixelBuffer;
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
void xdeskViewerOnDecoderUnavailable(int avc444) {
    if (testErrors) {
        if (avc444) ++rejectedChroma;
        else ++rejectedCodec;
        return;
    }
    if (avc444) exit(10);
    printf("SDR fallback at stage=%d\n",stage);
    exit(stage==4 ? 0 : 9);
}
void xdeskViewerOnRequestKeyframe(void) { exit(5); }
int main(int argc, const char **argv) {
    @autoreleasepool {
        if (argc == 2 && strcmp(argv[1], "errors") == 0) {
            testErrors = 1;
            NSData *full = [NSData dataWithBytes:(uint8_t[]){0x67,244} length:2];
            NSData *normal = [NSData dataWithBytes:(uint8_t[]){0x67,100} length:2];
            if (!rejectVTFormat(XDeskAVC, full) || rejectVTFormat(XDeskAVC, normal) || rejectVTFormat(XDeskAVC, nil)) return 11;
            xdeskVTDecodeCallback(NULL, (void *)&avc444FrameKey, -1, 0, NULL, kCMTimeZero, kCMTimeZero);
            xdeskVTDecodeCallback(NULL, (void *)&otherFrameKey, -1, 0, NULL, kCMTimeZero, kCMTimeZero);
            xdeskVTDecodeCallback(NULL, NULL, -1, 0, NULL, kCMTimeZero, kCMTimeZero);
            return rejectedChroma == 2 && rejectedCodec == 1 ? 0 : 12;
        }
        if (argc != 4) return 2;
        if (!VTIsHardwareDecodeSupported(kCMVideoCodecType_HEVC)) return 77;
        source = [[XDeskVideoView alloc] initWithFrame:NSZeroRect];
        source.videoLayer = [CALayer layer];
        source.decodeQueue = dispatch_queue_create("xdesk-test", DISPATCH_QUEUE_SERIAL);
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

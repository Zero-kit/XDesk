// Standalone comparison, built by scripts/check-linux-render.sh.
#include "../ui_linux_decode.c"
#include <libswscale/swscale.h>
#include <time.h>

static double ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return t.tv_sec * 1000.0 + t.tv_nsec / 1e6;
}

static void compare(int w, int h, int full) {
    int n = w * h;
    uint8_t *buf = av_mallocz(11 * n + AV_INPUT_BUFFER_PADDING_SIZE);
    struct SwsContext *ctx = sws_getContext(w, h, AV_PIX_FMT_YUV444P, w, h, AV_PIX_FMT_RGBA,
                                            SWS_POINT | SWS_ACCURATE_RND, NULL, NULL, NULL);
    const int *matrix = sws_getCoefficients(SWS_CS_ITU709);
    if (!buf || !ctx || sws_setColorspaceDetails(ctx, matrix, full, matrix, 1, 0, 65536, 65536) < 0)
        exit(1);
    const uint8_t *src[4] = {buf, buf + n, buf + 2*n};
    uint8_t *lut = buf + 3*n, *dst[4] = {buf + 7*n};
    int stride[4] = {w, w, w}, pitch[4] = {4*w};
    for (int i = 0; i < n; i++) {
        buf[i] = full ? i % 256 : 16 + i % 220;
        buf[n+i] = 16 + (i / w) % 225;
        buf[2*n+i] = 16 + (i / 13) % 225;
    }
    double a = 0, b = 0;
    for (int pass = 0; pass <= 10; pass++) {
        double start = ms();
        for (int i = 0; i < n; i += w)
            convert_yuv444_to_rgba32(lut + 4*i, src[0]+i, src[1]+i, src[2]+i, w, full, 0);
        double mid = ms();
        if (sws_scale(ctx, src, stride, 0, h, dst, pitch) != h) exit(1);
        if (pass) { a += mid - start; b += ms() - mid; }
    }
    double sum = 0;
    int peak = 0;
    for (int i = 0; i < 4*n; i++) {
        if (i % 4 == 3) continue;
        int diff = abs(lut[i] - dst[0][i]);
        sum += diff;
        if (diff > peak) peak = diff;
    }
    printf("%dx%d %-7s LUT %.2f ms swscale %.2f ms RGB mean abs diff %.2f max %d\n",
           w, h, full ? "full" : "limited", a/10, b/10, sum/(3*n), peak);
    sws_freeContext(ctx);
    av_free(buf);
}

#ifdef CHECK_VULKAN
#include <libplacebo/vulkan.h>
#include <libplacebo/renderer.h>

// Render limited-range BT.709 black, white and red through three separate planes.
static int check_render(void) {
    pl_vulkan vk = pl_vulkan_create(NULL, pl_vulkan_params(.allow_software = true));
    if (!vk) return 1;
    VkPhysicalDeviceProperties props;
    vkGetPhysicalDeviceProperties(vk->phys_device, &props);
    printf("Vulkan device: %s\n", props.deviceName);
    pl_gpu gpu = vk->gpu;
    pl_renderer rr = pl_renderer_create(NULL, gpu);
    struct pl_frame src = {.num_planes = 3, .repr = pl_color_repr_hdtv, .color = pl_color_space_bt709};
    struct pl_frame dst = {.num_planes = 1, .repr = pl_color_repr_rgb, .color = pl_color_space_bt709};
    const uint8_t planes[][3] = {{16, 235, 63}, {128, 128, 102}, {128, 128, 240}};
    const uint8_t expected[] = {0,0,0,255, 255,255,255,255, 255,0,0,255};
    uint8_t pixels[sizeof expected];
    pl_fmt r = pl_find_named_fmt(gpu, "r8"), rgba = pl_find_named_fmt(gpu, "rgba8");
    int fail = 1;
    if (!rr || !r || !rgba) goto done;
    for (int i = 0; i < 3; i++) {
        src.planes[i] = (struct pl_plane){.components = 1, .component_mapping = {i},
            .texture = pl_tex_create(gpu, pl_tex_params(.w = 3, .h = 1, .format = r,
                .sampleable = true, .initial_data = planes[i]))};
        if (!src.planes[i].texture) goto done;
    }
    dst.planes[0] = (struct pl_plane){.components = 4, .component_mapping = {0,1,2,3},
        .texture = pl_tex_create(gpu, pl_tex_params(.w = 3, .h = 1, .format = rgba,
            .renderable = true, .host_readable = true))};
    if (!dst.planes[0].texture || !pl_render_image(rr, &src, &dst, NULL) ||
        !pl_tex_download(gpu, pl_tex_transfer_params(.tex = dst.planes[0].texture, .ptr = pixels)))
        goto done;
    for (size_t i = 0; i < sizeof expected; i++)
        if (abs(pixels[i] - expected[i]) > 3) goto done;
    fail = 0;
done:
    for (int i = 0; i < 3; i++) pl_tex_destroy(gpu, &src.planes[i].texture);
    pl_tex_destroy(gpu, &dst.planes[0].texture);
    pl_renderer_destroy(&rr);
    pl_vulkan_destroy(&vk);
    puts(fail ? "libplacebo render failed" : "libplacebo YUV444P -> RGBA passed");
    return fail;
}
#endif

int main(void) {
    for (int full = 0; full <= 1; full++) {
        compare(1920, 1080, full);
        compare(2560, 1440, full);
        compare(3840, 2160, full);
    }
#ifdef CHECK_VULKAN
    return check_render();
#else
    return 0;
#endif
}

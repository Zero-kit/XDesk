#import <AppKit/AppKit.h>
#include <assert.h>
#include <dispatch/dispatch.h>
#include "cursor_darwin.h"

int main(void) {
    assert(xdesk_cursor_straight_channel(250, 0) == 0);
    assert(xdesk_cursor_straight_channel(16, 64) == 63);
    assert(xdesk_cursor_straight_channel(128, 64) == 255);
    assert(xdesk_cursor_straight_channel(255, 1) == 255);
    assert(xdesk_cursor_straight_channel(128, 255) == 128);

    // Deliberately keep the main queue blocked. The worker must return
    // without writing cursor output or waiting for AppKit to run.
    dispatch_semaphore_t done = dispatch_semaphore_create(0);
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_DEFAULT, 0), ^{
        int w = -1, h = -1, hx = -1, hy = -1;
        assert(xdesk_mac_capture_cursor_rgba(&w, &h, &hx, &hy) == NULL);
        assert(w == 0 && h == 0 && hx == 0 && hy == 0);
        dispatch_semaphore_signal(done);
    });
    assert(dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC)) == 0);
    return 0;
}

//go:build darwin && cgo

#import "gamepad_darwin.h"
#import <Foundation/Foundation.h>
#import <IOKit/hid/IOHIDDeviceTypes.h>
#import <IOKit/hidsystem/IOHIDUserDevice.h>
#import <Security/SecTask.h>
#import <mach/mach_time.h>
#include "_cgo_export.h"

int xdesk_pad_entitled(void) {
    SecTaskRef task = SecTaskCreateFromSelf(kCFAllocatorDefault);
    if (!task) return 0;
    CFTypeRef value = SecTaskCopyValueForEntitlement(
        task, CFSTR("com.apple.developer.hid.virtual.device"), NULL);
    int granted = value == kCFBooleanTrue;
    if (value) CFRelease(value);
    CFRelease(task);
    return granted;
}

// The process creating the device needs com.apple.developer.hid.virtual.device.
// Use our own identity. No vendor-specific controller reports are accepted.
void *xdesk_pad_open(int slot, const uint8_t *descriptor, int size, uintptr_t token) {
    @autoreleasepool {
        NSDictionary *properties = @{
            @kIOHIDReportDescriptorKey: [NSData dataWithBytes:descriptor length:size],
            @kIOHIDProductKey: @"XDesk Gamepad",
            @kIOHIDManufacturerKey: @"XDesk",
            @kIOHIDTransportKey: @"Virtual",
            @kIOHIDSerialNumberKey: [NSString stringWithFormat:@"XDesk-Pad-%d", slot+1],
            @kIOHIDLocationIDKey: @(0x58440001 + slot)
        };
        dispatch_queue_t queue = dispatch_queue_create("xdesk.gamepad.feedback", DISPATCH_QUEUE_SERIAL);
        if (!queue) return NULL;
        IOHIDUserDeviceRef device = IOHIDUserDeviceCreateWithProperties(
            kCFAllocatorDefault, (__bridge CFDictionaryRef)properties, IOHIDUserDeviceOptionsCreateOnActivate);
        if (!device) return NULL;
        IOHIDUserDeviceSetDispatchQueue(device, queue);
        // The descriptor has no report IDs. IOKit supplies just the payload.
        IOHIDUserDeviceRegisterSetReportBlock(device, ^IOReturn(
            IOHIDReportType type, uint32_t reportID, const uint8_t *report, CFIndex length) {
            if (reportID || (type != kIOHIDReportTypeOutput && type != kIOHIDReportTypeFeature))
                return kIOReturnUnsupported;
            if (!report || length <= 0) return kIOReturnBadArgument;
            return xdeskPadSet(token, type == kIOHIDReportTypeFeature, (uint8_t *)report, length)
                ? kIOReturnSuccess : kIOReturnBadArgument;
        });
        IOHIDUserDeviceRegisterGetReportBlock(device, ^IOReturn(
            IOHIDReportType type, uint32_t reportID, uint8_t *report, CFIndex *length) {
            if (reportID || type != kIOHIDReportTypeFeature) return kIOReturnUnsupported;
            if (!report || !length || *length <= 0) return kIOReturnBadArgument;
            int n = xdeskPadFeature(token, report, *length);
            if (!n) return kIOReturnBadArgument;
            *length = n;
            return kIOReturnSuccess;
        });
        return device;
    }
}

void xdesk_pad_activate(void *device, uintptr_t token) {
    // After activation the device and Go handle must survive every report,
    // including callbacks that are still in flight when the pad is closed.
    IOHIDUserDeviceSetCancelHandler(device, ^{
        xdeskPadReleased(token);
        CFRelease(device);
    });
    IOHIDUserDeviceActivate(device);
}

int xdesk_pad_input(void *device, const uint8_t *data, int size) {
    return IOHIDUserDeviceHandleReportWithTimeStamp(device, mach_absolute_time(), data, size);
}

void xdesk_pad_close(void *device, uintptr_t token, int active) {
    if (active) {
        IOHIDUserDeviceCancel(device);
    } else {
        CFRelease(device);
        xdeskPadReleased(token);
    }
}

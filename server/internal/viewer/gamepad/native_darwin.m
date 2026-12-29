#if defined(__APPLE__)

#import <CoreHaptics/CoreHaptics.h>
#import <GameController/GameController.h>
#include <math.h>
#include <stdint.h>

static uint8_t xdesk_f32_to_u8(float v) {
    if (v <= 0.0f) return 0;
    if (v >= 1.0f) return 255;
    int r = (int)lroundf(v * 255.0f);
    if (r < 0) return 0;
    if (r > 255) return 255;
    return (uint8_t)r;
}

static int16_t xdesk_f32_to_i16(float v) {
    if (v <= -1.0f) return -32768;
    if (v >= 1.0f) return 32767;
    int r = (int)lroundf(v * 32767.0f);
    if (r < -32768) return -32768;
    if (r > 32767) return 32767;
    return (int16_t)r;
}

int xdesk_darwin_poll_gamepad(
    int index,
    uint16_t *buttons,
    uint8_t *lt,
    uint8_t *rt,
    int16_t *lx,
    int16_t *ly,
    int16_t *rx,
    int16_t *ry
) {
    if (index < 0 || index > 3) return 0;
    @autoreleasepool {
        NSArray<GCController *> *controllers = [GCController controllers];
        if ((NSUInteger)index >= controllers.count) {
            return 0;
        }
        GCController *ctrl = controllers[(NSUInteger)index];
        GCExtendedGamepad *gp = ctrl.extendedGamepad;
        if (!gp) {
            return 0;
        }

        uint16_t mask = 0;
        if (gp.dpad.up.pressed) mask |= 0x0001;
        if (gp.dpad.down.pressed) mask |= 0x0002;
        if (gp.dpad.left.pressed) mask |= 0x0004;
        if (gp.dpad.right.pressed) mask |= 0x0008;
        if (gp.leftShoulder.pressed) mask |= 0x0100;
        if (gp.rightShoulder.pressed) mask |= 0x0200;
        if (gp.buttonA.pressed) mask |= 0x1000;
        if (gp.buttonB.pressed) mask |= 0x2000;
        if (gp.buttonX.pressed) mask |= 0x4000;
        if (gp.buttonY.pressed) mask |= 0x8000;

        if (@available(macOS 10.14.1, *)) {
            if (gp.leftThumbstickButton && gp.leftThumbstickButton.pressed) mask |= 0x0040;
            if (gp.rightThumbstickButton && gp.rightThumbstickButton.pressed) mask |= 0x0080;
        }
        if (@available(macOS 10.15, *)) {
            if (gp.buttonMenu && gp.buttonMenu.pressed) mask |= 0x0010;
            if (gp.buttonOptions && gp.buttonOptions.pressed) mask |= 0x0020;
        }
        if (@available(macOS 11.0, *)) {
            if (gp.buttonHome && gp.buttonHome.pressed) mask |= 0x0400;
        }

        *buttons = mask;
        *lt = xdesk_f32_to_u8(gp.leftTrigger.value);
        *rt = xdesk_f32_to_u8(gp.rightTrigger.value);
        *lx = xdesk_f32_to_i16(gp.leftThumbstick.xAxis.value);
        *ly = xdesk_f32_to_i16(gp.leftThumbstick.yAxis.value);
        *rx = xdesk_f32_to_i16(gp.rightThumbstick.xAxis.value);
        *ry = xdesk_f32_to_i16(gp.rightThumbstick.yAxis.value);
        return 1;
    }
}

API_AVAILABLE(macos(11.0))
@interface XDeskHapticMotor : NSObject
@property (nonatomic, strong) CHHapticEngine *engine;
@property (nonatomic, strong) id<CHHapticPatternPlayer> player;
@property (nonatomic, assign) BOOL started;
@end

@implementation XDeskHapticMotor
@end

API_AVAILABLE(macos(11.0))
@interface XDeskGamepadHapticsSlot : NSObject
@property (nonatomic, weak) GCController *controller;
@property (nonatomic, strong) XDeskHapticMotor *leftMotor;
@property (nonatomic, strong) XDeskHapticMotor *rightMotor;
@end

@implementation XDeskGamepadHapticsSlot
@end

static NSMutableArray *g_haptic_slots = nil;

static void xdesk_stop_motor(XDeskHapticMotor *motor) API_AVAILABLE(macos(11.0)) {
    if (!motor) return;
    @try {
        if (motor.player) {
            [motor.player stopAtTime:CHHapticTimeImmediate error:nil];
            motor.player = nil;
        }
    } @catch (NSException *_) {
    }
}

static void xdesk_play_motor(XDeskHapticMotor *motor, float intensity, float sharpness) API_AVAILABLE(macos(11.0)) {
    if (!motor || !motor.engine) return;
    @try {
        if (motor.player) {
            [motor.player stopAtTime:CHHapticTimeImmediate error:nil];
            motor.player = nil;
        }
        if (intensity <= 0.001f) {
            return;
        }
        if (!motor.started) {
            NSError *startErr = nil;
            if (![motor.engine startAndReturnError:&startErr] || startErr) {
                return;
            }
            motor.started = YES;
        }
        CHHapticEventParameter *pInt = [[CHHapticEventParameter alloc]
            initWithParameterID:CHHapticEventParameterIDHapticIntensity
                          value:intensity];
        CHHapticEventParameter *pSharp = [[CHHapticEventParameter alloc]
            initWithParameterID:CHHapticEventParameterIDHapticSharpness
                          value:sharpness];
        CHHapticEvent *ev = [[CHHapticEvent alloc]
            initWithEventType:CHHapticEventTypeHapticContinuous
                   parameters:@[pInt, pSharp]
                 relativeTime:0.0
                     duration:0.8];
        NSError *err = nil;
        CHHapticPattern *pat = [[CHHapticPattern alloc] initWithEvents:@[ev] parameters:@[] error:&err];
        if (!pat || err) return;
        id<CHHapticPatternPlayer> player = [motor.engine createPlayerWithPattern:pat error:&err];
        if (!player || err) return;
        if ([player startAtTime:CHHapticTimeImmediate error:&err] && !err) {
            motor.player = player;
        }
    } @catch (NSException *_) {
    }
}

static XDeskHapticMotor *xdesk_create_motor(GCController *ctrl, GCHapticsLocality locality) API_AVAILABLE(macos(11.0)) {
    if (!ctrl.haptics) return nil;
    CHHapticEngine *eng = [ctrl.haptics createEngineWithLocality:locality];
    if (!eng) return nil;
    eng.autoShutdownEnabled = YES;
    XDeskHapticMotor *m = [[XDeskHapticMotor alloc] init];
    m.engine = eng;
    __weak XDeskHapticMotor *weakM = m;
    void (^resetMotor)(void) = ^{
        // Return to CoreHaptics before taking the lock. Synchronous engine
        // calls from the rumble path may still be holding it.
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            @synchronized ([GCController class]) {
                XDeskHapticMotor *motor = weakM;
                motor.started = NO;
                motor.player = nil;
            }
        });
    };
    eng.stoppedHandler = ^(CHHapticEngineStoppedReason reason) {
        (void)reason;
        resetMotor();
    };
    eng.resetHandler = resetMotor;
    return m;
}

void xdesk_darwin_gamepad_rumble(int index, uint8_t large, uint8_t small) {
    if (index < 0 || index > 3) return;
    if (@available(macOS 11.0, *)) {
        @autoreleasepool {
            @synchronized ([GCController class]) {
                if (!g_haptic_slots) {
                    g_haptic_slots = [NSMutableArray arrayWithCapacity:4];
                    for (int i = 0; i < 4; i++) {
                        [g_haptic_slots addObject:[[XDeskGamepadHapticsSlot alloc] init]];
                    }
                }
                XDeskGamepadHapticsSlot *slot = g_haptic_slots[(NSUInteger)index];
                if (!large && !small) {
                    xdesk_stop_motor(slot.leftMotor);
                    xdesk_stop_motor(slot.rightMotor);
                    return;
                }
                NSArray<GCController *> *controllers = [GCController controllers];
                if ((NSUInteger)index >= controllers.count) {
                    xdesk_stop_motor(slot.leftMotor);
                    xdesk_stop_motor(slot.rightMotor);
                    slot.controller = nil;
                    slot.leftMotor = nil;
                    slot.rightMotor = nil;
                    return;
                }
                GCController *ctrl = controllers[(NSUInteger)index];
                if (slot.controller != ctrl) {
                    xdesk_stop_motor(slot.leftMotor);
                    xdesk_stop_motor(slot.rightMotor);
                    slot.controller = ctrl;
                    slot.leftMotor = xdesk_create_motor(ctrl, GCHapticsLocalityLeftHandle);
                    slot.rightMotor = xdesk_create_motor(ctrl, GCHapticsLocalityRightHandle);
                    if (!slot.leftMotor && !slot.rightMotor) {
                        slot.leftMotor = xdesk_create_motor(ctrl, GCHapticsLocalityDefault);
                    }
                }
                float fLarge = (float)large / 255.0f;
                float fSmall = (float)small / 255.0f;
                if (slot.leftMotor && slot.rightMotor) {
                    xdesk_play_motor(slot.leftMotor, fLarge, 0.0f);
                    xdesk_play_motor(slot.rightMotor, fSmall, 1.0f);
                } else if (slot.leftMotor || slot.rightMotor) {
                    float combined = fLarge > fSmall ? fLarge : fSmall;
                    xdesk_play_motor(slot.leftMotor ?: slot.rightMotor, combined, 0.5f);
                }
            }
        }
    }
}

#endif

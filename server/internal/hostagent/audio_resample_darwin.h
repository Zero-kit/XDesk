#pragma once

#import <AudioToolbox/AudioToolbox.h>
#import <Foundation/Foundation.h>
#include <stdbool.h>

// One converter per serial capture queue preserves the fractional sample
// position across incoming buffers (notably 44.1 kHz Bluetooth devices).
typedef struct {
    AudioConverterRef converter;
    double rate;
} StereoResampler;

static void resetResampler(StereoResampler *state) {
    if (state->converter) AudioConverterDispose(state->converter);
    *state = (StereoResampler){0};
}

typedef struct {
    const int16_t *samples;
    UInt32 frames;
} StereoInput;

enum { NeedNextBuffer = 'more' };

static OSStatus feedStereo(AudioConverterRef converter, UInt32 *count, AudioBufferList *data,
                           AudioStreamPacketDescription **desc, void *context) {
    StereoInput *input = context;
    *count = MIN(*count, input->frames);
    if (!*count) return NeedNextBuffer;
    data->mNumberBuffers = 1;
    data->mBuffers[0] = (AudioBuffer){2, *count * 4, (void *)input->samples};
    input->samples += 2 * *count;
    input->frames -= *count;
    return noErr;
}

static bool prepareStereoResampler(StereoResampler *state, double rate) {
    if (state->converter && rate != state->rate) resetResampler(state);
    if (rate == 48000 || state->converter) return true;
    if (!isfinite(rate) || rate < 8000 || rate > 768000) return false;
    AudioStreamBasicDescription in = {
        .mSampleRate = rate, .mFormatID = kAudioFormatLinearPCM,
        .mFormatFlags = kLinearPCMFormatFlagIsSignedInteger | kLinearPCMFormatFlagIsPacked,
        .mBytesPerPacket = 4, .mFramesPerPacket = 1, .mBytesPerFrame = 4,
        .mChannelsPerFrame = 2, .mBitsPerChannel = 16,
    };
    AudioStreamBasicDescription out = in;
    out.mSampleRate = 48000;
    if (AudioConverterNew(&in, &out, &state->converter) != noErr) return false;
    state->rate = rate;
    return true;
}

static UInt32 stereo48kCapacity(UInt32 inputFrames, double rate) {
    return (UInt32)ceil(inputFrames * 48000.0 / rate) + 256;
}

static bool convertStereo48k(StereoResampler *state, const int16_t *samples, UInt32 inputFrames,
                             int16_t *dst, UInt32 *frames) {
    StereoInput src = {samples, inputFrames};
    UInt32 capacity = *frames;
    AudioBufferList out = {1, {{2, capacity * 4, dst}}};
    // An empty callback with noErr signals EOS and drains the filter. A
    // temporary shortage must retain the filter history for the next call.
    OSStatus status = AudioConverterFillComplexBuffer(state->converter, feedStereo, &src, frames, &out, NULL);
    if ((status != noErr && status != NeedNextBuffer) || src.frames || *frames > capacity) {
        resetResampler(state);
        return false;
    }
    return true;
}

static NSMutableData *stereo48k(StereoResampler *state, NSMutableData *pcm, double rate) {
    if (state->converter && rate != state->rate) resetResampler(state);
    if (rate == 48000 || !pcm.length) return pcm;
    if (!isfinite(rate) || rate < 8000 || rate > 384000 || pcm.length % 4 || pcm.length > UINT32_MAX / 8)
        return nil;
    if (!prepareStereoResampler(state, rate)) return nil;
    UInt32 inputFrames = (UInt32)(pcm.length / 4);
    UInt32 frames = stereo48kCapacity(inputFrames, rate);
    NSMutableData *result = [NSMutableData dataWithLength:frames * 4];
    if (!convertStereo48k(state, pcm.bytes, inputFrames, result.mutableBytes, &frames)) return nil;
    result.length = frames * 4;
    return result;
}

#include "../audio_tap_darwin.m"
#include <assert.h>

static int16_t pcmOutput[16];
static _Atomic int pcmBytes;

void xdeskOnTapAudioPCM(uint64_t handle, void *data, int length) {
    assert(handle == 7 && length <= sizeof(pcmOutput));
    memcpy(pcmOutput, data, length);
    atomic_store(&pcmBytes, length);
}

int main(void) {
    AudioStreamBasicDescription format = {
        .mSampleRate = 48000,
        .mFormatID = kAudioFormatLinearPCM,
        .mFormatFlags = kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsNonInterleaved,
        .mChannelsPerFrame = 2, .mBitsPerChannel = 16, .mBytesPerFrame = 2,
    };
    TapRing *ring = createTapRing(7, format);
    assert(ring != NULL);
    int16_t mono[] = {16384, -16384};
    AudioBufferList list = {
        .mNumberBuffers = 1,
        .mBuffers = {{.mNumberChannels = 1, .mDataByteSize = sizeof(mono), .mData = mono}},
    };
    queueTapAudio(ring, &list);
    memset(mono, 0, sizeof(mono));
    pthread_t worker;
    atomic_store(&ring->started, true);
    assert(pthread_create(&worker, NULL, consumeTapAudio, ring) == 0);
    const struct timespec pause = {.tv_nsec = 1000000};
    for (int i = 0; i < 1000 && !atomic_load(&pcmBytes); i++) nanosleep(&pause, NULL);
    atomic_store(&ring->stopping, true);
    assert(pthread_join(worker, NULL) == 0);
    assert(atomic_load(&pcmBytes) == 8);
    assert(pcmOutput[0] == 16383 && pcmOutput[1] == 16383);
    assert(pcmOutput[2] == -16383 && pcmOutput[3] == -16383);
    free(ring);

    ring = createTapRing(7, format);
    assert(ring != NULL);
    struct {
        UInt32 mNumberBuffers;
        AudioBuffer mBuffers[2];
    } stereo = {2, {{1, sizeof(mono), mono}, {1, sizeof(int16_t), mono}}};
    for (int i = 0; i < TapSlots + 1; i++) queueTapAudio(ring, (const AudioBufferList *)&stereo);
    assert(atomic_load(&ring->writeIndex) == TapSlots);
    assert(ring->packets[0].frames == 1 && ring->packets[0].separateRight);
    free(ring);
    return 0;
}

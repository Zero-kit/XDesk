#include "../audio_tap_darwin.m"
#include <assert.h>

static int16_t pcmOutput[1024];
static _Atomic int pcmBytes;
static int convertedFrames;
static bool checkResampled;

void xdeskOnTapAudioPCM(uint64_t handle, void *data, int length) {
    assert(handle == 7 && length <= sizeof(pcmOutput));
    if (checkResampled) {
        const int16_t *samples = data;
        for (int i = 0; i < length / 4; ++i, ++convertedFrames) {
            if (convertedFrames > 256) assert(abs(samples[i * 2] - 16383) < 32);
            assert(abs(samples[i * 2 + 1]) < 10);
        }
    }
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
    stopTapWorker(ring);
    assert(pthread_join(worker, NULL) == 0);
    assert(atomic_load(&pcmBytes) == 8);
    assert(pcmOutput[0] == 16383 && pcmOutput[1] == 16383);
    assert(pcmOutput[2] == -16383 && pcmOutput[3] == -16383);
    freeTapRing(ring);

    ring = createTapRing(7, format);
    assert(ring != NULL);
    if (ring->wake) {
        atomic_store(&pcmBytes, 0);
        atomic_store(&ring->started, true);
        assert(pthread_create(&worker, NULL, consumeTapAudio, ring) == 0);
        for (int i = 0; i < 1000 && !atomic_load(&ring->workerWaiting); i++) nanosleep(&pause, NULL);
        assert(atomic_load(&ring->workerWaiting));
        queueTapAudio(ring, &list);
        for (int i = 0; i < 1000 && !atomic_load(&pcmBytes); i++) nanosleep(&pause, NULL);
        assert(atomic_load(&pcmBytes) == 8);
        for (int i = 0; i < 1000 && !atomic_load(&ring->workerWaiting); i++) nanosleep(&pause, NULL);
        assert(atomic_load(&ring->workerWaiting));
        stopTapWorker(ring);
        assert(pthread_join(worker, NULL) == 0);
    }
    freeTapRing(ring);

    ring = createTapRing(7, format);
    assert(ring != NULL);
    struct {
        UInt32 mNumberBuffers;
        AudioBuffer mBuffers[2];
    } stereo = {2, {{1, sizeof(mono), mono}, {1, sizeof(int16_t), mono}}};
    for (int i = 0; i < TapSlots + 1; i++) queueTapAudio(ring, (const AudioBufferList *)&stereo);
    assert(atomic_load(&ring->writeIndex) == TapSlots);
    assert(ring->packets[0].frames == 1 && ring->packets[0].separateRight);
    freeTapRing(ring);

    format.mSampleRate = 44100;
    ring = createTapRing(7, format);
    assert(ring && ring->resampler.converter && ring->converted);
    int16_t left[257], right[257] = {0};
    for (int i = 0; i < 257; ++i) left[i] = 16384;
    checkResampled = true;
    stereo.mBuffers[0].mData = left;
    stereo.mBuffers[1].mData = right;
    for (int offset = 0; offset < 44100; offset += 257) {
        int count = MIN(44100 - offset, 257);
        stereo.mBuffers[0].mDataByteSize = stereo.mBuffers[1].mDataByteSize = count * sizeof(int16_t);
        queueTapAudio(ring, (const AudioBufferList *)&stereo);
        uint32_t read = atomic_load(&ring->readIndex);
        dispatchTapPacket(ring, &ring->packets[read % TapSlots]);
        atomic_store(&ring->readIndex, read + 1);
    }
    assert(convertedFrames <= 48001 && convertedFrames >= 47744);
    freeTapRing(ring);
    return 0;
}

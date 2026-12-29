#include <AudioToolbox/AudioToolbox.h>
#include <CoreAudio/CoreAudio.h>
#include <CoreFoundation/CoreFoundation.h>
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#define XDESK_MIC_NUM_BUFS 3
#define XDESK_MIC_RING_CHUNKS 5 // Five 20 ms chunks at the active sample rate.

// Serialize start and stop independently of the PCM lock. AudioQueueStop
// and Dispose can wait for callbacks that need the PCM lock.
static pthread_mutex_t g_mic_lifecycle = PTHREAD_MUTEX_INITIALIZER;
static pthread_mutex_t g_mic_lock = PTHREAD_MUTEX_INITIALIZER;
static AudioQueueRef g_mic_queue;
static bool g_mic_failed;
static uint8_t *g_mic_ring;
static int g_mic_capacity;
static int g_mic_rpos;
static int g_mic_wpos;
static int g_mic_avail;

static void micQueueCallback(void *inUserData, AudioQueueRef inAQ, AudioQueueBufferRef inBuffer) {
    (void)inUserData;
    int need = (int)inBuffer->mAudioDataBytesCapacity;
    uint8_t *dst = (uint8_t *)inBuffer->mAudioData;

    pthread_mutex_lock(&g_mic_lock);
    if (inAQ != g_mic_queue || g_mic_failed) {
        pthread_mutex_unlock(&g_mic_lock);
        return;
    }
    int take = g_mic_avail < need ? g_mic_avail : need;
    if (take > 0) {
        int first = g_mic_capacity - g_mic_rpos;
        if (first > take) first = take;
        memcpy(dst, g_mic_ring + g_mic_rpos, (size_t)first);
        if (take > first) {
            memcpy(dst + first, g_mic_ring, (size_t)(take - first));
        }
        g_mic_rpos = (g_mic_rpos + take) % g_mic_capacity;
        g_mic_avail -= take;
    }
    pthread_mutex_unlock(&g_mic_lock);

    if (take < need) {
        memset(dst + take, 0, (size_t)(need - take));
    }
    inBuffer->mAudioDataByteSize = (UInt32)need;
    if (AudioQueueEnqueueBuffer(inAQ, inBuffer, 0, NULL) != noErr) {
        pthread_mutex_lock(&g_mic_lock);
        if (inAQ == g_mic_queue) g_mic_failed = true;
        pthread_mutex_unlock(&g_mic_lock);
    }
}

static CFStringRef findPreferredVirtualOutputUID(void) {
    AudioObjectPropertyAddress addr = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };
    UInt32 dataSize = 0;
    if (AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &addr, 0, NULL, &dataSize) != noErr || dataSize == 0) {
        return NULL;
    }
    AudioDeviceID *devs = (AudioDeviceID *)malloc(dataSize);
    if (!devs) return NULL;
    if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, NULL, &dataSize, devs) != noErr) {
        free(devs);
        return NULL;
    }
    UInt32 count = dataSize / sizeof(AudioDeviceID);
    CFStringRef foundUID = NULL;
    for (UInt32 i = 0; i < count; i++) {
        AudioObjectPropertyAddress outAddr = {
            kAudioDevicePropertyStreams,
            kAudioDevicePropertyScopeOutput,
            kAudioObjectPropertyElementMain
        };
        UInt32 streamSize = 0;
        if (AudioObjectGetPropertyDataSize(devs[i], &outAddr, 0, NULL, &streamSize) != noErr || streamSize == 0) {
            continue;
        }
        outAddr.mScope = kAudioDevicePropertyScopeInput;
        if (AudioObjectGetPropertyDataSize(devs[i], &outAddr, 0, NULL, &streamSize) != noErr || streamSize == 0) continue;
        AudioObjectPropertyAddress transportAddr = {kAudioDevicePropertyTransportType, kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};
        UInt32 transport = 0, size = sizeof(transport);
        if (AudioObjectGetPropertyData(devs[i], &transportAddr, 0, NULL, &size, &transport) != noErr ||
            transport != kAudioDeviceTransportTypeVirtual) continue;
        AudioObjectPropertyAddress nameAddr = {
            kAudioObjectPropertyName,
            kAudioObjectPropertyScopeGlobal,
            kAudioObjectPropertyElementMain
        };
        CFStringRef name = NULL;
        UInt32 nameSize = sizeof(name);
        if (AudioObjectGetPropertyData(devs[i], &nameAddr, 0, NULL, &nameSize, &name) != noErr || !name) {
            continue;
        }
        char buf[256];
        bool match = false;
        if (CFStringGetCString(name, buf, sizeof(buf), kCFStringEncodingUTF8)) {
            if (strncmp(buf, "BlackHole ", 10) == 0 || strcmp(buf, "VB-Cable") == 0 || strcmp(buf, "VB-Audio Virtual Cable") == 0) {
                match = true;
            }
        }
        CFRelease(name);
        if (match) {
            AudioObjectPropertyAddress uidAddr = {
                kAudioDevicePropertyDeviceUID,
                kAudioObjectPropertyScopeGlobal,
                kAudioObjectPropertyElementMain
            };
            CFStringRef uid = NULL;
            UInt32 uidSize = sizeof(uid);
            if (AudioObjectGetPropertyData(devs[i], &uidAddr, 0, NULL, &uidSize, &uid) == noErr && uid) {
                foundUID = uid;
                break;
            }
        }
    }
    free(devs);
    return foundUID;
}

static void micDeviceChanged(void *data, AudioQueueRef q, AudioQueuePropertyID property) {
    (void)data; (void)property;
    pthread_mutex_lock(&g_mic_lock);
    if (q == g_mic_queue) g_mic_failed = true;
    pthread_mutex_unlock(&g_mic_lock);
}

// The lifecycle lock is held. Detach before waiting for outstanding callbacks.
static void stopMicLocked(void) {
    pthread_mutex_lock(&g_mic_lock);
    AudioQueueRef q = g_mic_queue;
    uint8_t *ring = g_mic_ring;
    g_mic_queue = NULL;
    g_mic_ring = NULL;
    g_mic_capacity = g_mic_rpos = g_mic_wpos = g_mic_avail = 0;
    pthread_mutex_unlock(&g_mic_lock);
    if (q) {
        AudioQueueStop(q, true);
        AudioQueueDispose(q, true);
    }
    free(ring);
}

static int startMicLocked(int sampleRate) {
    int bufBytes = (sampleRate / 50) * 2; // 20 ms of mono PCM16.
    int capacity = bufBytes * XDESK_MIC_RING_CHUNKS;
    uint8_t *ring = malloc((size_t)capacity);
    if (!ring) return -2;

    AudioStreamBasicDescription fmt;
    memset(&fmt, 0, sizeof(fmt));
    fmt.mSampleRate = (Float64)sampleRate;
    fmt.mFormatID = kAudioFormatLinearPCM;
    fmt.mFormatFlags = kLinearPCMFormatFlagIsSignedInteger | kLinearPCMFormatFlagIsPacked;
    fmt.mFramesPerPacket = 1;
    fmt.mChannelsPerFrame = 1;
    fmt.mBitsPerChannel = 16;
    fmt.mBytesPerPacket = 2;
    fmt.mBytesPerFrame = 2;

    AudioQueueRef q = NULL;
    OSStatus st = AudioQueueNewOutput(&fmt, micQueueCallback, NULL, NULL, NULL, 0, &q);
    if (st != noErr || !q) {
        free(ring);
        return -1;
    }
    CFStringRef virtUID = findPreferredVirtualOutputUID();
    if (!virtUID || AudioQueueSetProperty(q, kAudioQueueProperty_CurrentDevice, &virtUID, sizeof(virtUID)) != noErr) {
        if (virtUID) CFRelease(virtUID);
        AudioQueueDispose(q, true);
        free(ring);
        return -4;
    }
    pthread_mutex_lock(&g_mic_lock);
    g_mic_queue = q;
    g_mic_ring = ring;
    g_mic_capacity = capacity;
    g_mic_failed = false;
    pthread_mutex_unlock(&g_mic_lock);

    CFStringRef active = NULL;
    UInt32 uidSize = sizeof(active);
    bool bound = AudioQueueAddPropertyListener(q, kAudioQueueProperty_CurrentDevice, micDeviceChanged, NULL) == noErr &&
        AudioQueueGetProperty(q, kAudioQueueProperty_CurrentDevice, &active, &uidSize) == noErr &&
        active && CFEqual(active, virtUID);
    if (active) CFRelease(active);
    CFRelease(virtUID);
    if (!bound) return -4;

    for (int i = 0; i < XDESK_MIC_NUM_BUFS; i++) {
        AudioQueueBufferRef buf = NULL;
        if (AudioQueueAllocateBuffer(q, (UInt32)bufBytes, &buf) != noErr) return -2;
        memset(buf->mAudioData, 0, (size_t)bufBytes);
        buf->mAudioDataByteSize = (UInt32)bufBytes;
        if (AudioQueueEnqueueBuffer(q, buf, 0, NULL) != noErr) return -5;
    }

    return AudioQueueStart(q, NULL) == noErr ? 0 : -3;
}

int xdeskHostMicStart(int sampleRate) {
    if (sampleRate <= 0) sampleRate = 16000;
    if (sampleRate < 8000 || sampleRate > 384000) return -6;
    pthread_mutex_lock(&g_mic_lifecycle);
    stopMicLocked();
    int result = startMicLocked(sampleRate);
    if (result != 0) stopMicLocked();
    pthread_mutex_unlock(&g_mic_lifecycle);
    return result;
}

int xdeskHostMicFeed(const uint8_t *pcm, int byteLen) {
    if (!pcm || byteLen <= 0 || (byteLen & 1)) return -1;
    pthread_mutex_lock(&g_mic_lock);
    if (!g_mic_queue || g_mic_failed) {
        pthread_mutex_unlock(&g_mic_lock);
        return -1;
    }
    if (byteLen >= g_mic_capacity) {
        pcm += (byteLen - g_mic_capacity);
        byteLen = g_mic_capacity;
        g_mic_rpos = 0;
        g_mic_wpos = 0;
        g_mic_avail = 0;
    }
    int overflow = (g_mic_avail + byteLen) - g_mic_capacity;
    if (overflow > 0) {
        g_mic_rpos = (g_mic_rpos + overflow) % g_mic_capacity;
        g_mic_avail -= overflow;
    }
    int first = g_mic_capacity - g_mic_wpos;
    if (first > byteLen) first = byteLen;
    memcpy(g_mic_ring + g_mic_wpos, pcm, (size_t)first);
    if (byteLen > first) {
        memcpy(g_mic_ring, pcm + first, (size_t)(byteLen - first));
    }
    g_mic_wpos = (g_mic_wpos + byteLen) % g_mic_capacity;
    g_mic_avail += byteLen;
    pthread_mutex_unlock(&g_mic_lock);
    return 0;
}

void xdeskHostMicStop(void) {
    pthread_mutex_lock(&g_mic_lifecycle);
    stopMicLocked();
    pthread_mutex_unlock(&g_mic_lifecycle);
}

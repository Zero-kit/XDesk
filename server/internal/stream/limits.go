package stream

// Maximum encoded video access unit, excluding transport framing.
const MaxVideoFrameSize = 32 << 20
const RelayVideoHeader = 6
const RelayFlagHDR10 = 0x08

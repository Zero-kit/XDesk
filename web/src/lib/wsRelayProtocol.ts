// Wire values shared by the relay player, sender and decoder.
export const RelayVideoKind = 0x01;
export const RelayAudioKind = 0x02;
export const RelayControlKind = 0x03;
export const RelayInputKind = 0x04;

export const RelayVideoHeader = 6;
export const RelayKeyframeFlag = 0x01;
export const RelayHEVCFlag = 0x02;
export const RelayAV1Flag = 0x04;

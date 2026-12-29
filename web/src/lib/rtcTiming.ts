// All W3C delay totals are cumulative seconds. Compare samples from the same RTP stream.
type Counters = Partial<RTCInboundRtpStreamStats>;

function meanMs(time: number | undefined, prevTime: number | undefined,
                count: number | undefined, prevCount: number | undefined) {
  if (time == null || prevTime == null || count == null || prevCount == null ||
      time < prevTime || count <= prevCount) return;
  const ms = 1000 * (time - prevTime) / (count - prevCount);
  return Number.isFinite(ms) ? ms : undefined;
}

export function rtcTiming(now: Counters, prev?: Counters) {
  if (!prev || now.id !== prev.id || now.ssrc !== prev.ssrc) return {};
  return {
    jitterMs: meanMs(now.jitterBufferDelay, prev.jitterBufferDelay, now.jitterBufferEmittedCount, prev.jitterBufferEmittedCount),
    decodeMs: meanMs(now.totalDecodeTime, prev.totalDecodeTime, now.framesDecoded, prev.framesDecoded),
    freezes: now.freezeCount,
    frozenSeconds: now.totalFreezesDuration,
  };
}

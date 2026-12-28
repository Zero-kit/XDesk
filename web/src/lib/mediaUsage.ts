// Browser counters are cumulative for the lifetime of each inbound RTP
// stream. Polling may pause or overlap the final snapshot on route changes.
const received = new WeakMap<RTCPeerConnection, Map<string, number>>();

export function receivedMediaDelta(pc: RTCPeerConnection, stats: RTCStatsReport) {
  let bytes = received.get(pc);
  if (!bytes) {
    bytes = new Map();
    received.set(pc, bytes);
  }
  let delta = 0;
  for (const [id, stat] of stats) {
    if (stat.type !== "inbound-rtp" || (stat.kind !== "audio" && stat.kind !== "video")) continue;
    const current = stat.bytesReceived;
    const last = bytes.get(id) ?? 0;
    if (typeof current === "number" && Number.isFinite(current) && current > last) {
      bytes.set(id, current);
      delta += current - last;
    }
  }
  return delta;
}

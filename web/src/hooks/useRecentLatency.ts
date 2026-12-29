import { useEffect, useRef, useState } from "react";
import { accountSyncOwner } from "../lib/accountSync";

type Reading = { id: string; ms: number; at: number };

// Relay and direct measurements are specific to this controller. Keep them
// in memory on this origin, separate from synced device preferences and logs.
function channel(owner: string) {
  if (!owner || typeof BroadcastChannel === "undefined") return;
  try { return new BroadcastChannel("xdesk.latency." + owner); }
  catch { /* The device list works without cross-window messaging. */ }
}

export function useStreamLatency(id: string, connected: boolean) {
  const sender = useRef<BroadcastChannel>();
  const sampled = useRef(0);
  useEffect(() => {
    if (!connected) return;
    sampled.current = 0;
    sender.current = channel(accountSyncOwner());
    return () => {
      sender.current?.close();
      sender.current = undefined;
    };
  }, [id, connected]);
  return (ms: number | null) => {
    if (!sender.current || ms == null || !Number.isFinite(ms) || ms < 0) return;
    const at = Date.now();
    if (at - sampled.current < 10_000) return;
    sampled.current = at;
    sender.current.postMessage({ id, ms: Math.round(ms), at } satisfies Reading);
  };
}

export function useRecentLatency(owner: string) {
  const [readings, setReadings] = useState(() => new Map<string, Reading>());
  useEffect(() => {
    const receiver = channel(owner);
    if (!receiver) return;
    receiver.onmessage = ({ data }: MessageEvent<Reading>) => {
      if (!data || typeof data.id !== "string" || !Number.isSafeInteger(data.ms) || data.ms < 0 || data.ms >= 60_000 ||
        !Number.isSafeInteger(data.at) || Math.abs(Date.now() - data.at) > 60_000) return;
      setReadings(previous => new Map(previous).set(data.id, data));
    };
    return () => {
      receiver.close();
      setReadings(new Map());
    };
  }, [owner]);
  return (id: string, connectedAt = 0) => {
    const sample = readings.get(id);
    return sample && sample.at >= connectedAt && Date.now() - sample.at < 86_400_000 ? sample.ms : undefined;
  };
}

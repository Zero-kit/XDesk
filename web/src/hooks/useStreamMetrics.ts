import { useEffect, useRef, useState } from "react";
import type { StreamRates } from "../lib/streamControl";
import type { StreamStats } from "./useStreamStatsAndAbr";

export function useStreamMetrics(
  showMetrics: boolean, showMetricsRef: { current: boolean }, transportMode: string,
  onOverload: () => void,
) {
  const [hostPipeline, setHostPipeline] = useState("");
  const latestRates = useRef<StreamRates>({});
  const [rates, setRates] = useState(latestRates.current);
  const reportRates = (next: StreamRates) => {
    if (next.av1Overloaded) onOverload();
    // The HUD only needs a render when the remote audio status changes.
    const audioChanged = !!latestRates.current.audioFailed !== !!next.audioFailed;
    latestRates.current = next;
    if (showMetricsRef.current || audioChanged) setRates(next);
  };
  const activeAudio = useRef(false);
  const [receivingAudio, setReceivingAudio] = useState(false);
  const reportAudio = (active: boolean) => {
    if (activeAudio.current === active) return;
    activeAudio.current = active;
    setReceivingAudio(active);
  };
  const [stats, setStats] = useState<StreamStats>({
    rttMs: null,
    fps: null,
    videoKbps: null,
    codec: "",
    routeType: "",
    remoteIP: "",
  });
  const [fpsHistory, setFpsHistory] = useState<number[]>([]);
  const recordSample = (sample: StreamStats) => {
    reportAudio((sample.audioKbps ?? 0) > 0);
    if (!showMetricsRef.current) return;
    setStats(sample);
    // Record only fresh samples. A gap starts a new trend rather than repeating the last FPS.
    const fps = sample.fps;
    setFpsHistory(prev => fps == null ? [] : [...prev.slice(-29), Math.round(fps)]);
  };
  useEffect(() => {
    if (showMetrics) setRates(latestRates.current);
    // Wait for a fresh sample after opening the panel or changing routes.
    setFpsHistory([]);
    setStats({ rttMs: null, fps: null, videoKbps: null, codec: "" });
  }, [showMetrics, transportMode]);
  const resetMetrics = () => {
    reportAudio(false);
    reportRates({});
    setStats({ rttMs: null, fps: null, videoKbps: null, codec: "", routeType: "", remoteIP: "" });
    setFpsHistory([]);
    setHostPipeline("");
  };
  return {
    hostPipeline, setHostPipeline, rates, reportRates, receivingAudio, stats,
    fpsHistory, recordSample, resetMetrics,
  };
}

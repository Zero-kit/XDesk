import { useEffect, useRef, useState } from "react";
import { traceFrameRates } from "../lib/diagnostics";
import type { StreamRates } from "../lib/streamControl";
import type { StreamStats } from "./useStreamStatsAndAbr";

export function useStreamMetrics(
  showMetrics: boolean, showMetricsRef: { current: boolean }, transportMode: string,
  onOverload: () => void,
) {
  const [hostPipeline, setHostPipeline] = useState("");
  const latestRates = useRef<StreamRates>({});
  const reportedAt = useRef(0);
  const [rates, setRates] = useState(latestRates.current);
  const reportRates = (next: StreamRates) => {
    if (next.av1Overloaded) onOverload();
    // The HUD only needs a render when the remote audio status changes.
    const audioChanged = !!latestRates.current.audioFailed !== !!next.audioFailed;
    latestRates.current = next;
    reportedAt.current = performance.now();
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
    const host = latestRates.current;
    if (performance.now() - reportedAt.current > 3000 &&
        (host.capture != null || host.encode != null || host.send != null)) {
      reportRates({ audioFailed: host.audioFailed });
    }
    const { capture, encode, send } = latestRates.current;
    traceFrameRates({
      capture, encode, send, received: sample.receivedFps, decoded: sample.decodedFps,
      output: sample.fps, source: sample.presentationSource,
    });
    if (!showMetricsRef.current) return;
    setStats(sample);
    // Record only fresh samples. A gap starts a new trend rather than repeating the last FPS.
    const fps = sample.fps;
    setFpsHistory(prev => fps == null ? [] : [...prev.slice(-29), Math.round(fps)]);
  };
  useEffect(() => {
    latestRates.current = {};
    setRates({});
  }, [transportMode]);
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

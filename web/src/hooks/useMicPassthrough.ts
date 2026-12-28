import { MIC_CAPTURE_CODE } from "../lib/micCapture";
import { tr } from "../i18n/index.ts";
import { useEffect, useRef, useState } from "react";

interface UseMicPassthroughOptions {
  enabled?: boolean;
  connState: "connecting" | "connected" | "error";
  sendCtrl: (packet: string | Uint8Array) => boolean;
  buffered?: () => number;
  showToast: (msg: string, durationMs?: number) => void;
}

interface MicRequest {
  id: number;
  stream?: MediaStream;
  ctx?: AudioContext;
  source?: MediaStreamAudioSourceNode;
  processor?: AudioWorkletNode;
  timer?: number;
  sent?: boolean;
  active?: boolean;
}

let sequence = 0;

export function useMicPassthrough({ connState, sendCtrl, buffered, showToast, enabled = true }: UseMicPassthroughOptions) {
  const [status, setStatus] = useState<"off" | "pending" | "on">("off");
  const current = useRef<MicRequest | null>(null);
  const allowed = useRef(false);
  allowed.current = enabled && connState === "connected";

  const stopMic = (notifyHost = true) => {
    const req = current.current;
    if (!req) return;
    current.current = null;
    setStatus("off");
    clearTimeout(req.timer);
    if (req.processor) {
      req.processor.port.onmessage = null;
      req.processor.port.close();
      req.processor.disconnect();
    }
    req.source?.disconnect();
    req.stream?.getTracks().forEach(track => track.stop());
    void req.ctx?.close().catch(() => {});
    if (notifyHost && req.sent) sendCtrl(JSON.stringify({ type: "mic.stop", mic: req.id }));
  };

  const fail = (req: MicRequest, message: string) => {
    if (req !== current.current) return;
    stopMic();
    showToast(message, 4000);
  };

  useEffect(() => {
    if (!allowed.current) stopMic(connState === "connected");
  }, [connState, enabled]);

  useEffect(() => {
    allowed.current = enabled && connState === "connected";
    const stop = () => stopMic();
    const onVisibility = () => { if (document.hidden) stop(); };
    document.addEventListener("visibilitychange", onVisibility);
    window.addEventListener("pagehide", stop);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      window.removeEventListener("pagehide", stop);
      allowed.current = false;
      stopMic();
    };
  }, []);

  const onMicAck = (id: number, ok: boolean, reason?: string) => {
    const req = current.current;
    if (!allowed.current || !req?.sent || req.id !== id) return;
    if (!ok) {
      fail(req, tr(reason === "busy" ? "micRemoteBusy" : reason === "unavailable" ? "micRemoteUnavailable" : "micInterrupted"));
      return;
    }
    // The peer renews the lease every two seconds while its device drains.
    // Lost error notifications and suspended audio processors must fail closed.
    clearTimeout(req.timer);
    req.timer = window.setTimeout(() => fail(req, tr("micInterrupted")), 6000);
    if (req.active || !req.source || !req.processor || !req.ctx) return;
    try {
      req.source.connect(req.processor);
      req.processor.connect(req.ctx.destination);
      req.active = true;
      setStatus("on");
      showToast(tr("microphoneForwardingOn"), 3500);
    } catch {
      fail(req, tr("micInterrupted"));
    }
  };

  const toggleMic = async () => {
    if (current.current) {
      stopMic();
      showToast(tr("microphoneForwardingOff"));
      return;
    }
    if (!allowed.current) return;
    if (!navigator.mediaDevices?.getUserMedia || typeof AudioWorkletNode === "undefined") {
      showToast(tr("microphoneUnavailable"), 3500);
      return;
    }
    const req: MicRequest = { id: sequence = (sequence + 1) >>> 0 || 1 };
    current.current = req;
    setStatus("pending");
    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true },
        video: false,
      });
      if (!allowed.current || current.current !== req) {
        stream.getTracks().forEach(track => track.stop());
        return;
      }
      req.stream = stream;
      for (const track of stream.getTracks()) track.onended = () => fail(req, tr("micInterrupted"));
      req.timer = window.setTimeout(() => fail(req, tr("micRemoteTimeout")), 6000);
      const ctx = new AudioContext({ sampleRate: 16000 });
      req.ctx = ctx;
      const url = URL.createObjectURL(new Blob([MIC_CAPTURE_CODE], { type: "application/javascript" }));
      try {
        await Promise.all([ctx.resume(), ctx.audioWorklet.addModule(url)]);
      } finally {
        URL.revokeObjectURL(url);
      }
      if (!allowed.current || current.current !== req) return;
      req.source = ctx.createMediaStreamSource(stream);
      const processor = new AudioWorkletNode(ctx, "xdesk-mic-capture", {
        channelCount: 1, channelCountMode: "explicit", processorOptions: { mic: req.id },
      });
      req.processor = processor;
      processor.onprocessorerror = () => fail(req, tr("micInterrupted"));
      processor.port.onmessage = ({ data }) => {
        if (current.current !== req || !req.active || !allowed.current) return;
        // Drop stale speech after a blocked UI task or a saturated link.
        if (ctx.currentTime - data.time > 0.12 || (buffered?.() ?? 0) >= 4 * 645) return;
        if (!sendCtrl(new Uint8Array(data.frame))) fail(req, tr("micInterrupted"));
      };
      req.sent = true;
      if (!sendCtrl(JSON.stringify({ type: "mic.start", mic: req.id }))) fail(req, tr("controlChannelDisconnected"));
    } catch {
      fail(req, tr(req.stream ? "microphoneUnavailable" : "microphoneDenied"));
    }
  };

  return { micOn: status === "on", micPending: status === "pending", toggleMic, stopMic, onMicAck };
}

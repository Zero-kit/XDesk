import { tr } from "../i18n/index.ts";
import { useEffect, useRef, useState } from "react";

interface UseMicPassthroughOptions {
  enabled?: boolean;
  connState: "connecting" | "connected" | "error";
  sendCtrl: (jsonText: string) => boolean;
  showToast: (msg: string, durationMs?: number) => void;
}

const TARGET_SAMPLE_RATE = 16000;
const CHUNK_SAMPLES = 640; // 40ms at 16 kHz = 1280 bytes PCM16 mono

function bytesToBase64(bytes: Uint8Array): string {
  let bin = "";
  for (let i = 0; i < bytes.length; i++) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin);
}

export function useMicPassthrough({ connState, sendCtrl, showToast, enabled = true }: UseMicPassthroughOptions) {
  const [micOn, setMicOn] = useState(false);
  const streamRef = useRef<MediaStream | null>(null);
  const ctxRef = useRef<AudioContext | null>(null);
  const procRef = useRef<ScriptProcessorNode | null>(null);
  const srcRef = useRef<MediaStreamAudioSourceNode | null>(null);
  const activeRef = useRef(false);
  const allowedRef = useRef(false);
  const pendingRequest = useRef<symbol | null>(null);
  allowedRef.current = enabled && connState === "connected";

  const stopMic = (notifyHost = true) => {
    activeRef.current = false;
    setMicOn(false);
    try {
      procRef.current?.disconnect();
      srcRef.current?.disconnect();
    } catch {
      // ignore disconnect errors
    }
    procRef.current = null;
    srcRef.current = null;
    if (ctxRef.current) {
      void ctxRef.current.close().catch(() => {});
      ctxRef.current = null;
    }
    if (streamRef.current) {
      for (const t of streamRef.current.getTracks()) {
        t.stop();
      }
      streamRef.current = null;
    }
    if (notifyHost) {
      sendCtrl(JSON.stringify({ type: "mic.stop" }));
    }
  };

  useEffect(() => {
    if (!allowedRef.current) {
      pendingRequest.current = null;
      if (activeRef.current) stopMic(connState === "connected");
    }
  }, [connState, enabled]);

  useEffect(() => {
    allowedRef.current = enabled && connState === "connected";
    return () => {
      allowedRef.current = false;
      pendingRequest.current = null;
      if (activeRef.current) {
        stopMic(true);
      }
    };
  }, []);

  const toggleMic = async () => {
    if (activeRef.current) {
      stopMic(true);
      showToast(tr("microphoneForwardingOff"));
      return;
    }
    if (!allowedRef.current || pendingRequest.current) return;
    if (!navigator.mediaDevices?.getUserMedia) {
      showToast(tr("microphoneUnavailable"), 3500);
      return;
    }
    const request = Symbol();
    pendingRequest.current = request;
    try {
      const media = await navigator.mediaDevices.getUserMedia({
        audio: {
          channelCount: 1,
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
        },
        video: false,
      });
      if (!allowedRef.current || pendingRequest.current !== request) {
        for (const track of media.getTracks()) track.stop();
        return;
      }
      streamRef.current = media;
      const AudioCtx = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
      const audioCtx = new AudioCtx();
      ctxRef.current = audioCtx;
      const source = audioCtx.createMediaStreamSource(media);
      const processor = audioCtx.createScriptProcessor(2048, 1, 1);

      const srcRate = audioCtx.sampleRate || 48000;
      const ratio = srcRate / TARGET_SAMPLE_RATE;
      let fracPos = 0;
      const pcmQueue: number[] = [];

      processor.onaudioprocess = (ev) => {
        if (!activeRef.current) return;
        const input = ev.inputBuffer.getChannelData(0);
        while (fracPos < input.length) {
          const idx = Math.floor(fracPos);
          const s = Math.max(-1, Math.min(1, input[idx]));
          pcmQueue.push(s < 0 ? Math.round(s * 0x8000) : Math.round(s * 0x7fff));
          fracPos += ratio;
        }
        fracPos -= input.length;

        while (pcmQueue.length >= CHUNK_SAMPLES) {
          const chunk = new Int16Array(CHUNK_SAMPLES);
          for (let i = 0; i < CHUNK_SAMPLES; i++) {
            chunk[i] = pcmQueue[i];
          }
          pcmQueue.splice(0, CHUNK_SAMPLES);
          const bytes = new Uint8Array(chunk.buffer, chunk.byteOffset, chunk.byteLength);
          sendCtrl(
            JSON.stringify({
              type: "mic.pcm",
              rate: TARGET_SAMPLE_RATE,
              data: bytesToBase64(bytes),
            }),
          );
        }
      };

      // Route through a silent gain node so onaudioprocess fires without local echo feedback.
      const silentGain = audioCtx.createGain();
      silentGain.gain.value = 0;
      source.connect(processor);
      processor.connect(silentGain);
      silentGain.connect(audioCtx.destination);

      srcRef.current = source;
      procRef.current = processor;
      activeRef.current = true;
      setMicOn(true);
      showToast(tr("microphoneForwardingOn"), 3500);
    } catch {
      if (pendingRequest.current === request) {
        stopMic(false);
        showToast(tr("microphoneDenied"), 3500);
      }
    } finally {
      if (pendingRequest.current === request) pendingRequest.current = null;
    }
  };

  return { micOn, toggleMic, stopMic };
}

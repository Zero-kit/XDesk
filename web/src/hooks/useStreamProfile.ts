import { useRef, useState, type MutableRefObject } from "react";
import type { Device } from "../lib/api";
import type { ControllerPreferences, DeviceStreamPreferences } from "../lib/prefs";
import { getTargetBitrateKbps } from "../lib/streamPresets";
import { useIsomorphicLayoutEffect } from "./useIsomorphicLayoutEffect";
import type { useStreamChannels } from "./useStreamChannels";
import { useStreamChroma } from "./useStreamChroma";
import { useStreamCodec } from "./useStreamCodec";

interface ProfileOptions {
  device: Pick<Device, "id" | "os">;
  prefs: ControllerPreferences;
  source?: string;
  hz?: number;
  connected: boolean;
  isMobileViewOnly: boolean;
  hostClipboard: string;
  transportModeRef: ReturnType<typeof useStreamChannels>["transportModeRef"];
  audioEnabled: MutableRefObject<boolean>;
  viewOnlyRef: MutableRefObject<boolean>;
  remoteCursorModeRef: MutableRefObject<boolean>;
  sendCtrl: ReturnType<typeof useStreamChannels>["sendCtrl"];
  showToast: (message: string, durationMs?: number) => void;
  refreshCodec: () => void;
  onDevicePrefsChange?: (next: Partial<DeviceStreamPreferences>) => void;
}

export function useStreamProfile({
  device, prefs, source, hz, connected, isMobileViewOnly, hostClipboard, transportModeRef,
  audioEnabled, viewOnlyRef, remoteCursorModeRef, sendCtrl, showToast, refreshCodec, onDevicePrefsChange,
}: ProfileOptions) {
  const [applied, setApplied] = useState<{
    quality: ControllerPreferences["quality"] | null;
    fps: number;
    targetKbps?: number;
    encoderKbps?: number;
    bitrate: number;
  } | null>(null);
  const requestedQuality = useRef<ControllerPreferences["quality"]>(prefs.quality);
  const requestedFps = useRef<ControllerPreferences["fpsCap"]>(prefs.fpsCap);
  const transportPrefRef = useRef<ControllerPreferences["transportMode"]>(prefs.transportMode);
  useIsomorphicLayoutEffect(() => { transportPrefRef.current = prefs.transportMode; }, [prefs.transportMode]);
  const chroma = useStreamChroma({
    initial: !isMobileViewOnly && prefs.chroma === "444",
    connected: connected && !isMobileViewOnly,
    onConfirmed: active => onDevicePrefsChange?.({ chroma: active ? "444" : "420" }),
    showToast,
  });
  const chroma444Ref = chroma.requested;
  const codec = useStreamCodec({
    device, prefs, fixedProfile: isMobileViewOnly, source, hz, requestedQuality,
    chroma444Ref, transportModeRef,
    onRelayProfileChanged: () => sendStreamPrefs(),
    onCodecFallback: () => refreshCodec(),
  });

  // Build one media profile for relay setup and subsequent control packets.
  // Clipboard settings stay on the reliable channel after authentication.
  const mediaPreferences = (quality = requestedQuality.current, fpsCap = requestedFps.current) => {
    const ws = transportModeRef.current === "ws-relay";
    const isRelay = ws || transportPrefRef.current === "turn";
    return {
      type: "stream.prefs",
      quality,
      fps_cap: fpsCap,
      bitrate_kbps: getTargetBitrateKbps(quality, isRelay, prefs.videoLimitKbps),
      video_limit_kbps: prefs.videoLimitKbps,
      audio_enabled: audioEnabled.current,
      abr_enabled: prefs.abrEnabled,
      remote_cursor: remoteCursorModeRef.current,
      cursor_overlay: remoteCursorModeRef.current && !viewOnlyRef.current,
      chroma_444: chroma444Ref.current,
      // RTC's payload is fixed by offer/answer.
      ...(ws && codec.relayFields(quality)),
    };
  };

  const sendStreamPrefs = (quality = requestedQuality.current, fpsCap = requestedFps.current) => {
    if (isMobileViewOnly) {
      return sendCtrl(JSON.stringify({ type: "audio.prefs", audio_enabled: audioEnabled.current }));
    }
    return sendCtrl(JSON.stringify({
      ...mediaPreferences(quality, fpsCap),
      clipboard_mode: viewOnlyRef.current ? "off" : hostClipboard,
    }));
  };

  const handleQualityChange = (q: ControllerPreferences["quality"]) => {
    if (requestedQuality.current !== q) codec.resetConstraint();
    requestedQuality.current = q;
    sendStreamPrefs(q, requestedFps.current);
    onDevicePrefsChange?.({ quality: q });
  };

  const handleFpsCapChange = (f: ControllerPreferences["fpsCap"]) => {
    requestedFps.current = f;
    codec.setFrameRate(f);
    sendStreamPrefs(requestedQuality.current, f);
    onDevicePrefsChange?.({ fpsCap: f });
  };

  return {
    applied, setApplied, requestedQuality, requestedFps, transportPrefRef, chroma, chroma444Ref,
    codec, mediaPreferences, sendStreamPrefs, handleQualityChange, handleFpsCapChange,
  };
}

import { useEffect, useRef, useState, type MutableRefObject } from "react";
import { tr } from "../i18n/index.ts";
import type { Device } from "../lib/api";
import type { ControllerPreferences } from "../lib/prefs";
import { getTargetBitrateKbps } from "../lib/streamPresets";
import { autoAV1Candidate, CodecSession, decodeTarget, relayProfile } from "../lib/videoNegotiation";
import type { StreamStats } from "./useStreamStatsAndAbr";
import type { useStreamChannels } from "./useStreamChannels";

interface StreamCodecOptions {
  device: Pick<Device, "id" | "os">;
  prefs: ControllerPreferences;
  fixedProfile: boolean;
  source?: string;
  hz?: number;
  requestedQuality: MutableRefObject<ControllerPreferences["quality"]>;
  chroma444Ref: MutableRefObject<boolean>;
  transportModeRef: ReturnType<typeof useStreamChannels>["transportModeRef"];
  onRelayProfileChanged: () => void;
  onCodecFallback: () => void;
}

export function useStreamCodec({
  device, prefs, fixedProfile, source, hz, requestedQuality, chroma444Ref,
  transportModeRef, onRelayProfileChanged, onCodecFallback,
}: StreamCodecOptions) {
  const codecPrefRef = useRef(prefs.codec);
  codecPrefRef.current = prefs.codec;
  const [codecs] = useState(() => ({ current: new CodecSession() }));
  const pendingCodecProbe = useRef<Promise<void> | null>(null);
  const relayProfileChanged = useRef(onRelayProfileChanged);
  relayProfileChanged.current = onRelayProfileChanged;
  const probeAV1 = autoAV1Candidate(device.os, prefs.quality, prefs.videoLimitKbps, prefs.abrEnabled);
  const eligibleAV1 = (quality = requestedQuality.current) =>
    autoAV1Candidate(device.os, quality, prefs.videoLimitKbps, codecs.current.constrained);

  useEffect(() => {
    codecs.current = new CodecSession();
  }, [codecs, device.id, prefs.codec, fixedProfile]);

  const relayLimit = getTargetBitrateKbps(prefs.quality, true, prefs.videoLimitKbps);
  const rtcLimit = getTargetBitrateKbps(prefs.quality, prefs.transportMode === "turn", prefs.videoLimitKbps);
  useEffect(() => {
    if (fixedProfile) return;
    let active = true;
    const session = codecs.current;
    const target = decodeTarget(source, hz, prefs.fpsCap, relayLimit);
    const before = session.overload;
    session.setFrameRate(target.framerate);
    pendingCodecProbe.current = relayProfile(prefs.codec, probeAV1, target, rtcLimit * 1000).then(caps => {
      if (!active) return;
      pendingCodecProbe.current = null;
      const previous = session.relay;
      session.relay = caps;
      if (previous.codec === caps.codec && previous.hevc === caps.hevc && before === session.overload) return;
      if (transportModeRef.current === "ws-relay") relayProfileChanged.current();
    });
    return () => {
      active = false;
      pendingCodecProbe.current = null;
    };
  }, [codecs, device.id, prefs.codec, fixedProfile, probeAV1, prefs.fpsCap, source, hz, relayLimit, rtcLimit, transportModeRef]);

  const mayAdaptAV1 = (session: CodecSession) =>
    !fixedProfile && !document.hidden && !chroma444Ref.current && codecPrefRef.current === "auto" &&
    !session.overload && !session.hostAV1Failed;

  const avoidSlowAV1 = (reason: "encode" | "decode") => {
    const session = codecs.current;
    if (!mayAdaptAV1(session)) return;
    session.markOverloaded(reason);
    onCodecFallback();
  };

  return {
    codecs, codecPrefRef, pendingCodecProbe, avoidSlowAV1,
    autoAV1: () => codecs.current.autoAV1(true) && eligibleAV1(),
    relayFields: (quality: ControllerPreferences["quality"]) =>
      codecs.current.relayFields(prefs.codec, !!chroma444Ref.current, eligibleAV1(quality)),
    resetConstraint: () => { codecs.current.constrained = false; },
    setFrameRate: (fps: number) => codecs.current.setFrameRate(hz && hz > 1 ? Math.min(fps, hz) : fps),
    onHostAV1Failure: () => { codecs.current.hostAV1Failed = true; },
    onRelayCodecFailure: (codec: string) => {
      if (codec === "AV1") codecs.current.relayAV1Failed = true;
      else codecs.current.relayHEVCFailed = true;
      onRelayProfileChanged();
    },
    fallbackNote: (relay: boolean, codec: string) => {
      const note = codecs.current.fallbackNote(prefs.codec, relay, codec);
      if (note) return tr(note);
    },
    observe: (sample: StreamStats, relay: object | null, peer: RTCPeerConnection | null, targetKbps?: number) => {
      const route = relay ?? peer;
      const session = codecs.current;
      if (!route || !mayAdaptAV1(session)) return;
      const load = session.observe(route, sample, performance.now(), targetKbps || (relay ? relayLimit : rtcLimit));
      if (load === "decode") avoidSlowAV1("decode");
      if (load === "network" && prefs.abrEnabled && !eligibleAV1() &&
          autoAV1Candidate(device.os, requestedQuality.current, prefs.videoLimitKbps, true)) {
        session.constrained = true;
        // The WS path supports in-band switches. WebRTC uses the next offer.
        if (relay && session.autoAV1()) onCodecFallback();
      }
    },
  };
}

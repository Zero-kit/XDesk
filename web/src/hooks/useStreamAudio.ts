import { useRef, useState, type RefObject } from "react";
import type { MessageKey } from "../i18n/index.ts";

export function useStreamAudio(
  initiallyEnabled: boolean,
  videoRef: RefObject<HTMLVideoElement>,
  transport: RefObject<"p2p" | "ws-relay">,
  relay: RefObject<{ unlockAudio(): boolean }>,
) {
  const [audioHint, setAudioHint] = useState<MessageKey | "">("");
  const [audioOn, setAudioOn] = useState(initiallyEnabled);
  const audioEnabled = useRef(audioOn);
  const autoplayMutedRef = useRef(false);

  const enableAudio = (manual: boolean) => {
    if (transport.current === "ws-relay") {
      if (!relay.current?.unlockAudio()) return;
    } else if (videoRef.current) {
      const video = videoRef.current;
      video.muted = false;
      void video.play().catch(() => {
        // A failed play on a replaced video must not mute its successor.
        if (video !== videoRef.current || transport.current !== "p2p") return;
        video.muted = true;
        if (manual) setAudioHint("browserBlockedAudioPlayback");
        setAudioOn(false);
        void video.play().catch(() => {});
      });
    }
    setAudioOn(true);
  };

  const unlockAutoplayAudio = () => {
    if (!autoplayMutedRef.current) return;
    autoplayMutedRef.current = false;
    setAudioHint("");
    enableAudio(false);
  };

  const handleToggleAudio = () => {
    autoplayMutedRef.current = false;
    setAudioHint("");
    if (audioOn) setAudioOn(false);
    else enableAudio(true);
  };

  return {
    audioHint, setAudioHint, audioOn, setAudioOn, audioEnabled,
    autoplayMutedRef, unlockAutoplayAudio, handleToggleAudio,
  };
}

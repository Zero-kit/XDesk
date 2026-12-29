import { useCallback, useRef, useState } from "react";
import { tr } from "../i18n";
import { VideoWatch } from "../lib/videoWatch";
import { StreamRetry } from "../lib/streamRetry";
import type { ConnState } from "./useStreamConnection";

export function useStreamPresentation() {
  const watch = useRef(new VideoWatch());
  const retryRef = useRef(new StreamRetry());
  const [connState, setConnState] = useState<ConnState>("connecting");
  const [connStage, setConnStage] = useState(tr("connectingToRemoteDesktop"));
  const [connError, setIssue] = useState({ message: "", noVideo: false });
  const [recovering, setRecovering] = useState(false);
  const setConnError = useCallback((message: string, noVideo = false) => {
    setIssue(previous => previous.message === message && previous.noVideo === noVideo
      ? previous : { message, noVideo });
  }, []);
  const presented = useCallback(() => {
    if (watch.current.failed || !watch.current.show(performance.now())) return;
    retryRef.current.reset();
    setRecovering(false);
    setConnState("connected");
    setConnError("");
  }, [setConnError]);

  return { watch, retryRef, connState, setConnState, connStage, setConnStage,
    connError, setConnError, presented, recovering, setRecovering };
}

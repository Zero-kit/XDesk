import { useCallback, useRef, useState } from "react";
import { tr } from "../i18n";
import { VideoWatch } from "../lib/videoWatch";
import { StreamRetry } from "../lib/streamRetry";
import type { NextStep, SetConnectionError } from "../lib/connectionIssue";
import type { ConnState } from "./useStreamConnection";

export function useStreamPresentation() {
  const watch = useRef(new VideoWatch());
  const retryRef = useRef(new StreamRetry());
  const [connState, setConnState] = useState<ConnState>("connecting");
  const [connStage, setConnStage] = useState(tr("connectingToRemoteDesktop"));
  const [connError, setIssue] = useState<{ message: string; nextStep?: NextStep }>({ message: "" });
  const [recovering, setRecovering] = useState(false);
  const setConnError = useCallback<SetConnectionError>((message, nextStep) => {
    setIssue(previous => previous.message === message && previous.nextStep === nextStep
      ? previous : { message, nextStep });
  }, []);
  const presented = useCallback(() => {
    const first = watch.current.awaitingFirstFrame;
    if (watch.current.failed || !watch.current.show(performance.now())) return;
    retryRef.current.reset();
    setRecovering(false);
    // Later video statistics must not override an input outage.
    setConnState(state => !first && state === "connecting" ? state : "connected");
    setConnError("");
  }, [setConnError]);

  return { watch, retryRef, connState, setConnState, connStage, setConnStage,
    connError, setConnError, presented, recovering, setRecovering };
}

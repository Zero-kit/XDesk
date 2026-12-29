import type { DirectLifecycle } from "./directLifecycle";
import { waitForVideoFrame } from "./videoWatch";
import type { MessageKey } from "../i18n/index.ts";

interface RouteOptions {
  peer: RTCPeerConnection;
  input: RTCDataChannel;
  control: RTCDataChannel;
  lifecycle: DirectLifecycle;
  fixedProfile: boolean;
  active: () => boolean;
  video: () => HTMLVideoElement | null;
  viewOnly: () => boolean;
  onPlayingBlocked: (video: HTMLVideoElement) => void;
  onTransportReady: () => void;
  onPicture: () => void;
  onWaitingForInput: () => void;
  onInterrupted: () => void;
  onReady: (restored: boolean, controlling: boolean) => void;
  onVerify: () => void;
  onFallback: (reason?: MessageKey) => void;
}

// Own the callbacks and deadlines for one peer. Disposing a probe must never
// cancel a timer for its replacement or attach a late track to the player.
export function bindDirectRoute(options: RouteOptions) {
  const { peer, input, control, lifecycle } = options;
  const stream = new MediaStream();
  let cancelFrame: (() => void) | undefined;
  let deadline: number | undefined;
  const probeBudget = 12_000;
  const probeEnd = performance.now() + probeBudget;
  const active = () => lifecycle.phase !== "closed" && lifecycle.phase !== "fallback" && options.active();
  const snapshot = () => ({
    connection: peer.connectionState,
    attached: options.video()?.srcObject === stream,
    viewOnly: options.fixedProfile || options.viewOnly(),
    controlOpen: control.readyState === "open",
    inputOpen: input.readyState === "open",
  });

  const cancelDeadline = () => {
    clearTimeout(deadline);
    deadline = undefined;
  };
  function expireAfter(ms: number, reason?: MessageKey) {
    cancelDeadline();
    const id = window.setTimeout(() => {
      if (deadline !== id || !active()) return;
      // A browser may update readyState before dispatching the open event.
      if (!lifecycle.probing) observe();
      if (deadline === id) observe("failed", reason);
    }, ms);
    deadline = id;
  }

  function observe(event: "observe" | "failed" | "first-frame" = "observe", reason?: MessageKey) {
    if (!active()) return;
    const prev = lifecycle.phase;
    const next = lifecycle.update(event, snapshot());
    if (!next) return;
    if (next.phase === "fallback") {
      cancelDeadline();
      options.onFallback(reason);
      return;
    }
    // A probe has one media deadline measured from transport connection.
    // Receiving a late frame or one of two channels cannot extend its budget.
    if (lifecycle.probing) {
      if (prev === "negotiating") expireAfter(Math.max(0, Math.min(2500, probeEnd - performance.now())));
      if (next.phase === "verifying") options.onVerify();
      return;
    }
    cancelDeadline();
    if ((prev === "negotiating" || prev === "interrupted") && next.phase !== "interrupted") {
      options.onTransportReady();
    }
    switch (next.phase) {
      case "waiting-input":
        options.onWaitingForInput();
        expireAfter(2500, "streamInputTimeout");
        break;
      case "interrupted":
        options.onInterrupted();
        expireAfter(3000);
        break;
      case "controlling":
      case "viewing":
        options.onReady(next.restored, next.phase === "controlling");
    }
  }

  const refresh = () => observe();
  const failed = () => observe("failed");
  if (lifecycle.probing) expireAfter(probeBudget);
  peer.onconnectionstatechange = refresh;
  input.onopen = refresh;
  if (!options.fixedProfile) input.onclosing = input.onclose = failed;
  control.onclosing = control.onclose = failed;

  peer.ontrack = ev => {
    if (!active()) return;
    tuneReceiver(ev.receiver);
    if (!stream.getTracks().some(track => track.id === ev.track.id)) stream.addTrack(ev.track);
    const video = options.video();
    if (!video) return;
    if (video.srcObject !== stream) video.srcObject = stream;
    if (!lifecycle.hasPicture && !cancelFrame && ev.track.kind === "video") {
      cancelFrame = waitForVideoFrame(video, () => {
        if (!active() || video.srcObject !== stream || options.video() !== video) return;
        cancelFrame = undefined;
        options.onPicture();
        observe("first-frame");
      });
    }
    void video.play().catch(() => {
      if (active() && !lifecycle.probing && options.video() === video && video.srcObject === stream) {
        options.onPlayingBlocked(video);
      }
    });
  };

  return {
    peer,
    refresh,
    offered(turn: boolean) {
      if (active() && !lifecycle.probing && lifecycle.phase === "negotiating" && peer.connectionState !== "connected") {
        expireAfter(turn ? 8000 : 5000, "directTimeout");
      }
    },
    promote() {
      if (!active() || !lifecycle.promote(snapshot())) return false;
      cancelDeadline();
      return true;
    },
    close() {
      lifecycle.close();
      cancelDeadline();
      cancelFrame?.();
      const video = options.video();
      if (video?.srcObject === stream) video.srcObject = null;
    },
  };
}

function tuneReceiver(receiver?: RTCRtpReceiver & { playoutDelayHint?: number | null; jitterBufferTarget?: number | null }) {
  if (!receiver) return;
  for (const hint of ["playoutDelayHint", "jitterBufferTarget"] as const) {
    if (hint in receiver) {
      try { receiver[hint] = 0; } catch { /* Optional browser hint. */ }
    }
  }
}

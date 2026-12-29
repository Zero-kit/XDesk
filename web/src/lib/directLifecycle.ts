// One instance per WebRTC attempt. A warm candidate never owns input until
// the asynchronous path check succeeds with the same live media and channels.
type Phase = "negotiating" | "waiting-video" | "waiting-input" | "verifying" |
  "viewing" | "controlling" | "interrupted" | "fallback" | "closed";

type Snapshot = {
  connection: RTCPeerConnectionState;
  attached: boolean;
  viewOnly: boolean;
  controlOpen: boolean;
  inputOpen: boolean;
};

export class DirectLifecycle {
  private state: Phase = "negotiating";
  private picture = false;
  private interrupted = false;
  private candidate: boolean;

  constructor(candidate = false) {
    this.candidate = candidate;
  }

  get phase() { return this.state; }
  get hasPicture() { return this.picture; }
  get probing() { return this.candidate; }

  // Duplicate observations must not restart a deadline or repeat an action.
  private enter(next: Phase) {
    if (next === this.state) return;
    this.state = next;
    if (next === "interrupted") this.interrupted = true;
    const restored = this.interrupted && (next === "viewing" || next === "controlling");
    if (restored) this.interrupted = false;
    return { phase: next, restored };
  }

  update(event: "observe" | "first-frame" | "failed", s: Snapshot) {
    if (this.state === "closed" || this.state === "fallback") return;
    if (event === "failed" || s.connection === "failed" || s.connection === "closed") {
      return this.enter("fallback");
    }
    if (event === "first-frame" && s.attached) this.picture = true;
    if (s.connection === "disconnected") return this.enter(this.candidate ? "fallback" : "interrupted");
    if (s.connection !== "connected") return;
    if (!this.picture || !s.attached) return this.enter("waiting-video");
    // A static desktop may never send another frame. Keep its first picture
    // across channel events, toggles of view-only mode and short outages.
    if ((this.candidate || !s.viewOnly) && (!s.controlOpen || !s.inputOpen)) {
      return this.enter("waiting-input");
    }
    if (this.candidate) return this.enter("verifying");
    return this.enter(s.viewOnly ? "viewing" : "controlling");
  }

  promote(s: Snapshot) {
    if (this.state !== "verifying" || s.connection !== "connected" ||
        !s.attached || !s.controlOpen || !s.inputOpen) return false;
    this.candidate = false;
    this.enter(s.viewOnly ? "viewing" : "controlling");
    return true;
  }

  close() { this.state = "closed"; }
}

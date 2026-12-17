import { registerDevice, SignalingEnvelope, SignalingSocket } from "./api";

/**
 * Browser-based WebRTC Host helper so two browser tabs (or browser + desktop)
 * can immediately verify real signaling, video streaming, and dual DataChannels.
 */
export class BrowserDemoHost {
  private stream: MediaStream | null = null;
  private socket: SignalingSocket | null = null;
  private peers = new Map<string, RTCPeerConnection>();

  async start(deviceId: string, iceServers: RTCIceServer[], onStop: () => void): Promise<void> {
    const stream = await navigator.mediaDevices.getDisplayMedia({
      video: { frameRate: { ideal: 60 } },
      audio: true,
    });
    this.stream = stream;

    const vTrack = stream.getVideoTracks()[0];
    const settings = vTrack?.getSettings();
    const res =
      settings?.width && settings?.height ? `${settings.width}x${settings.height}` : "1920x1080";
    const fps = settings?.frameRate ? Math.round(settings.frameRate) : 60;

    vTrack?.addEventListener("ended", () => {
      this.stop();
      onStop();
    });

    await registerDevice({
      id: deviceId,
      name: "浏览器演示主机",
      os: navigator.platform || "Web",
      gpu: "Browser Capture",
      resolution: res,
      refresh_rate: fps,
      codecs: "H.265,H.264,VP8",
      allow_remote_control: true,
    });

    const sock = new SignalingSocket("host", deviceId);
    this.socket = sock;
    sock.onMessage((msg) => {
      void this.handleSignaling(msg, iceServers);
    });
    sock.connect();
  }

  private async handleSignaling(msg: SignalingEnvelope, iceServers: RTCIceServer[]): Promise<void> {
    if (!this.stream || !this.socket || !msg.from) return;

    if (msg.type === "rtc.offer") {
      const pc = new RTCPeerConnection({ iceServers });
      this.peers.set(msg.from, pc);

      this.stream.getTracks().forEach((track) => {
        pc.addTrack(track, this.stream!);
      });

      pc.onicecandidate = (ev) => {
        if (ev.candidate) {
          this.socket?.send({
            type: "rtc.ice",
            to: msg.from,
            session_id: msg.session_id,
            payload: ev.candidate.toJSON(),
          });
        }
      };

      pc.ondatachannel = (ev) => {
        const ch = ev.channel;
        ch.onmessage = (m) => {
          // Echo clipboard packets back only in self-test if needed; otherwise log.
          if (ch.label === "ctrl-reliable") {
            try {
              const pkt = JSON.parse(m.data as string) as { type?: string };
              if (pkt.type === "ping") {
                ch.send(JSON.stringify({ type: "pong" }));
              }
            } catch {
              // ignore
            }
          }
        };
      };

      const offer = msg.payload as RTCSessionDescriptionInit;
      await pc.setRemoteDescription(new RTCSessionDescription(offer));
      const answer = await pc.createAnswer();
      await pc.setLocalDescription(answer);
      this.socket.send({
        type: "rtc.answer",
        to: msg.from,
        session_id: msg.session_id,
        payload: answer,
      });
    } else if (msg.type === "rtc.ice") {
      const pc = this.peers.get(msg.from);
      if (pc && msg.payload) {
        await pc.addIceCandidate(new RTCIceCandidate(msg.payload as RTCIceCandidateInit));
      }
    } else if (msg.type === "rtc.hangup") {
      const pc = this.peers.get(msg.from);
      if (pc) {
        pc.close();
        this.peers.delete(msg.from);
      }
    }
  }

  stop(): void {
    this.peers.forEach((pc) => pc.close());
    this.peers.clear();
    if (this.socket) {
      this.socket.close();
      this.socket = null;
    }
    if (this.stream) {
      this.stream.getTracks().forEach((t) => t.stop());
      this.stream = null;
    }
  }
}

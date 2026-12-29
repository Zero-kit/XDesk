import { type RelayControlKind, type RelayInputKind } from "./wsRelayProtocol.ts";
import { FILE_CHUNK_BYTES } from "./product.ts";

const encoder = new TextEncoder();

// WebSocket.send takes a synchronous snapshot of the view. Reuse one
// scratch buffer per session and avoid allocating a view per input sample.
export class RelaySender {
  private small = new Uint8Array(2048);
  private delta = this.small.subarray(0, 6);
  private position = this.small.subarray(0, 10);
  private gamepad = this.small.subarray(0, 19);
  private file?: Uint8Array<ArrayBuffer>;

  send(ws: { readyState: number; send(data: Uint8Array<ArrayBuffer>): void } | null, channel: typeof RelayControlKind | typeof RelayInputKind, body: string | Uint8Array): boolean {
    if (!ws || ws.readyState !== WebSocket.OPEN || !body.length) return false;
    let packet: Uint8Array<ArrayBuffer>;
    if (typeof body === "string" && body.length * 3 < this.small.length) {
      // UTF-8 uses at most three bytes per UTF-16 code unit.
      const { written } = encoder.encodeInto(body, this.small.subarray(1));
      packet = this.small.subarray(0, 1 + written);
    } else {
      const bytes = typeof body === "string" ? encoder.encode(body) : body;
      const n = 1 + bytes.length;
      if (n === 6) packet = this.delta;
      else if (n === 10) packet = this.position;
      else if (n === 19) packet = this.gamepad;
      else if (n <= this.small.length) packet = this.small.subarray(0, n);
      else if (n <= FILE_CHUNK_BYTES + 262) {
        // Relay tag, direction, ID length, up to 255 ID bytes and uint32 index.
        this.file ??= new Uint8Array(FILE_CHUNK_BYTES + 262);
        packet = this.file.subarray(0, n);
      } else packet = new Uint8Array(n);
      packet.set(bytes, 1);
    }
    packet[0] = channel;
    try {
      ws.send(packet);
      return true;
    } catch {
      return false;
    }
  }
}

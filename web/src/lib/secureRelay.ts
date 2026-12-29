import { endpointBits } from "./endpointKey.ts";

// Matches server/internal/relaywire. All byte buffers are owned until the
// corresponding WebCrypto operation completes, including reused input views.
const text = new TextEncoder();
const join = (...parts: Uint8Array[]) => {
  const data = new Uint8Array(parts.reduce((n, part) => n + part.length, 0));
  let offset = 0;
  for (const part of parts) { data.set(part, offset); offset += part.length; }
  return data;
};
function iv(header: Uint8Array) {
  const nonce = new Uint8Array(12);
  nonce[0] = header[0];
  nonce.set(header.subarray(2, 10), 4);
  return nonce;
}
const invalid = () => new Error("Invalid encrypted relay record");

export class RelayKeys {
  private tx = new BigUint64Array(7);
  private rx = new BigUint64Array(7);
  private sendKey?: CryptoKey;
  private receiveKey?: CryptoKey;
  private pair?: CryptoKeyPair;
  private verified = false;
  private local?: Uint8Array;

  async hello() {
    this.pair = await crypto.subtle.generateKey({name:"ECDH",namedCurve:"P-256"}, false, ["deriveBits"]);
    this.local = join(Uint8Array.of(0x50), new Uint8Array(await crypto.subtle.exportKey("raw", this.pair.publicKey)));
    return this.local;
  }

  async accept(peer: Uint8Array, session: string, secret: CryptoKey, host = false) {
    if (!this.pair || !this.local || !session || peer.length !== 66 || peer[0] !== 0x50 ||
      peer[1] !== 4 || peer.every((v,i) => v === this.local![i])) throw invalid();
    const pub = await crypto.subtle.importKey("raw",peer.slice(1),{name:"ECDH",namedCurve:"P-256"},false,[]);
    const shared = await crypto.subtle.deriveBits({name:"ECDH",public:pub},this.pair.privateKey,256);
    this.pair = undefined;
    const salt = await crypto.subtle.digest("SHA-256", join(host ? this.local : peer, host ? peer : this.local, text.encode(session)));
    const key = await crypto.subtle.importKey("raw",join(new Uint8Array(shared),new Uint8Array(await endpointBits(secret, "relay"))),"HKDF",false,["deriveBits"]);
    const bits = await crypto.subtle.deriveBits({name:"HKDF",hash:"SHA-256",salt,info:text.encode("XDesk relay v2")},key,512);
    this.sendKey = await crypto.subtle.importKey("raw",host ? bits.slice(0,32) : bits.slice(32),"AES-GCM",false,["encrypt"]);
    this.receiveKey = await crypto.subtle.importKey("raw",host ? bits.slice(32) : bits.slice(0,32),"AES-GCM",false,["decrypt"]);
  }

  async seal(data: Uint8Array<ArrayBuffer>, lane: number) {
    if ((!this.verified && lane !== 0x67) || !this.sendKey || lane < 0x61 || lane > 0x67) throw invalid();
    const header = new Uint8Array(10);
    header[0] = lane;
    const i = lane - 0x61;
    this.tx[i]++;
    if (!this.tx[i]) throw invalid();
    new DataView(header.buffer).setBigUint64(2,this.tx[i]);
    const encrypted = await crypto.subtle.encrypt({name:"AES-GCM",iv:iv(header),additionalData:header},this.sendKey,data);
    return join(header, new Uint8Array(encrypted));
  }

  async open(data: Uint8Array<ArrayBuffer>, proof: boolean) {
    if (proof === this.verified || !this.receiveKey || data.length <= 26 || data[0] < 0x61 || data[0] > 0x67 ||
      (data[0] === 0x67) !== proof) throw invalid();
    const i = data[0] - 0x61;
    const n = new DataView(data.buffer, data.byteOffset).getBigUint64(2);
    if (n <= this.rx[i] || (i !== 0 && n !== this.rx[i]+1n)) throw invalid();
    const plain = await crypto.subtle.decrypt({name:"AES-GCM",iv:iv(data),additionalData:data.subarray(0,10)},
      this.receiveKey,data.subarray(10));
    if (proof) {
      if (plain.byteLength !== 1 || new Uint8Array(plain)[0] !== 1) throw invalid();
      this.verified = true;
    }
    this.rx[i] = n;
    return new Uint8Array(plain);
  }
}

export class SecureRelay {
  private socket: WebSocket;
  private keys = new RelayKeys();
  private ready = false;
  private pending = 0;
  private incoming = 0;
  private sendChain = Promise.resolve();
  private rxChain = Promise.resolve();
  private timer: ReturnType<typeof setTimeout>;
  onready: (() => void) | null = null;
  onopen: (() => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: ((authentication?: boolean) => void) | null = null;
  onmessage: ((event: {data: ArrayBuffer}) => void) | null = null;
  get bufferedAmount() { return this.socket.bufferedAmount + this.pending; }
  get readyState() { return this.socket.readyState; }
  close() { clearTimeout(this.timer); this.socket.close(); }

  constructor(url: string, session: string, secret: CryptoKey) {
    if (!globalThis.crypto?.subtle) throw new Error("HTTPS required for encrypted relay");
    const socket = this.socket = new WebSocket(url);
    socket.binaryType = "arraybuffer";
    const fail = () => { this.close(); this.onerror?.(); };
    this.timer = setTimeout(fail, session.startsWith("desktop/assist_") ? 50_000 : 30_000);
    let accepted = false;
    let resolveReady!: () => void;
    this.sendChain = new Promise<void>(resolve => { resolveReady = resolve; });
    socket.onclose = () => { clearTimeout(this.timer); resolveReady(); this.onclose?.(); };
    socket.onerror = fail;
    socket.onopen = () => {
      this.rxChain = this.keys.hello().then(hello => { socket.send(hello); }).catch(fail);
      // Signaling pairs the relay before the peer can send its public key.
      this.onopen?.();
    };
    socket.onmessage = event => {
      if (!(event.data instanceof ArrayBuffer) || (this.incoming += event.data.byteLength) > 48 * 1024 * 1024) return fail();
      const data = new Uint8Array(event.data);
      this.rxChain = this.rxChain.then(async () => {
        if (socket.readyState !== WebSocket.OPEN) return;
        if (!accepted) {
          await this.keys.accept(data,session,secret);
          socket.send(await this.keys.seal(Uint8Array.of(1),0x67));
          accepted = true;
          return;
        }
        const payload = await this.keys.open(data,!this.ready);
        if (!this.ready) {
          if (payload.length !== 1 || payload[0] !== 1) throw invalid();
          clearTimeout(this.timer);
          this.ready = true;
          resolveReady();
          this.onready?.();
        } else if (socket.readyState === WebSocket.OPEN) this.onmessage?.({data:payload.buffer});
      }).catch(() => {
        this.close();
        this.onerror?.(!this.ready);
      }).finally(() => { this.incoming -= data.length; });
    };
  }

  send(packet: Uint8Array) {
    if (this.bufferedAmount + packet.length > 16 * 1024 * 1024) { this.close(); throw invalid(); }
    const data = packet.slice();
    this.pending += data.length;
    this.sendChain = this.sendChain.then(async () => {
      if (this.readyState !== WebSocket.OPEN || !this.ready) return;
      // Controller input and controls each retain their own FIFO.
      const frame = await this.keys.seal(data, data[0] === 4 ? 0x64 : 0x63);
      if (this.readyState === WebSocket.OPEN) this.socket.send(frame);
    }).catch(() => this.close()).finally(() => { this.pending -= data.length; });
  }
}

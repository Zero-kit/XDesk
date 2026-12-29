// Matches server/internal/endpointkey. Only a non-exportable HKDF key is
// retained by the browser. Controllers never send the input to the service.
const text = new TextEncoder();

export function importEndpoint(value: string) {
  if (!/^xdp1_[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$/.test(value)) throw new Error("endpoint_pairing_invalid");
  const bytes = Uint8Array.from(atob(value.slice(5).replace(/-/g, "+").replace(/_/g, "/") + "="), c => c.charCodeAt(0));
  return crypto.subtle.importKey("raw", bytes, "HKDF", false, ["deriveBits"]);
}

export function endpointBits(key: CryptoKey, purpose: "signal" | "relay") {
  return crypto.subtle.deriveBits({
    name: "HKDF", hash: "SHA-256", salt: new Uint8Array(), info: text.encode("XDesk endpoint v1/" + purpose),
  },key,256);
}

async function signalKey(key: CryptoKey) {
  return crypto.subtle.importKey("raw", await endpointBits(key, "signal"), "AES-GCM", false, ["encrypt","decrypt"]);
}

export async function sealOffer(key: CryptoKey, id: string, offer: RTCSessionDescriptionInit) {
  if (!id) throw new Error("endpoint_pairing_invalid");
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const additionalData = text.encode("XDesk signal v1/rtc.offer/" + id);
  const ciphertext = await crypto.subtle.encrypt({name:"AES-GCM",iv,additionalData},
    await signalKey(key),text.encode(JSON.stringify(offer)));
  const bytes = new Uint8Array(iv.length + ciphertext.byteLength);
  bytes.set(iv);
  bytes.set(new Uint8Array(ciphertext),iv.length);
  let raw = "";
  for (const b of bytes) raw += String.fromCharCode(b);
  return { sealed:btoa(raw) };
}

export async function openAnswer(key: CryptoKey, id: string, packet: unknown): Promise<RTCSessionDescriptionInit> {
  const sealed = (packet as {sealed?:unknown})?.sealed;
  if (!id || typeof sealed !== "string" || sealed.length > 512 * 1024) throw new Error("endpoint_pairing_invalid");
  const bytes = Uint8Array.from(atob(sealed), c => c.charCodeAt(0));
  const additionalData = text.encode("XDesk signal v1/rtc.answer/" + id);
  const plain = await crypto.subtle.decrypt({name:"AES-GCM",iv:bytes.subarray(0,12),additionalData},
    await signalKey(key),bytes.subarray(12));
  const answer = JSON.parse(new TextDecoder().decode(plain));
  if (answer?.type !== "answer" || typeof answer.sdp !== "string") throw new Error("endpoint_pairing_invalid");
  return answer;
}

export function parseInvitation(value: string) {
  const [code, id, secret, extra] = value.trim().split(".");
  if (extra !== undefined || !/^[A-Z2-7]{26}$/.test(code) ||
      !/^assist_[0-9]{10}-[a-f0-9]{32}$/.test(id) ||
      !/^xdp1_[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$/.test(secret)) return null;
  return {code,id,secret};
}

// Each connection uses a fresh, non-exportable private key. The server routes
// only a public key and the host's device-bound ciphertext.
export async function receiveAccountKey(deviceId: string, exchange: (publicKey: string) => Promise<string>) {
  if (!deviceId || !globalThis.crypto?.subtle) throw new Error("endpoint_pairing_unavailable");
  const keys = await crypto.subtle.generateKey({
    name: "RSA-OAEP", modulusLength: 2048, publicExponent: new Uint8Array([1, 0, 1]), hash: "SHA-256",
  }, false, ["encrypt", "decrypt"]);
  const der = await crypto.subtle.exportKey("spki", keys.publicKey);
  const sealed = await exchange(btoa(String.fromCharCode(...new Uint8Array(der))));
  if (typeof sealed !== "string" || sealed.length !== 344) throw new Error("endpoint_pairing_invalid");
  const ciphertext = Uint8Array.from(atob(sealed), c => c.charCodeAt(0));
  const raw = await crypto.subtle.decrypt({
    name: "RSA-OAEP", label: text.encode("XDesk account pairing v1/" + deviceId),
  }, keys.privateKey, ciphertext);
  return new TextDecoder("utf-8", { fatal: true }).decode(raw);
}

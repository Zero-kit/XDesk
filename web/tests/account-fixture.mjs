import { createPublicKey, publicEncrypt } from "node:crypto";

export function sealAccountKey(publicKey, device, secret = "xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8") {
  const key = createPublicKey({ key: Buffer.from(publicKey, "base64"), format: "der", type: "spki" });
  const oaepLabel = Buffer.from("XDesk account pairing v1/" + device);
  const encrypted = publicEncrypt({ key, oaepHash: "sha256", oaepLabel }, Buffer.from(secret));
  return { sealed: encrypted.toString("base64") };
}

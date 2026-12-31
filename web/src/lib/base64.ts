// Use the browser's byte-array codec where available. Older WebViews only
// expose the string-based Web APIs.
export function encodeBase64(bytes: Uint8Array): string {
  const native = (bytes as Uint8Array & { toBase64?: () => string }).toBase64;
  if (native) return native.call(bytes);
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += 8192) {
    // Pass the view directly to avoid expanding its iterator into a temporary array.
    binary += Reflect.apply(String.fromCharCode, undefined, bytes.subarray(offset, offset + 8192));
  }
  return btoa(binary);
}

export function decodeBase64(text: string): Uint8Array<ArrayBuffer> {
  const native = (Uint8Array as typeof Uint8Array & {
    fromBase64?: (input: string) => Uint8Array<ArrayBuffer>;
  }).fromBase64;
  if (native) return native(text);
  const binary = atob(text);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes;
}

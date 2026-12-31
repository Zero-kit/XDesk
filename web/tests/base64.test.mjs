import assert from "node:assert/strict";
import test from "node:test";
import { encodeBase64 } from "../src/lib/base64.ts";

test("Base64 fallback respects view offsets, padding and chunk boundaries", () => {
  const source = Uint8Array.from({ length: 65536 + 10 }, (_, i) => (i * 97 + (i >> 8)) % 256);
  for (const size of [0, 1, 2, 3, 8191, 8192, 8193, 16383, 16384, 16385, 36 * 1024, 65536]) {
    const bytes = source.subarray(7, 7 + size);
    const expected = Buffer.from(bytes).toString("base64");
    assert.equal(encodeBase64(bytes), expected);
    Object.defineProperty(bytes, "toBase64", { value: undefined });
    assert.equal(encodeBase64(bytes), expected);
  }
});

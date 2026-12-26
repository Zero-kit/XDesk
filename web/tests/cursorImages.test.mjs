import assert from "node:assert/strict";
import test from "node:test";
import { CursorImages } from "../src/lib/cursorImages.ts";

test("cursor LRU follows arrival order, including pending decodes and shape changes", t => {
  const images = [];
  const original = globalThis.Image;
  t.after(() => { globalThis.Image = original; });
  globalThis.Image = class {
    naturalWidth = 16;
    naturalHeight = 16;
    constructor() { images.push(this); }
  };
  const cache = new CursorImages();
  const seen = [];
  const show = (hash, cached = false) => cache.show({ hash, cached, png: cached ? undefined : hash }, css => seen.push(css));
  show("first");
  show("second");
  images[1].onload();
  images[0].onload();
  assert.equal(seen.length, 1);
  assert.match(seen[0], /base64,second/);
  for (let i = 2; i < 64; i++) show(String(i));
  show("first", true);
  assert.match(seen.at(-1), /base64,first/);
  show("65");
  show("65", true);
  images[64].onload();
  assert.match(seen.at(-1), /base64,65/);
  show("second", true);
  assert.equal(seen.at(-1), "");
  show("first", true);
  assert.match(seen.at(-1), /base64,first/);
  show("66");
  cache.invalidate();
  images[65].onload();
  assert.match(seen.at(-1), /base64,first/);
  assert.equal(images.length, 66);
});

interface CursorPacket {
  hash?: string;
  cached?: boolean;
  png?: string;
  hot_x?: number;
  hot_y?: number;
}

export interface CursorSprite { src: string; hotX: number; hotY: number }
type Entry = { css?: string; sprite?: CursorSprite };

// Match the ordered control channel's 64-entry LRU. Insert on receipt, not
// after decode, so references can arrive while a PNG is still loading.
export class CursorImages {
  private cache = new Map<string, Entry>();
  private current?: Entry;

  invalidate() {
    this.current = undefined;
  }

  show(pkt: CursorPacket, display: (css: string, sprite?: CursorSprite) => void) {
    const key = pkt.hash;
    const hit = key && this.cache.get(key);
    if (key && hit) {
      this.cache.delete(key);
      this.cache.set(key, hit);
      this.current = hit;
      if (hit.css !== undefined) display(hit.css, hit.sprite);
      return;
    }
    if (pkt.cached || typeof pkt.png !== "string" || !pkt.png) {
      this.invalidate();
      display("");
      return;
    }

    const entry: Entry = {};
    this.current = entry;
    if (key) {
      if (this.cache.size >= 64) this.cache.delete(this.cache.keys().next().value!);
      this.cache.set(key, entry);
    }
    const finish = (sprite?: CursorSprite) => {
      const css = sprite ? `url(${sprite.src}) ${sprite.hotX} ${sprite.hotY}, default` : "";
      entry.sprite = sprite;
      entry.css = css;
      if (!css && key && this.cache.get(key) === entry) this.cache.delete(key);
      if (this.current === entry) display(css, sprite);
    };
    const img = new Image();
    img.onerror = () => finish();
    img.onload = () => {
      try {
        finish(cursorSprite(img, pkt));
      } catch {
        finish();
      }
    };
    img.src = "data:image/png;base64," + pkt.png;
  }
}

function cursorSprite(img: HTMLImageElement, pkt: CursorPacket) {
  const rawHx = Math.max(0, pkt.hot_x || 0);
  const rawHy = Math.max(0, pkt.hot_y || 0);
  const maxDim = Math.max(img.naturalWidth || 0, img.naturalHeight || 0);
  const scale = maxDim > 28 ? 28 / maxDim : 1;
  let src = img.src;
  if (scale < 1) {
    const c = document.createElement("canvas");
    c.width = Math.max(1, Math.round(img.naturalWidth * scale));
    c.height = Math.max(1, Math.round(img.naturalHeight * scale));
    const g = c.getContext("2d");
    if (g) {
      g.imageSmoothingEnabled = true;
      g.imageSmoothingQuality = "high";
      g.drawImage(img, 0, 0, c.width, c.height);
      src = c.toDataURL("image/png");
    }
  }
  return { src, hotX: Math.round(rawHx * scale), hotY: Math.round(rawHy * scale) };
}

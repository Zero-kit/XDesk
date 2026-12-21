export function menuPlacement(
  r: Pick<DOMRect, "top" | "right" | "left" | "bottom">,
  w: number,
  h: number,
  width: number,
  height: number,
) {
  const below = height - r.bottom - 14,
    above = r.top - 14;
  const flip = h > below && above > below;
  const maxHeight = Math.max(0, flip ? above : below);
  return {
    left: Math.max(
      8,
      Math.min(width - w - 8, r.left + w + 8 > width ? r.right - w : r.left),
    ),
    top: flip ? Math.max(8, r.top - 6 - Math.min(h, maxHeight)) : r.bottom + 6,
    maxHeight,
  };
}

export function tooltipPlacement(
  r: Pick<DOMRect, "top" | "right" | "left" | "bottom">,
  w: number,
  h: number,
  width: number,
  height: number,
) {
  const above = r.top - 6 - h;
  const below = r.bottom + 6;
  const preferAbove = above >= 8 || (below + h > height - 8 && r.top >= height - r.bottom);
  return {
    left: Math.max(8, Math.min(width - w - 8, (r.left + r.right - w) / 2)),
    top: Math.max(8, Math.min(height - h - 8, preferAbove ? above : below)),
  };
}

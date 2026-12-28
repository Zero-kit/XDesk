export type VideoFrame = Pick<DOMRect, "left" | "top" | "width" | "height">;

// getBoundingClientRect includes the CSS rotation, pan and zoom. Trim object-contain bars.
export function visibleFrame(box: VideoFrame, width: number, height: number, rotation: number): VideoFrame | undefined {
  if (!(box.width > 0 && box.height > 0 && width > 0 && height > 0)) return;
  if (rotation === 90 || rotation === 270) [width, height] = [height, width];
  const scale = Math.min(box.width / width, box.height / height);
  width *= scale;
  height *= scale;
  return { left: box.left + (box.width - width) / 2, top: box.top + (box.height - height) / 2, width, height };
}

function validCoordinate(value: unknown): value is number {
  return typeof value === "number" && Number.isInteger(value) && value >= 0 && value <= 65535;
}

// The host sends display-space coordinates, also used by absolute pointer input.
export function unlockPoint(frame: VideoFrame | undefined, x: unknown, y: unknown) {
  if (!frame || !validCoordinate(x) || !validCoordinate(y)) return;
  return {
    x: frame.left + (x / 65535) * Math.max(0, frame.width - 1),
    y: frame.top + (y / 65535) * Math.max(0, frame.height - 1),
  };
}

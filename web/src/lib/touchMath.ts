export type TouchControlMode = "trackpad" | "direct";

export interface ViewportTransform {
  scale: number;
  tx: number;
  ty: number;
}

export const MIN_VIEWPORT_SCALE = 1;
export const MAX_VIEWPORT_SCALE = 4;

export const IDENTITY_VIEWPORT: ViewportTransform = { scale: 1, tx: 0, ty: 0 };

/**
 * Non-linear pointer acceleration curve for mobile trackpad mode.
 * Slow movements stay fine-grained (~0.55x) for tiny desktop targets;
 * fast flicks accelerate smoothly up to ~2.8x to cross 2K/4K screens in one swipe.
 */
export function applyTrackpadAcceleration(
  dx: number,
  dy: number,
  dtMs: number,
  sensitivity = 1,
): { dx: number; dy: number } {
  const dist = Math.hypot(dx, dy);
  if (dist === 0) return { dx: 0, dy: 0 };
  const clampedDt = Math.min(60, Math.max(4, dtMs));
  const speed = dist / clampedDt; // px per ms

  let gain: number;
  if (speed <= 0.25) {
    gain = 0.55 + (speed / 0.25) * 0.35; // 0.55 -> 0.90
  } else if (speed <= 1.2) {
    gain = 0.9 + ((speed - 0.25) / 0.95) * 1.05; // 0.90 -> 1.95
  } else {
    gain = Math.min(2.85, 1.95 + (speed - 1.2) * 0.65); // 1.95 -> 2.85
  }

  const factor = gain * sensitivity;
  return { dx: dx * factor, dy: dy * factor };
}

/**
 * Clamp viewport scale and translation so the zoomed stage never reveals out-of-bounds black margins.
 */
export function clampViewport(
  scale: number,
  tx: number,
  ty: number,
  stageW: number,
  stageH: number,
): ViewportTransform {
  const s = Math.min(MAX_VIEWPORT_SCALE, Math.max(MIN_VIEWPORT_SCALE, scale));
  if (s <= 1.001 || stageW <= 0 || stageH <= 0) {
    return { scale: 1, tx: 0, ty: 0 };
  }
  const minTx = stageW * (1 - s);
  const minTy = stageH * (1 - s);
  return {
    scale: s,
    tx: Math.min(0, Math.max(minTx, tx)),
    ty: Math.min(0, Math.max(minTy, ty)),
  };
}

/**
 * Zoom around a focal point (in stage-local pixels) and optionally apply an extra pan delta.
 */
export function zoomAroundPoint(
  current: ViewportTransform,
  nextScale: number,
  focalX: number,
  focalY: number,
  panDx: number,
  panDy: number,
  stageW: number,
  stageH: number,
): ViewportTransform {
  const clampedScale = Math.min(MAX_VIEWPORT_SCALE, Math.max(MIN_VIEWPORT_SCALE, nextScale));
  if (clampedScale <= 1.001) {
    return { scale: 1, tx: 0, ty: 0 };
  }
  const contentX = (focalX - current.tx) / current.scale;
  const contentY = (focalY - current.ty) / current.scale;
  const nextTx = focalX - contentX * clampedScale + panDx;
  const nextTy = focalY - contentY * clampedScale + panDy;
  return clampViewport(clampedScale, nextTx, nextTy, stageW, stageH);
}

/**
 * Convert a screen point (stage-local px) back into unzoomed stage coordinates.
 */
export function invertViewportPoint(
  vp: ViewportTransform,
  localX: number,
  localY: number,
): { x: number; y: number } {
  if (vp.scale <= 1.001) return { x: localX, y: localY };
  return {
    x: (localX - vp.tx) / vp.scale,
    y: (localY - vp.ty) / vp.scale,
  };
}

/**
 * Auto-pan a zoomed viewport when the logical cursor approaches the visible edges (12% margin).
 */
export function computeAutoPan(
  vp: ViewportTransform,
  cursorStageX: number,
  cursorStageY: number,
  stageW: number,
  stageH: number,
): ViewportTransform {
  if (vp.scale <= 1.01 || stageW <= 0 || stageH <= 0) return vp;
  const screenX = cursorStageX * vp.scale + vp.tx;
  const screenY = cursorStageY * vp.scale + vp.ty;
  const marginX = stageW * 0.12;
  const marginY = stageH * 0.12;

  let nextTx = vp.tx;
  let nextTy = vp.ty;
  if (screenX < marginX) {
    nextTx += marginX - screenX;
  } else if (screenX > stageW - marginX) {
    nextTx -= screenX - (stageW - marginX);
  }
  if (screenY < marginY) {
    nextTy += marginY - screenY;
  } else if (screenY > stageH - marginY) {
    nextTy -= screenY - (stageH - marginY);
  }
  if (nextTx === vp.tx && nextTy === vp.ty) return vp;
  return clampViewport(vp.scale, nextTx, nextTy, stageW, stageH);
}

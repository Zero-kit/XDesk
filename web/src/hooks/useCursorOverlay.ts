import { useCallback, useRef, useState, type RefObject } from "react";
import type { CursorSprite } from "../lib/cursorImages";
import type { VideoFrame } from "../lib/videoPointer";
import { useIsomorphicLayoutEffect } from "./useIsomorphicLayoutEffect";

export interface StageCursor {
  element: RefObject<HTMLDivElement>;
  reposition: () => void;
  visible: boolean;
  dragging: boolean;
  sprite?: CursorSprite;
  remote?: boolean;
}

// The remote coordinates use the same display space as absolute input. The
// stage already applies pan and zoom. Only counter-scale the pointer itself.
export function useCursorOverlay(
  getStageRect: () => VideoFrame | undefined,
  getFrame: () => VideoFrame | undefined,
  scale: number,
  enabled: boolean,
) {
  const [active, setActive] = useState(false);
  const element = useRef<HTMLDivElement>(null);
  const point = useRef({ visible: false, x: 0, y: 0 });
  const reposition = useCallback(() => {
    const el = element.current;
    if (!el) return;
    const { visible, x, y } = point.current;
    const box = getStageRect();
    const frame = getFrame();
    el.hidden = !visible || !box || !frame;
    if (el.hidden || !box || !frame) return;
    const left = frame.left - box.left + x * Math.max(0, frame.width - 1);
    const top = frame.top - box.top + y * Math.max(0, frame.height - 1);
    el.style.transform = `translate3d(${left}px, ${top}px, 0) scale(${1 / scale})`;
  }, [getStageRect, getFrame, scale]);
  const confirm = useCallback((on: boolean) => {
    if (!on) point.current.visible = false;
    setActive(on);
  }, []);
  useIsomorphicLayoutEffect(() => {
    if (!enabled) confirm(false);
  }, [enabled, confirm]);

  // No React render or image decoding on cursor movement.
  const position = useCallback((visible: boolean, x?: number, y?: number) => {
    const p = point.current;
    if (visible && typeof x === "number" && x >= 0 && x <= 1 &&
        typeof y === "number" && y >= 0 && y <= 1) {
      p.x = x;
      p.y = y;
      p.visible = true;
    } else {
      p.visible = false;
    }
    reposition();
  }, [reposition]);
  return { confirm, position, element, reposition, active };
}

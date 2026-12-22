import { useEffect, useLayoutEffect, type RefObject } from "react";
import { menuPlacement } from "../lib/menuPlacement";

const useIsomorphicLayoutEffect = typeof window !== "undefined" ? useLayoutEffect : useEffect;

export function useMenuPlacement(
  open: boolean,
  anchor: RefObject<HTMLElement>,
  menu: RefObject<HTMLElement>,
) {
  useIsomorphicLayoutEffect(() => {
    const button = anchor.current,
      panel = menu.current;
    if (!open || !button || !panel) return;
    const place = () => {
      const r = button.getBoundingClientRect();
      const pos = menuPlacement(
        r,
        panel.offsetWidth,
        panel.scrollHeight + 2,
        innerWidth,
        innerHeight,
      );
      Object.assign(panel.style, {
        top: pos.top + "px",
        left: pos.left + "px",
        maxHeight: pos.maxHeight + "px",
        maxWidth: "calc(100vw - 16px)",
        overflowY: "auto",
      });
    };
    place();
    const observer = new ResizeObserver(place);
    observer.observe(button);
    observer.observe(panel);
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      observer.disconnect();
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, [open, anchor, menu]);
}

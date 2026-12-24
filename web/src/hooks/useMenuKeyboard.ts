import { useEffect, useRef, type RefObject } from "react";

export function useMenuKeyboard(
  open: boolean,
  panel: RefObject<HTMLDivElement>,
  trigger: RefObject<HTMLButtonElement>,
  onClose: () => void,
) {
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  useEffect(() => {
    const menu = panel.current;
    if (!open || !menu) return;

    const items = () => Array.from(menu.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not([disabled])'));
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape" || event.key === "Tab") {
        trigger.current?.focus({ preventScroll: true });
        if (event.key === "Escape") {
          event.stopPropagation();
          event.preventDefault();
        }
        closeRef.current();
        return;
      }
      if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
      const options = items();
      if (!options.length) return;
      const current = options.findIndex(item => item === document.activeElement);
      const last = options.length - 1;
      const next = event.key === "Home" ? 0
        : event.key === "End" ? last
        : event.key === "ArrowDown" ? (current + 1) % options.length
        : current <= 0 ? last : current - 1;
      event.preventDefault();
      event.stopPropagation();
      options[next].focus();
    };
    items()[0]?.focus({ preventScroll: true });
    menu.addEventListener("keydown", onKeyDown);
    return () => menu.removeEventListener("keydown", onKeyDown);
  }, [open, panel, trigger]);
}

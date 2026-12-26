import { forwardRef, useCallback, useEffect, useImperativeHandle, useLayoutEffect, useRef, useState } from "react";
import * as Tooltip from "@radix-ui/react-tooltip";

function trigger(node: EventTarget | null) {
  return node instanceof Element ? node.closest<HTMLElement>("[data-tip]") : null;
}

function needsTip(el: HTMLElement) {
  if (el.dataset.tipTruncate === "lines") return el.scrollHeight > el.clientHeight;
  if (el.hasAttribute("data-tip-truncate")) return el.scrollWidth > el.clientWidth;

  // Responsive buttons can already show both the action and its shortcut.
  if (el.dataset.tipKbd) return !el.querySelector("kbd")?.getClientRects().length;
  return el.innerText?.trim() !== el.dataset.tip?.trim();
}

// Delegate discovery so a large list only mounts one Popper and one set of observers.
const ActiveTrigger = forwardRef<HTMLElement, { target: HTMLElement; "aria-describedby"?: string }>(
  function ActiveTrigger({ target, "aria-describedby": id }, ref) {
    useImperativeHandle(ref, () => target, [target]);
    useLayoutEffect(() => {
      if (!id) return;
      target.setAttribute("aria-describedby", [target.getAttribute("aria-describedby"), id].filter(Boolean).join(" "));
      return () => {
        const ids = target.getAttribute("aria-describedby")?.split(/\s+/).filter(v => v && v !== id);
        if (ids?.length) target.setAttribute("aria-describedby", ids.join(" "));
        else target.removeAttribute("aria-describedby");
      };
    }, [target, id]);
    return null;
  },
);

type Hint = { el: HTMLElement; text: string; shortcut?: string };
export function GlobalTooltip() {
  const [hint, setHint] = useState<Hint>();
  const bubble = useRef<HTMLDivElement | null>(null);
  const dismiss = useRef<() => void>();
  const hold = useRef<(inside: boolean) => void>();

  useEffect(() => {
    let current: HTMLElement | null = null;
    let timer: number | undefined;
    let lastClosed = -Infinity;
    let pointerFocus = false;
    let visible = false;

    function hide() {
      window.clearTimeout(timer);
      mutations.disconnect();
      sizes.disconnect();
      if (visible) {
        lastClosed = performance.now();
        visible = false;
        setHint(undefined);
      }
      current = null;
    }

    function update() {
      const el = current;
      if (!el?.isConnected || !el.dataset.tip?.trim() || !el.getClientRects().length || !needsTip(el)) {
        hide();
        return;
      }
      if (!visible) {
        visible = true;
        sizes.observe(el);
        mutations.observe(el, {
          attributes: true, attributeFilter: ["data-tip", "data-tip-kbd", "data-tip-truncate"],
          childList: true, subtree: true, characterData: true,
        });
      }
      const { tip: text, tipKbd: shortcut } = el.dataset;
      if (text) setHint(old => old?.el === el && old.text === text && old.shortcut === shortcut
        ? old : { el, text, shortcut });
    }

    const mutations = new MutationObserver(update);
    const sizes = new ResizeObserver(update);
    function show(el: HTMLElement | null, immediate = false) {
      if (!el || (current === el && (!immediate || visible))) return;
      hide();
      current = el;
      if (immediate || performance.now() - lastClosed <= 300) update();
      else timer = window.setTimeout(update, 250);
    }
    dismiss.current = hide;
    hold.current = inside => {
      window.clearTimeout(timer);
      if (!inside) timer = window.setTimeout(hide, 180);
    };

    const events = new AbortController();
    const options = { capture: true, signal: events.signal };
    document.addEventListener("pointerover", e => {
      if (e.pointerType === "touch") return;
      const el = trigger(e.target);
      if (el && current === el && visible) window.clearTimeout(timer);
      if (el !== trigger(e.relatedTarget)) show(el);
    }, options);
    document.addEventListener("pointerout", e => {
      if (e.pointerType === "touch" || !current || trigger(e.target) !== current || trigger(e.relatedTarget) === current) return;
      if (bubble.current?.style.pointerEvents === "auto") hold.current?.(false);
      else hide();
    }, options);
    document.addEventListener("focusin", e => {
      if (!pointerFocus) show(trigger(e.target), true);
    }, options);
    document.addEventListener("focusout", e => {
      if (current && trigger(e.target) === current) hide();
    }, options);
    document.addEventListener("pointerdown", e => {
      if (bubble.current?.contains(e.target as Node)) return;
      pointerFocus = true;
      hide();
    }, options);
    document.addEventListener("keydown", e => {
      pointerFocus = false;
      if (e.key === "Escape") hide();
      const box = bubble.current;
      if (box?.style.pointerEvents === "auto" && current === document.activeElement && (e.key === "PageDown" || e.key === "PageUp")) {
        e.preventDefault();
        box.scrollTop += (e.key === "PageDown" ? 1 : -1) * (box.clientHeight - 16);
      }
    }, options);
    document.addEventListener("fullscreenchange", hide, options);
    document.addEventListener("scroll", e => {
      if (e.target !== bubble.current) hide();
    }, options);
    window.addEventListener("blur", hide, options);
    window.addEventListener("resize", hide, options);
    return () => {
      events.abort();
      hide();
    };
  }, []);

  const observer = useRef<ResizeObserver>();
  const attachBubble = useCallback((box: HTMLDivElement | null) => {
    observer.current?.disconnect();
    bubble.current = box;
    if (box) {
      const measure = () => { box.style.pointerEvents = box.scrollHeight > box.clientHeight ? "auto" : "none"; };
      observer.current = new ResizeObserver(measure);
      observer.current.observe(box);
      measure();
    }
  }, []);

  if (!hint) return null;
  return (
    <Tooltip.Provider disableHoverableContent>
      <Tooltip.Root open onOpenChange={open => { if (!open) dismiss.current?.(); }}>
        <Tooltip.Trigger asChild><ActiveTrigger target={hint.el} /></Tooltip.Trigger>
        <Tooltip.Portal container={document.fullscreenElement ?? document.body}>
          <Tooltip.Content
            ref={attachBubble}
            side="top" sideOffset={6} collisionPadding={8}
            onPointerEnter={() => hold.current?.(true)}
            onPointerLeave={() => hold.current?.(false)}
            className="pointer-events-none z-[120] w-max max-h-[var(--radix-tooltip-content-available-height)] overflow-x-hidden overflow-y-auto overscroll-contain rounded-md border border-hud-border bg-hud-surface px-2.5 py-1.5 text-[11px] leading-snug text-hud-text shadow-md motion-safe:animate-[tip-in_120ms_ease-out]"
            style={{ maxWidth: `min(${hint.text.length > 240 ? 520 : 260}px, 100vw - 16px)` }}
          >
            <div className="flex flex-wrap items-center gap-2 [overflow-wrap:anywhere]">
              <span className="min-w-0 flex-[1_1_90px] whitespace-pre-wrap">{hint.text}</span>
              {hint.shortcut && <kbd className="shrink-0 max-w-full rounded border border-hud-border bg-dark-surface-subtle px-1 font-mono text-[10px]">{hint.shortcut}</kbd>}
            </div>
          </Tooltip.Content>
        </Tooltip.Portal>
      </Tooltip.Root>
    </Tooltip.Provider>
  );
}

import { useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { tooltipPlacement } from "../lib/menuPlacement";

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

export function GlobalTooltip() {
  const id = useId();
  const bubble = useRef<HTMLDivElement>(null);
  const label = useRef<HTMLSpanElement>(null);
  const shortcut = useRef<HTMLElement>(null);
  // A fullscreen stage is above every body-level stacking context.
  const [root, setRoot] = useState(() => document.fullscreenElement ?? document.body);

  useEffect(() => {
    const box = bubble.current!;
    const text = label.current!;
    const kbd = shortcut.current!;
    let current: HTMLElement | null = null;
    let timer: number | undefined;
    let lastClosed = -Infinity;
    let pointerFocus = false;
    let scrollable = false;

    function hide() {
      window.clearTimeout(timer);
      mutations.disconnect();
      sizes.disconnect();
      if (current && !box.hidden) {
        const ids = current.getAttribute("aria-describedby")?.split(/\s+/).filter(v => v && v !== id);
        if (ids?.length) current.setAttribute("aria-describedby", ids.join(" "));
        else current.removeAttribute("aria-describedby");
        lastClosed = performance.now();
        box.hidden = true;
      }
      current = null;
      scrollable = false;
    }

    function update() {
      const el = current;
      if (!el?.isConnected || !el.dataset.tip?.trim() || !el.getClientRects().length || !needsTip(el)) {
        hide();
        return;
      }
      const key = el.dataset.tipKbd || "";
      if (text.textContent !== el.dataset.tip) text.textContent = el.dataset.tip;
      if (kbd.textContent !== key) kbd.textContent = key;
      kbd.hidden = !key;
      if (box.hidden) {
        box.hidden = false;
        box.scrollTop = 0;
        el.setAttribute("aria-describedby", [el.getAttribute("aria-describedby"), id].filter(Boolean).join(" "));
        sizes.observe(el);
        sizes.observe(box);
        mutations.observe(el, {
          attributes: true, attributeFilter: ["data-tip", "data-tip-kbd", "data-tip-truncate"],
          childList: true, subtree: true, characterData: true,
        });
      }
      const rect = el.getBoundingClientRect();
      const { clientWidth: width, clientHeight: height } = document.documentElement;
      const room = Math.floor(Math.max(rect.top, height - rect.bottom) - 14);
      box.style.maxHeight = Math.min(height - 16, Math.max(60, room)) + "px";
      box.style.maxWidth = Math.min(260, width - 16) + "px";
      // Keep short hints compact. Give long paths more width before resorting to scrolling.
      if (box.scrollHeight > box.clientHeight && width > 276) {
        box.style.maxWidth = Math.min(520, width - 16) + "px";
      }
      scrollable = box.scrollHeight > box.clientHeight;
      box.style.pointerEvents = scrollable ? "auto" : "none";
      const { left, top } = tooltipPlacement(rect, box.offsetWidth, box.offsetHeight, width, height);
      box.style.left = left + "px";
      box.style.top = top + "px";
    }

    const mutations = new MutationObserver(update);
    const sizes = new ResizeObserver(update);
    function show(el: HTMLElement | null, immediate = false) {
      if (!el || (current === el && (!immediate || !box.hidden))) return;
      hide();
      current = el;
      if (immediate || performance.now() - lastClosed <= 300) update();
      else timer = window.setTimeout(update, 250);
    }

    const events = new AbortController();
    const options = { capture: true, signal: events.signal };
    // Allow crossing the gap only when the tooltip itself needs scrolling.
    box.addEventListener("pointerenter", () => window.clearTimeout(timer), { signal: events.signal });
    box.addEventListener("pointerleave", () => {
      if (scrollable) timer = window.setTimeout(hide, 180);
    }, { signal: events.signal });
    document.addEventListener("pointerover", e => {
      if (e.pointerType === "touch") return;
      const el = trigger(e.target);
      if (el && current === el && !box.hidden) window.clearTimeout(timer);
      if (el !== trigger(e.relatedTarget)) show(el);
    }, options);
    document.addEventListener("pointerout", e => {
      if (e.pointerType === "touch" || !current || trigger(e.target) !== current || trigger(e.relatedTarget) === current) return;
      if (scrollable && !box.hidden) timer = window.setTimeout(hide, 180);
      else hide();
    }, options);
    document.addEventListener("focusin", e => {
      if (!pointerFocus) show(trigger(e.target), true);
    }, options);
    document.addEventListener("focusout", e => {
      if (current && trigger(e.target) === current) hide();
    }, options);
    document.addEventListener("pointerdown", e => {
      if (box.contains(e.target as Node)) return;
      pointerFocus = true;
      hide();
    }, options);
    document.addEventListener("keydown", e => {
      pointerFocus = false;
      if (e.key === "Escape") hide();
      if (scrollable && current === document.activeElement && (e.key === "PageDown" || e.key === "PageUp")) {
        e.preventDefault();
        box.scrollTop += (e.key === "PageDown" ? 1 : -1) * (box.clientHeight - 16);
      }
    }, options);
    document.addEventListener("fullscreenchange", () => {
      hide();
      setRoot(document.fullscreenElement ?? document.body);
    }, options);
    document.addEventListener("scroll", e => {
      if (e.target !== box) hide();
    }, options);
    window.addEventListener("blur", hide, options);
    window.addEventListener("resize", hide, options);
    return () => {
      events.abort();
      hide();
    };
  }, [id, root]);

  return createPortal(
    <div ref={bubble} id={id} role="tooltip" hidden
      className="pointer-events-none fixed left-0 top-0 z-[120] w-max overflow-x-hidden overflow-y-auto overscroll-contain rounded-md border border-transparent bg-zinc-900 px-2.5 py-1.5 text-[11px] leading-snug text-zinc-50 shadow-md dark:border-zinc-600 motion-safe:animate-[tip-in_120ms_ease-out]"
    >
      <div className="flex flex-wrap items-center gap-2 [overflow-wrap:anywhere]">
        <span ref={label} className="min-w-0 flex-[1_1_90px] whitespace-pre-wrap" />
        <kbd ref={shortcut} className="shrink-0 max-w-full rounded border border-zinc-600 bg-zinc-800 px-1 font-mono text-[10px] text-zinc-200" />
      </div>
    </div>,
    root,
  );
}

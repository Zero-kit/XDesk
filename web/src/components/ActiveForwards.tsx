import { useEffect, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { ArrowLeftRight, X } from "lucide-react";
import { tr } from "../i18n";
import type { Device } from "../lib/api";
import { forwardRequest, forwardTarget, forwardTargetHost, localForwardAddress } from "../lib/portForward";
import type { usePortForwardStatus } from "../hooks/usePortForwardStatus";
import { Button } from "./ui";
import { useIsomorphicLayoutEffect } from "../hooks/useIsomorphicLayoutEffect";

export function ActiveForwards({ devices, status }: { devices: Device[]; status: ReturnType<typeof usePortForwardStatus> }) {
  const { rules, error, refresh } = status;
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState("");
  const [failed, setFailed] = useState(false);
  const active = rules.filter(rule => rule.listening);
  const show = open && (active.length > 0 || Boolean(busy) || error != null);
  const [panel, setPanel] = useState<HTMLDivElement | null>(null);
  useIsomorphicLayoutEffect(() => {
    const toolbar = panel?.offsetParent;
    if (!panel || !(toolbar instanceof HTMLElement)) return;
    const resize = () => {
      const available = window.innerHeight - toolbar.getBoundingClientRect().bottom - 16;
      panel.style.setProperty("--forward-popup-space", `${Math.max(0, available)}px`);
    };
    resize();
    const observer = new ResizeObserver(resize);
    observer.observe(toolbar);
    window.addEventListener("resize", resize);
    return () => {
      observer.disconnect();
      window.removeEventListener("resize", resize);
    };
  }, [panel]);
  useEffect(() => {
    if (!active.length && !busy && error == null) setOpen(false);
  }, [active.length, busy, error]);
  if (!active.length && !open) return null;
  return (
    <Dialog.Root modal={false} open={show} onOpenChange={value => {
      setOpen(value);
      if (value) setFailed(false);
    }}>
      {active.length > 0 && <Dialog.Trigger asChild>
        <Button size="sm" variant="secondary" aria-label={`${tr("portForward")} · ${active.length}`}>
          <ArrowLeftRight className="size-3.5" aria-hidden />
          <span className="hidden sm:inline">{tr("portForward")} ·</span> {active.length}
        </Button>
      </Dialog.Trigger>}
      <Dialog.Content ref={setPanel} className="absolute right-3 top-full z-50 mt-2 flex max-h-[min(24rem,var(--forward-popup-space,60dvh))] w-[min(24rem,calc(100vw-1.5rem))] flex-col overflow-hidden rounded-xl border border-border bg-card p-3 text-card-foreground shadow-lg animate-modal-enter">
        <header className="flex shrink-0 items-center justify-between gap-2">
          <Dialog.Title className="section-title">{tr("portForward")}</Dialog.Title>
          <Dialog.Close asChild><Button variant="ghost" size="icon-xs" aria-label={tr("close")} data-tip={tr("close")}><X className="size-3.5" /></Button></Dialog.Close>
        </header>
        <Dialog.Description className="secondary-text shrink-0">{tr("forwardListeningCount", active.length)}</Dialog.Description>
        <ul className="mt-2 min-h-0 divide-y divide-border overflow-y-auto overscroll-contain">
          {active.map(rule => (
            <li key={rule.id} className="flex items-center justify-between gap-2 py-2">
              <div className="min-w-0 text-xs">
                <p className="truncate font-medium">{devices.find(device => device.id === rule.device_id)?.name ?? rule.device_id}</p>
                <p className="break-all font-mono text-muted-foreground">
                  {localForwardAddress(rule.local_port, rule.listen_all_ipv4)} → {forwardTarget(forwardTargetHost(rule.target_host), rule.target_port)}
                </p>
              </div>
              <Button size="xs" variant="secondary" disabled={Boolean(busy)} onClick={async () => {
                setBusy(rule.id);
                setFailed(false);
                try {
                  await forwardRequest({ action: "disable", id: rule.id });
                  if (active.length === 1) setOpen(false);
                  await refresh();
                } catch {
                  setFailed(true);
                } finally {
                  setBusy("");
                }
              }}>{tr("stopForwarding")}</Button>
            </li>
          ))}
        </ul>
        {(failed || error != null) && <p role="alert" className="mt-2 shrink-0 text-xs text-error-text">{tr(failed ? "stopForwardingFailed" : "forwardUnavailable")}</p>}
      </Dialog.Content>
    </Dialog.Root>
  );
}

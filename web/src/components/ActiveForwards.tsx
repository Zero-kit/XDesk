import { useEffect, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { ArrowLeftRight, X } from "lucide-react";
import { tr } from "../i18n";
import type { Device } from "../lib/api";
import { forwardRequest, forwardTarget, forwardTargetHost, localForwardAddress } from "../lib/portForward";
import type { usePortForwardStatus } from "../hooks/usePortForwardStatus";
import { Button } from "./ui";

export function ActiveForwards({ devices, status }: { devices: Device[]; status: ReturnType<typeof usePortForwardStatus> }) {
  const { rules, error, refresh } = status;
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState("");
  const [failed, setFailed] = useState(false);
  const active = rules.filter(rule => rule.listening);
  useEffect(() => {
    if (!active.length && !busy && error == null) setOpen(false);
  }, [active.length, busy, error]);
  if (!active.length && !open) return null;
  return (
    <Dialog.Root modal={false} open={open && (active.length > 0 || Boolean(busy) || Boolean(error))} onOpenChange={value => {
      setOpen(value);
      if (value) setFailed(false);
    }}>
      {active.length > 0 && <Dialog.Trigger asChild>
        <Button size="sm" variant="secondary" aria-label={`${tr("portForward")} · ${active.length}`}>
          <ArrowLeftRight className="size-3.5" aria-hidden />
          <span className="hidden sm:inline">{tr("portForward")} ·</span> {active.length}
        </Button>
      </Dialog.Trigger>}
      <Dialog.Portal>
        <Dialog.Content className="fixed right-3 top-16 z-50 w-[min(24rem,calc(100vw-1.5rem))] rounded-xl border border-light-border bg-light-surface p-3 text-light-on-surface shadow-lg animate-modal-enter dark:border-dark-border dark:bg-dark-surface dark:text-dark-on-surface">
          <header className="flex items-center justify-between gap-2">
            <Dialog.Title className="section-title">{tr("portForward")}</Dialog.Title>
            <Dialog.Close asChild><Button variant="ghost" size="xs" aria-label={tr("cancel")} data-tip={tr("cancel")}><X className="size-3.5" /></Button></Dialog.Close>
          </header>
          <Dialog.Description className="secondary-text">{tr("forwardListeningCount", active.length)}</Dialog.Description>
          <ul className="mt-2 max-h-[50vh] divide-y divide-light-border overflow-auto dark:divide-dark-border">
            {active.map(rule => (
              <li key={rule.id} className="flex items-center justify-between gap-2 py-2">
                <div className="min-w-0 text-xs">
                  <p className="truncate font-medium">{devices.find(device => device.id === rule.device_id)?.name ?? rule.device_id}</p>
                  <p className="break-all font-mono text-light-muted-text dark:text-dark-muted-text">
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
          {(failed || error != null) && <p role="alert" className="mt-2 text-xs text-error-text dark:text-hud-danger">{tr(failed ? "stopForwardingFailed" : "forwardUnavailable")}</p>}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

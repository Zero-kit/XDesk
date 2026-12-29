import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useState } from "react";
import { tr, type MessageKey } from "../../i18n/index.ts";
import { changePairing, controllerKey, localPairing } from "../../lib/pairing";
import { Button, Input } from "../ui";

export interface PairingTarget {
  device: { id: string; name: string };
  local?: boolean;
  resume?: () => void;
}

export function Pairing({device,local,resume,close}:PairingTarget & {close:()=>void}) {
  const [key,setKey] = useState("");
  const [paired,setPaired] = useState(false);
  const [busy,setBusy] = useState(false);
  const [error,setError] = useState<MessageKey>();
  useEffect(() => {
    if (local) return;
    let active = true;
    void controllerKey(device.id).then(() => { if (active) setPaired(true); }, () => { if (active) setPaired(false); });
    return () => { active = false; };
  },[device.id, local]);
  useEffect(() => {
    if (!local || !key) return;
    const hide = () => setKey("");
    const timer = window.setTimeout(hide,60000);
    document.addEventListener("visibilitychange",hide);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange",hide);
    };
  },[local,key]);

  const act = async (action:"show"|"rotate"|"import"|"forget") => {
    if (busy) return;
    setError(undefined);
    setBusy(true);
    try {
      if (action === "show" || action === "rotate") {
        setKey(await localPairing(device.id,action));
      } else {
        await changePairing(device.id, action === "import" ? key.trim() : null);
        setKey("");
        close();
        if (action === "import") resume?.();
      }
    } catch (e) {
      setError(String(e).includes("endpoint_stop_first") ? "pairStopFirst" : "pairFailed");
    } finally { setBusy(false); }
  };
  return <Dialog.Root open onOpenChange={open => { if (!open && !busy) close(); }}>
    <Dialog.Portal>
      <Dialog.Overlay className="fixed inset-0 z-[100] bg-black/45"/>
      <Dialog.Content className="fixed left-1/2 top-1/2 z-[101] max-h-[90dvh] w-[min(26rem,92vw)] -translate-x-1/2 -translate-y-1/2 space-y-3 overflow-auto rounded-xl border border-border bg-card p-5 text-card-foreground shadow-xl">
        <Dialog.Title className="break-words text-sm font-semibold">{tr(local ? "pairHost" : "pairDevice")} · {device.name}</Dialog.Title>
        <Dialog.Description className="text-xs leading-relaxed text-muted-foreground">
          {tr(local ? "pairHostHint" : paired ? "pairReplace" : "pairHint")}
        </Dialog.Description>
        <p className="select-text break-all font-mono text-xs">{device.id}</p>
        {local ? key && <output className="block select-all break-all rounded-md bg-muted p-3 font-mono text-sm">{key}</output> :
          <Input type="password" autoComplete="new-password" aria-label={tr("pairKey")} placeholder={tr("pairKey")}
            value={key} maxLength={64} onChange={e => setKey(e.target.value)} spellCheck={false} />}
        {error && <p role="alert" className="error-text text-xs">{tr(error)}</p>}
        <div className="flex flex-wrap justify-end gap-2">
          <Button size="xs" disabled={busy} variant="ghost" onClick={close}>{tr("close")}</Button>
          {local ? <>
            <Button size="xs" variant="secondary" disabled={busy} onClick={() => void act("rotate")}>{tr("pairRotate")}</Button>
            <Button size="xs" disabled={busy} onClick={() => key ? setKey("") : void act("show")}>{tr(key ? "hide" : "pairReveal")}</Button>
          </> : <>
            {paired && <Button size="xs" variant="secondary" disabled={busy} onClick={() => void act("forget")}>{tr("pairForget")}</Button>}
            <Button size="xs" disabled={busy || !key.trim()} onClick={() => void act("import")}>{tr("pairImport")}</Button>
          </>}
        </div>
      </Dialog.Content>
    </Dialog.Portal>
  </Dialog.Root>;
}

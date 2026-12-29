import { parseInvitation } from "../../lib/endpointKey.ts";
import { localPairing } from "../../lib/pairing";
import { useEffect, useState } from "react";
import { tr } from "../../i18n/index.ts";
import { assistanceInvite, type Device } from "../../lib/api";
import { Button, Input } from "../ui";

export function Assistance({ local, onAssist }: { local?: Device; onAssist: (code: string) => void }) {
  const [issued, setIssued] = useState("");
  const [entered, setEntered] = useState("");
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const available = local?.online && local.allow_remote_control;
  const secure = Boolean(globalThis.crypto?.subtle);
  const code = entered.trim();

  useEffect(() => {
    if (!issued) return;
    const timer = window.setTimeout(() => setIssued(""), 300_000);
    return () => window.clearTimeout(timer);
  }, [issued]);
  useEffect(() => { setIssued(""); }, [local?.id, available]);

  async function change(revoke: boolean) {
    if (!local || busy) return;
    setBusy(true);
    setFailed(false);
    try {
      setIssued("");
      const localSecret = revoke ? "" : await localPairing(local.id, "invite");
      const result = await assistanceInvite(local.id, revoke);
      if (!revoke) setIssued(result.code + "." + localSecret);
    } catch {
      setFailed(true);
    } finally {
      setBusy(false);
    }
  }

  return (
    <details className="rounded-lg border border-border bg-card px-3 py-2 text-xs">
      <summary className="cursor-pointer font-medium">{tr("assistance")}</summary>
      <p className="secondary-text mt-2">{tr("assistHint")}</p>
      {available && (
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <Button size="xs" disabled={busy} onClick={() => void change(false)}>{tr("assistIssue")}</Button>
          <Button size="xs" variant="secondary" disabled={busy} onClick={() => void change(true)}>{tr("assistStop")}</Button>
          {issued && <output className="select-all break-all font-mono tracking-wide">{issued}</output>}
          {failed && <span role="alert" className="text-error-text">{tr("assistFailed")}</span>}
        </div>
      )}
      {secure ? (
        <form className="mt-3 flex flex-wrap items-center gap-2" onSubmit={event => {
          event.preventDefault();
          if (parseInvitation(code)) onAssist(code);
        }}>
          <Input aria-label={tr("assistCode")} placeholder={tr("assistCode")} autoComplete="off"
            spellCheck={false} maxLength={136} value={entered} onChange={e => setEntered(e.target.value)}
            className="min-w-0 max-w-xs font-mono" />
          <Button size="xs" type="submit" disabled={!parseInvitation(code)}>{tr("assistJoin")}</Button>
        </form>
      ) : <p className="mt-3" role="alert">{tr("assistSecure")}</p>}
    </details>
  );
}

import { useEffect, useRef, useState } from "react";
import { LockOpen, Server, ShieldQuestion } from "lucide-react";
import { tr } from "../../i18n";
import { invokeTauriStrict } from "../../lib/platform";
import { Digest } from "../Digest";
import { Button } from "../ui";

type Proposal = NonNullable<Window["__XDESK_SERVER_APPROVAL__"]>;

// Only mounted in a native child. The proposal never comes from a URL,
// localStorage, a window event or the form being edited in the main window.
export function ServerApproval({ proposal }: { proposal: Proposal }) {
  const { server, fingerprint } = proposal;
  const cancel = useRef<HTMLButtonElement>(null);
  const [failed, setFailed] = useState(false);
  const [pending, setPending] = useState(false);
  const [ready, setReady] = useState(false);
  const valid = fingerprint === null || /^[0-9a-f]{64}$/i.test(fingerprint);
  const cleartext = server.startsWith("http:");
  const Icon = fingerprint ? ShieldQuestion : cleartext ? LockOpen : Server;
  useEffect(() => {
    cancel.current?.focus();
    // Don't carry a key press or a double click over from the address form.
    const timer = window.setTimeout(() => setReady(true), 350);
    return () => window.clearTimeout(timer);
  }, []);
  const answer = async (approve: boolean) => {
    if (pending || (approve && (!valid || failed || !ready))) return;
    setPending(true);
    try {
      await invokeTauriStrict("answer_server_approval", { approve });
    } catch {
      setFailed(true);
      setPending(false);
    }
  };
  return (
    <main role="alertdialog" aria-labelledby="approval-title" aria-describedby="approval-description"
      className="flex h-dvh flex-col bg-card text-card-foreground"
      onKeyDown={e => {
        if (e.key === "Escape") void answer(false);
        if (e.repeat && e.key === "Enter") e.preventDefault();
      }}>
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto px-5 py-4">
        <h1 id="approval-title" className="section-title flex items-center gap-2">
          <Icon aria-hidden className="size-4 shrink-0 text-warning-text" />
          {tr(fingerprint ? "certificateApprovalTitle" : "serverApprovalTitle")}
        </h1>
        <p id="approval-description" className="text-[13px] leading-relaxed text-muted-foreground">
          {tr(fingerprint ? "certificateApprovalBody" : "serverApprovalBody")}
        </p>
        <div className="space-y-2">
          <div dir="ltr" className="select-text rounded-md bg-muted px-2.5 py-2 font-mono text-xs [overflow-wrap:anywhere]">{server}</div>
          {cleartext && <p className="text-xs leading-relaxed text-warning-text">{tr("serverCleartext")}</p>}
          {fingerprint && valid && <Digest value={fingerprint} label={tr("certificateFingerprint")} />}
        </div>
        {(!valid || failed) && <p role="alert" className="text-xs text-error-text">{tr("serverApprovalFailed")}</p>}
      </div>
      <footer className="flex shrink-0 flex-wrap justify-end gap-2 border-t border-border px-5 py-3">
        <Button ref={cancel} disabled={pending} onClick={() => void answer(false)}>{tr("cancel")}</Button>
        <Button variant="primary" disabled={!ready || !valid || pending || failed}
          onClick={event => { if (event.isTrusted) void answer(true); }}>
          {tr(fingerprint ? "certificateApprovalAction" : "serverApprovalAction")}
        </Button>
      </footer>
    </main>
  );
}

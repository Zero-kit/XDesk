import { useState } from "react";
import { tr } from "../../i18n";
import { factorRequest } from "../../lib/api";
import { Button, Input } from "../ui";

export function SecondFactor() {
  const [step, setStep] = useState<"closed" | "begin" | "enable" | "disable" | "saved">("closed");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [setup, setSetup] = useState({ secret: "", ticket: "" });
  const [codes, setCodes] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  function clear() {
    setPassword(""); setCode(""); setSetup({ secret: "", ticket: "" });
    setCodes([]); setError(""); setStep("closed");
  }
  async function submit() {
    if (busy) return;
    setError(""); setBusy(true);
    try {
      const result = await factorRequest(step === "closed" ? undefined :
        { action: step, password, code: code.trim(), ticket: setup.ticket });
      if (step === "closed") setStep(result.enabled ? "disable" : "begin");
      else if (step === "begin" && result.secret && result.ticket) {
        setSetup({ secret: result.secret, ticket: result.ticket });
        setStep("enable");
      } else if (step === "disable" || (step === "enable" && result.codes?.length)) {
        clear(); setCodes(result.codes ?? []); setStep("saved");
      } else setError(tr("serverUnexpectedResponse"));
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("requestFailed"));
    } finally { setBusy(false); }
  }
  return <section className="border-t pt-3 grid gap-3">
    {step === "closed" ? <Button variant="secondary" disabled={busy} onClick={submit}>{tr("factorManage")}</Button> :
      step === "saved" ? <>
        <p role="status">{tr(codes.length ? "factorRecovery" : "factorDisabled")}</p>
        {codes.length > 0 && <pre className="select-text text-xs whitespace-pre-wrap break-all">{codes.join("\n")}</pre>}
        <Button onClick={clear}>{tr("factorDone")}</Button>
      </> :
      <form className="grid gap-3" onSubmit={e => { e.preventDefault(); void submit(); }}>
        <p className="text-sm">{tr(step === "disable" ? "factorDisableHelp" : "factorHelp")}</p>
        {step === "enable" && <code className="break-all select-text">{setup.secret}</code>}
        <label>{tr("currentPassword")}<Input type="password" autoComplete="current-password" required value={password} onChange={e => setPassword(e.target.value)} /></label>
        {step !== "begin" && <label>{tr(step === "enable" ? "factorConfirm" : "factorCode")}<Input required autoComplete="one-time-code" value={code} onChange={e => setCode(e.target.value)} /></label>}
        <div className="flex gap-2">
          <Button type="submit" disabled={busy}>{tr(step === "begin" ? "factorBegin" : step === "enable" ? "factorEnable" : "factorDisable")}</Button>
          <Button type="button" variant="secondary" disabled={busy} onClick={clear}>{tr("cancel")}</Button>
        </div>
      </form>}
    {error && <p role="alert" className="text-error-text text-sm">{error}</p>}
  </section>;
}

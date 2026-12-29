import { tr } from "../../i18n/index.ts";
import { useEffect, useRef, useState } from "react";
import { Button, InlineFeedback, SettingRow, Switch } from "../ui";
import { isTauriRuntime, invokeTauriStrict } from "../../lib/platform";
import { useSubmitLock } from "../../hooks/useSubmitLock";

export function AutoStartRow({ enabled, onChange }: { enabled: boolean; onChange: (next: boolean) => Promise<boolean> | void }) {
  const [failed, setFailed] = useState(false);
  const acted = useRef(false);
  const action = useSubmitLock();

  useEffect(() => {
    if (!isTauriRuntime()) return;
    let active = true;
    void invokeTauriStrict("sync_auto_start", { retry: false })
      .catch(() => { if (active && !acted.current) setFailed(true); });
    return () => { active = false; };
  }, []);

  const retry = () => action.run(async signal => {
    acted.current = true;
    try {
      await invokeTauriStrict("sync_auto_start", { retry: true });
      if (!signal.aborted) setFailed(false);
    } catch {
      if (!signal.aborted) setFailed(true);
    }
  });
  const change = (next: boolean) => action.run(async signal => {
    acted.current = true;
    try {
      const saved = await onChange(next);
      if (!signal.aborted && saved !== false) setFailed(false);
    } catch {
      if (!signal.aborted) setFailed(true);
    }
  });
  return <SettingRow
    title={tr("startInBackgroundAtLogin")}
    description={failed ? <InlineFeedback tone="error">{tr("autoStartFailed")}</InlineFeedback> : tr("loginStartupHelp")}
    control={<div className="flex items-center gap-2">
      {failed && <Button size="xs" variant="secondary" disabled={action.pending}
        onClick={() => void retry()}>{tr(action.pending ? "checking" : "retry")}</Button>}
      <Switch checked={enabled} disabled={action.pending} onChange={next => void change(next)} label={tr("startInBackgroundAtLogin")} />
    </div>}
  />;
}

import { tr } from "../../i18n/index.ts";
import { useEffect, useState } from "react";
import { Button, InlineFeedback, SettingRow, Switch } from "../ui";
import { isTauriRuntime, invokeTauriStrict } from "../../lib/platform";

export function AutoStartRow({ enabled, onChange }: { enabled: boolean; onChange: (next: boolean) => void }) {
  const [failed, setFailed] = useState(false);
  const [checking, setChecking] = useState(false);

  useEffect(() => {
    if (!isTauriRuntime()) return;
    let active = true;
    void invokeTauriStrict("sync_auto_start", { retry: false })
      .then(() => { if (active) setFailed(false); })
      .catch(() => { if (active) setFailed(true); });
    return () => { active = false; };
  }, [enabled]);

  const retry = async () => {
    setChecking(true);
    try {
      await invokeTauriStrict("sync_auto_start", { retry: true });
      setFailed(false);
    } catch {
      setFailed(true);
    } finally {
      setChecking(false);
    }
  };
  return <SettingRow
    title={tr("startInBackgroundAtLogin")}
    description={failed ? <InlineFeedback tone="error">{tr("autoStartFailed")}</InlineFeedback> : tr("loginStartupHelp")}
    control={<div className="flex items-center gap-2">
      {failed && <Button size="xs" variant="secondary" disabled={checking}
        onClick={() => void retry()}>{tr(checking ? "checking" : "retry")}</Button>}
      <Switch checked={enabled} disabled={checking} onChange={onChange} label={tr("startInBackgroundAtLogin")} />
    </div>}
  />;
}

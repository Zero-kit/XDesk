import { tr } from "../../i18n/index.ts";
import { useEffect, useState } from "react";
import { Button, ConfirmDialog, InlineFeedback, SettingRow } from "../ui";
import { invokeTauri, invokeTauriStrict } from "../../lib/platform";
import { useSubmitLock } from "../../hooks/useSubmitLock";

type DriverStatus = "ready" | "other" | "missing";
type DriverState = DriverStatus | "checking" | "unknown";
type DriverError = "driverFailed" | "driverRemoveFailed" | "driverInUse" | "driverUnmanaged";
type DriverResult = { driver: DriverState; removable: boolean; error?: DriverError };
type DriverAction = "install" | "remove";

// Keep only the in-flight operation across page changes. Windows owns the installed state.
let driverOperation: { action: DriverAction; result: Promise<DriverResult> } | undefined;

async function queryDriver(): Promise<DriverResult> {
  const [driver, removable] = await Promise.all([
    invokeTauri<DriverStatus>("virtual_driver_status"),
    invokeTauri<boolean>("can_remove_virtual_driver"),
  ]);
  return { driver: driver ?? "unknown", removable: Boolean(removable) };
}

async function changeDriver(action: DriverAction): Promise<DriverResult> {
  let error: DriverError | undefined;
  try {
    await invokeTauriStrict(action === "install" ? "install_virtual_driver" : "remove_virtual_driver");
  } catch (err) {
    error = action === "install" ? "driverFailed"
      : err === "driver_in_use" ? "driverInUse"
      : err === "driver_unmanaged" ? "driverUnmanaged" : "driverRemoveFailed";
  }
  const status = await queryDriver();
  if (action === "install" && status.driver !== "ready") error = "driverFailed";
  return { ...status, error };
}

export function WindowsDriverRow({ running }: { running: boolean }) {
  const [{ driver, removable, error }, setStatus] = useState<DriverResult>({ driver: "checking", removable: false });
  const [busy, setBusy] = useState<DriverAction | undefined>(driverOperation?.action);
  const [confirmRemove, setConfirmRemove] = useState(false);
  const operation = useSubmitLock();
  useEffect(() => {
    let active = true;
    void (driverOperation?.result ?? queryDriver()).then(next => {
      if (active) {
        setStatus(next);
        setBusy(undefined);
      }
    });
    return () => { active = false; };
  }, []);

  const run = (action: DriverAction) => operation.run(async signal => {
    driverOperation ??= {
      action,
      result: changeDriver(action).finally(() => { driverOperation = undefined; }),
    };
    setBusy(driverOperation.action);
    const next = await driverOperation.result;
    if (!signal.aborted) {
      setStatus(next);
      setBusy(undefined);
    }
  });
  const descriptions = {
    checking: "checking",
    ready: running ? "driverStagedRunning" : "driverStaged",
    other: "driverOther", missing: "driverPrompt",
  } as const;
  return <>
    <SettingRow title="VirtualDrivers VDD 26.12.3"
      wideControl
      description={error || driver === "unknown"
        ? <InlineFeedback tone="error">{tr(error ?? "driverUnknown")}</InlineFeedback>
        : tr(descriptions[driver])}
      control={<div className="flex flex-wrap justify-end gap-2">
        {driver === "unknown" && <Button disabled={!!busy} onClick={() => void operation.run(async signal => {
          setStatus({ driver: "checking", removable: false });
          const next = await queryDriver();
          if (!signal.aborted) setStatus(next);
        })}>{tr("retry")}</Button>}
        <Button variant="primary" disabled={!!busy || driver === "checking" || driver === "ready"} onClick={() => void run("install")}>
          {tr(driver === "checking" ? "checking" : busy === "install" ? "installing" : driver === "ready" ? "driverInstalled" : "installDriver")}
        </Button>
        {removable && driver !== "missing" && <Button variant="danger" disabled={!!busy}
          onClick={() => setConfirmRemove(true)}>
          {tr(busy === "remove" ? "working" : "removeVirtualDriver")}
        </Button>}
      </div>}
    />
    <ConfirmDialog open={confirmRemove} title={tr("removeVirtualDriver")}
      description={tr("confirmRemoveVirtualDriver")} confirmLabel={tr("removeVirtualDriver")} danger
      onCancel={() => setConfirmRemove(false)}
      onConfirm={() => { setConfirmRemove(false); void run("remove"); }}
    />
  </>;
}

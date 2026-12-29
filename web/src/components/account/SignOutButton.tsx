import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useState, type ComponentProps } from "react";
import { tr } from "../../i18n";
import { fetchDevices } from "../../lib/api";
import { getClientMode, invokeTauri, localPlatform } from "../../lib/platform";
import type { LocalHostConfig } from "../../lib/prefs";
import { DeviceDialogContent } from "../devices/DeviceDialog";
import { Button } from "../ui";

export interface SignOutHost {
  scope: string;
  deviceId: string;
  windowsService?: boolean;
  onManage: () => void;
}

// Check saved consent and the server switch, not the running process or
// presence. A stopped worker can still have valid unattended access.
function accessLabel(scope?: string, saved?: LocalHostConfig | null, allowed?: boolean) {
  if (typeof saved?.allow_remote_control !== "boolean") return "signOutAccessUnknown";
  if (saved.allow_remote_control) {
    if (!saved.account_access_scope) return "signOutAccessUnknown";
    if (saved.account_access_scope !== scope) return "signOutPreviousHost";
    if (allowed === false) return "signOutServerDisabled";
    return allowed === true ? "signOutAccessRetained" : "signOutLocalRetained";
  }
  if (!scope) return "signOutNoRole";
  return allowed === false ? "signOutAccessOff" : "signOutAccessUnknown";
}

function DesktopSignOut({ host, onSignOut }: { host?: SignOutHost; onSignOut: () => void }) {
  const [access, setAccess] = useState<ReturnType<typeof accessLabel>>();
  const deviceId = host?.deviceId;
  const scope = host?.scope;
  useEffect(() => {
    // The server may be unreachable. Still show the saved local approval,
    // and never block sign-out indefinitely waiting for either read.
    let active = true;
    setAccess(undefined);
    let timer: number;
    const timeout = new Promise<undefined>(resolve => { timer = window.setTimeout(resolve, 2000); });
    const remote = deviceId ? fetchDevices().then(({ devices }) =>
      devices.find(device => device.id === deviceId)?.allow_remote_control
    ).catch(() => undefined) : undefined;
    void Promise.all([
      Promise.race([invokeTauri<LocalHostConfig>("get_host_config"), timeout]),
      Promise.race([remote, timeout]),
    ]).then(([saved, allowed]) => {
      if (!active) return;
      window.clearTimeout(timer);
      setAccess(accessLabel(scope, saved, allowed));
    });
    return () => { active = false; window.clearTimeout(timer); };
  }, [deviceId, scope]);

  return <DeviceDialogContent title={tr("signOutTitle")} actions={<>
    <Dialog.Close asChild><Button>{tr("cancel")}</Button></Dialog.Close>
    <Dialog.Close asChild><Button variant="primary" disabled={!access} onClick={onSignOut}>
      {tr("confirmSignOut")}
    </Button></Dialog.Close>
  </>}>
    <Dialog.Description asChild>
      <div className="space-y-2 text-[13px] leading-relaxed">
        <p role="status" className="font-medium">{tr(access ?? "signOutChecking")}</p>
        <p className="text-muted-foreground">{tr("signOutStopHost")}</p>
        {localPlatform() === "windows" && host?.windowsService !== false && <p>{tr("signOutWindowsService")}</p>}
      </div>
    </Dialog.Description>
    {host && access && access !== "signOutPreviousHost" && <div className="space-y-2 rounded-lg bg-muted p-3">
      {access !== "signOutAccessOff" && access !== "signOutServerDisabled" &&
        <p className="text-xs leading-relaxed">{tr("signOutRevokeHelp", tr("allowRemoteControl"))}</p>}
      <Dialog.Close asChild><Button onClick={host.onManage}>{tr("signOutManage")}</Button></Dialog.Close>
    </div>}
  </DeviceDialogContent>;
}

export function SignOutButton({ host, onSignOut, children, ...props }: Omit<ComponentProps<typeof Button>, "onClick"> & {
  host?: SignOutHost;
  onSignOut: () => void;
}) {
  const [open, setOpen] = useState(false);
  if (getClientMode() !== "desktop") return <Button {...props} onClick={onSignOut}>{children}</Button>;
  return <Dialog.Root open={open} onOpenChange={setOpen}>
    <Dialog.Trigger asChild><Button {...props}>{children}</Button></Dialog.Trigger>
    {open && <DesktopSignOut host={host} onSignOut={onSignOut} />}
  </Dialog.Root>;
}

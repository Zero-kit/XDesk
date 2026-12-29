import { useState } from "react";
import { ArrowLeftRight, Monitor, MonitorUp } from "lucide-react";
import { tr } from "../../i18n";
import type { DesktopRole } from "../../lib/prefs";
import { Button, WindowControls } from "../ui";
import { SignOutButton } from "../account/SignOutButton";
import { XDeskLogo } from "../XDeskLogo";

const options = [
  ["controller", Monitor, "roleController", "roleControllerHelp"],
  ["host", MonitorUp, "roleHost", "roleHostHelp"],
  ["both", ArrowLeftRight, "roleBoth", "roleBothHelp"],
] as const;

export function DesktopRoleChoice({ onChoose, onLogout, changingOwner }: {
  changingOwner: boolean;
  onChoose: (role: DesktopRole) => Promise<boolean>;
  onLogout: () => void;
}) {
  const [role, setRole] = useState<DesktopRole>();
  const [saving, setSaving] = useState(false);
  const [failed, setFailed] = useState(false);
  return <main className="grid min-h-dvh place-items-center bg-background px-5 pb-6 pt-14">
    <div data-tauri-drag-region className="fixed inset-x-0 top-0 flex h-11 justify-end"><WindowControls /></div>
    <form className="flex w-full max-w-md flex-col gap-5 rounded-xl border border-border bg-card p-6 shadow-sm"
      onSubmit={async event => {
        event.preventDefault();
        if (!role || saving) return;
        setSaving(true);
        setFailed(false);
        if (!await onChoose(role)) {
          setSaving(false);
          setFailed(true);
        }
      }}>
      <XDeskLogo className="size-10" />
      <fieldset disabled={saving} className="space-y-2">
        <legend className="mb-3 text-xl font-semibold">{tr("roleTitle")}</legend>
        {changingOwner && <p className="pb-2 text-xs leading-relaxed text-muted-foreground">{tr("roleOwnerChanged")}</p>}
        {options.map(([id, Icon, title, help]) =>
          <label key={id} className="flex cursor-pointer items-center gap-3 rounded-lg border border-border px-3 py-3 has-[:checked]:border-primary has-[:checked]:bg-muted">
            <Icon aria-hidden className="size-5 shrink-0 text-primary" />
            <span className="flex-1 text-sm font-medium">{tr(title)}
              <span className="mt-1 block text-xs font-normal text-muted-foreground">{tr(help)}</span>
            </span>
            <input type="radio" name="role" value={id} checked={role === id} onChange={() => setRole(id)} />
          </label>)}
      </fieldset>
      {failed && <p role="alert" className="text-xs text-error-text">{tr("roleSaveFailed")}</p>}
      <div className="flex items-center justify-between">
        <SignOutButton variant="ghost" onSignOut={onLogout} disabled={saving}>{tr("signOut")}</SignOutButton>
        <Button type="submit" variant="primary" disabled={saving || !role}>{tr(saving ? "saving" : "confirm")}</Button>
      </div>
    </form>
  </main>;
}

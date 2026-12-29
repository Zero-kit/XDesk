import { Check, Keyboard, Monitor, ShieldAlert } from "lucide-react";
import { tr } from "../../i18n";
import { invokeTauriStrict } from "../../lib/platform";
import type { MacAccess } from "../../hooks/useHostRuntime";
import { useSubmitLock } from "../../hooks/useSubmitLock";
import { Button } from "../ui";

export function MacAccessPrompt({ access, onOpenSettings }: { access: MacAccess; onOpenSettings: () => void }) {
  const request = useSubmitLock();
  const { permissions, refresh } = access;
  const screen = permissions?.screen_recording === true;
  const input = permissions?.accessibility === true;
  const ready = screen && input;
  const missing = screen ? "accessibility" : input ? "screen" : "both";

  return <div className={ready ? "flex flex-wrap gap-x-4 gap-y-2" : "rounded-lg border border-warning-border bg-warning-surface p-4"}>
    {!ready && <p role="status" className="mb-3 text-sm font-medium text-warning-text">
      {tr(!permissions ? "macCheckUnknown" : screen ? "macNeedsInput" : input ? "macNeedsCapture" : "macNeedsBoth")}
    </p>}
    {permissions && <div className="flex flex-wrap gap-x-5 gap-y-2 text-xs">
      {([["screenRecording", Monitor, screen], ["accessibility", Keyboard, input]] as const).map(([title, Icon, granted]) =>
        <span key={title} className="inline-flex items-center gap-1.5">
          <Icon aria-hidden className="size-4" />{tr(title)}
          <span className={`inline-flex items-center gap-1 ${granted ? "text-emerald-text" : "text-warning-text"}`}>
            {granted ? <Check aria-hidden className="size-3.5" /> : <ShieldAlert aria-hidden className="size-3.5" />}
            {tr(granted ? "granted" : "permissionPending")}
          </span>
        </span>)}
    </div>}
    {!ready && <div className="mt-3 flex flex-wrap gap-2">
      <Button size="sm" variant="primary" disabled={request.pending}
        onClick={() => void request.run(() => refresh(permissions ? missing : undefined))}>
        {tr(request.pending ? "checking" : permissions ? "authorizeNow" : "guideRecheck")}
      </Button>
      <Button size="sm" variant="secondary" onClick={() => {
        if (!permissions) return onOpenSettings();
        void invokeTauriStrict("open_macos_privacy_settings", { kind: screen ? "accessibility" : "screen" })
          .catch(onOpenSettings);
      }}>{tr(permissions ? "systemSettings" : "hostSettings")}</Button>
    </div>}
  </div>;
}

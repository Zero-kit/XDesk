import { useState } from "react";
import { tr } from "../../i18n";
import { Button, Input } from "../ui";
import { copyText } from "../../lib/copyText";
import { isLoopbackServerUrl, normalizeServerUrl } from "../../lib/platform";

export function ServerAddress({ serverUrl, onAddress }: { serverUrl: string; onAddress?: (address?: string) => void }) {
  const [accessDraft, setAccessDraft] = useState(() => {
    const url = normalizeServerUrl(serverUrl);
    return url && !isLoopbackServerUrl(url) ? url : "";
  });
  const [copyHint, setCopyHint] = useState("");
  const accessUrl = normalizeServerUrl(accessDraft);
  const localAddress = accessUrl !== null && isLoopbackServerUrl(accessUrl);

  return (
    <div className="flex flex-col gap-1.5">
      <label className="flex flex-col gap-1.5 text-[12px] font-medium text-card-foreground">
        {tr("setupDeviceAddress")}
        <Input
          inputMode="url"
          value={accessDraft}
          onChange={event => {
            setAccessDraft(event.target.value);
            const value = normalizeServerUrl(event.target.value);
            onAddress?.(value && !isLoopbackServerUrl(value) ? value : undefined);
            setCopyHint("");
          }}
          placeholder="https://desk.example.com"
          className="font-mono text-[12px]"
        />
      </label>
      <p className="text-[11px] text-muted-foreground">
        {tr(!accessDraft || localAddress ? "setupDeviceAddressLocal" : "setupDeviceAddressHelp")}
      </p>
      <div className="flex items-center gap-2">
        <Button
          size="xs"
          disabled={!accessUrl || localAddress}
          onClick={async () => {
            if (!accessUrl || localAddress) return;
            try {
              await copyText(accessUrl);
              setCopyHint(tr("copied"));
            } catch {
              setCopyHint(tr("copyPermissionError"));
            }
          }}
        >
          {tr("setupCopyDeviceAddress")}
        </Button>
        <span role="status" className="text-[11px] text-muted-foreground">{copyHint}</span>
      </div>
    </div>
  );
}

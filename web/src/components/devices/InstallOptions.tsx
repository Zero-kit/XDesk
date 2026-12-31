import { type ReactNode, useEffect, useState } from "react";
import { Copy, Download } from "lucide-react";
import { tr, type MessageKey } from "../../i18n";
import { copyText } from "../../lib/copyText";
import { getServerBaseUrl, getServerTransportBaseUrl, isTauriRuntime, isLoopbackServerUrl, normalizeServerUrl } from "../../lib/platform";
import { isVersion } from "../../lib/semver";
import { openExternalUrl } from "../../lib/updater";
import { Button } from "../ui";
import { Digest } from "../Digest";

const systems = ["Windows", "macOS", "Linux"] as const;

export function detectedSystem() {
  const ua = navigator.userAgent;
  if (/Android|iPhone|iPad|iPod/i.test(ua) || /Macintosh/.test(ua) && navigator.maxTouchPoints > 1) return;
  if (/Windows/i.test(ua)) return "Windows";
  if (/Macintosh/i.test(ua)) return "macOS";
  if (/Linux/i.test(ua)) return "Linux";
}

// Share only an HTTPS origin, never the current route, query, account or tokens.
// A local-only address cannot reach the server from another device.
export function installOrigin(server: string) {
  const value = normalizeServerUrl(server);
  if (!value?.startsWith("https://") || value.length > 512 || isLoopbackServerUrl(value) || value !== new URL(value).origin) return;
  return value;
}

export function CopyValue({ value, label }: { value: string; label: MessageKey }) {
  const [hint, setHint] = useState<"copied" | "copyPermissionError">();
  return <div className="flex min-w-0 flex-col items-start gap-2">
    <code className="max-w-full select-all [overflow-wrap:anywhere] text-xs text-muted-foreground">{value}</code>
    <Button size="md" variant="primary" className="max-w-full h-auto whitespace-normal py-2" onClick={async () => {
      try {
        await copyText(value);
        setHint("copied");
      } catch {
        setHint("copyPermissionError");
      }
    }}>
      <Copy className="size-4 shrink-0" aria-hidden />{tr(label)}
    </Button>
    {hint && <p role="status" className="text-xs">{tr(hint)}</p>}
  </div>;
}

type System = typeof systems[number];
interface Installer {
  os: System;
  name: string;
  size: number;
  sha256: string;
}
interface Inventory {
  source: "local" | "official";
  version: string;
  installers: Installer[];
}

function validInventory(data: Inventory, expected?: string) {
  return (data?.source === "official" || data?.source === "local")
    && isVersion(data.version) && /^\d+\.\d+\.\d+(?:-[a-zA-Z0-9.-]+)?$/.test(data.version)
    && (!expected || data.version === expected.replace(/^v/, ""))
    && Array.isArray(data.installers) && data.installers.every(a => systems.includes(a?.os)
      && typeof a.name === "string" && /^(?:0[123]-)?xdesk[-_a-z0-9.]+$/i.test(a.name)
      && Number.isSafeInteger(a.size) && a.size > 0 && /^[a-f0-9]{64}$/.test(a.sha256));
}

// Check the connected service, never a user-entered destination. The receiving
// computer queries its own origin again so a stale link cannot select an old build.
export function AvailableInstallers({ expected, publicOrigin, children }: {
  expected?: string;
  publicOrigin?: string;
  children: (inventory: Inventory) => ReactNode;
}) {
  const server = publicOrigin || getServerBaseUrl();
  const [attempt, retry] = useState(0);
  const [result, setResult] = useState<{ key: string; data?: Inventory }>();
  const key = JSON.stringify([server, expected, attempt]);
  useEffect(() => {
    const controller = new AbortController();
    let disposed = false;
    const timer = setTimeout(() => controller.abort(), 10000);
    void (async () => {
      try {
        const base = publicOrigin || getServerTransportBaseUrl(server);
        const res = await fetch(base + "/api/installers", {
          signal: controller.signal, credentials: "omit", cache: "no-store", redirect: "error",
        });
        const data = await res.json() as Inventory;
        if (!res.ok || !validInventory(data, expected)) throw new Error();
        if (!disposed) setResult({ key, data });
      } catch {
        if (!disposed) setResult({ key });
      } finally {
        clearTimeout(timer);
      }
    })();
    return () => { disposed = true; controller.abort(); clearTimeout(timer); };
  }, [server, key, expected, publicOrigin]);
  if (result?.key !== key) return <p role="status" className="text-sm">{tr("installChecking")}</p>;
  const catalog = result.data;
  if (!catalog?.installers.length) return <div className="space-y-3">
    <p className="text-sm" role="alert">{tr(catalog ? "installMissing" : "installCheckFailed")}</p>
    <Button onClick={() => retry(n => n + 1)}>{tr("retry")}</Button>
  </div>;
  const targets = [...new Set(catalog.installers.map(a => a.os + architecture(a.name)))].join(" · ");
  return <>
    <p role="status" className="text-xs leading-5 text-muted-foreground">
      {tr(catalog.source === "local" ? "installLocalAvailable" : "installOfficialAvailable", targets)}
    </p>
    {children(catalog)}
  </>;
}

function architecture(name: string) {
  if (/aarch64|arm64/i.test(name)) return " ARM64";
  if (/amd64|x86_64|x64/i.test(name)) return " x64";
  if (/universal/i.test(name)) return " Universal";
  return "";
}

export function InstallOptions({ catalog, origin }: { catalog: Inventory; origin: string }) {
  const current = detectedSystem();
  const options = (os: System) => {
    const files = catalog.installers.filter(a => a.os === os);
    return files.map(file => {
      const url = origin + "/api/installers/" + catalog.version + "/" + file.name;
      const label = os === current ? tr("installForSystem", os) : os;
      const suffix = files.length > 1 ? " · " + file.name.split(".").pop() : "";
      return <div key={file.name} className="min-w-0 space-y-1">
        {isTauriRuntime() ? <CopyValue value={url} label="copyDownload" />
          : <Button variant={os === current ? "primary" : "secondary"} size={os === current ? "md" : "sm"}
            className="h-auto max-w-full whitespace-normal py-2" onClick={() => void openExternalUrl(url)}>
            <Download aria-hidden className="size-4 shrink-0" />{label}{architecture(file.name)}{suffix}
          </Button>}
        <details className="text-xs leading-5 text-muted-foreground">
          <summary className="cursor-pointer">{tr("installDetails")}</summary>
          <p className="break-all">{file.name} · {(file.size / 1048576).toFixed(1)} MiB</p>
          <Digest value={file.sha256} />
        </details>
      </div>;
    });
  };
  const others = systems.filter(os => os !== current).flatMap(options);
  const matches = current && options(current);
  return <div className="flex min-w-0 flex-col gap-3">
    {catalog.source === "local" && <p className="secondary-text">{tr("installFromAdmin")}</p>}
    {matches?.length ? <>
      {matches}
      {!!others.length && <details>
        <summary className="mb-2 cursor-pointer text-xs text-muted-foreground">{tr("installOtherSystem")}</summary>
        <div className="space-y-2">{others}</div>
      </details>}
    </> : <>
      <p className="text-sm">{current ? tr("installMissingSystem", current) : tr("downloadDesktop")}</p>
      {others}
    </>}
  </div>;
}

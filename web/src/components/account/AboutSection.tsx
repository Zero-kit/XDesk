import { displayVersion } from "../../lib/semver";
import { lazy, useState } from "react";
import { buildInfo, diagnosticReport } from "../../lib/diagnostics";
import { copyText } from "../../lib/copyText";
import type { HealthInfo } from "../../lib/api";
import { ClipboardCopy, ExternalLink, History, Monitor, Server } from "lucide-react";
import { locale, tr } from "../../i18n";
import { APP_VERSION, GITHUB_REPO } from "../../lib/product";
import { openExternalUrl } from "../../lib/updater";
import { Badge, Card, DisclosureRow, InlineFeedback } from "../ui";
import { Digest } from "../Digest";
import { PageBoundary } from "../PageBoundary";
import { XDeskLogo } from "../XDeskLogo";

const ReleaseHistory = lazy(() => import("./ReleaseHistory"));

export const ABOUT_HEADING_ID = "about-xdesk";

const rowClass = "flex w-full items-center gap-2 rounded-md px-2 py-2 text-left text-sm hover:bg-muted";
const iconClass = "size-3.5 shrink-0 text-muted-foreground";
const versionClass = "mt-1 select-text text-[13px] font-medium tabular-nums [overflow-wrap:anywhere] sm:text-sm";

function BuildDetails({ build }: { build: ReturnType<typeof buildInfo> }) {
  const commit = (value?: string) => value && value !== "unknown" && (
    <code className="block max-w-[16ch] select-all truncate" data-tip={value}>{value}</code>
  );
  const rows = [
    [tr("desktopBuildNumber"), build.clientBuildId],
    [tr("webBuiltAt"), build.frontendBuiltAt && new Date(build.frontendBuiltAt).toLocaleString(locale(), {
      dateStyle: "medium", timeStyle: "short",
    })],
    [tr("clientCommit"), commit(build.clientRevision)],
    [tr("serverCommit"), commit(build.revision)],
    [tr("databaseSchema"), build.schema != null && String(build.schema)],
  ] as const;
  if (!rows.some(([, value]) => value) && build.sha256 === "unknown") return null;
  return (
    <details className="border-t border-border">
      <DisclosureRow className="mx-0 rounded-t-none px-3 py-2 text-xs text-muted-foreground">{tr("buildDetails")}</DisclosureRow>
      <div className="space-y-3 px-3 pb-3 pt-2">
        <dl className="space-y-2 text-xs">
          {rows.map(([label, value]) => value && (
            <div key={label} className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
              <dt className="text-muted-foreground">{label}</dt>
              <dd className="min-w-0 max-w-full select-text tabular-nums [overflow-wrap:anywhere]">{value}</dd>
            </div>
          ))}
        </dl>
        {build.sha256 !== "unknown" && <Digest label={tr("serverDigest")} value={build.sha256} />}
      </div>
    </details>
  );
}

export function AboutSection({ health }: { health?: HealthInfo | null }) {
  const build = buildInfo(health);
  const serverVersion = displayVersion(health?.version);
  const [copyResult, setCopyResult] = useState<"diagnosticsCopied" | "copyPermissionError">();
  const sourceUrl = `https://github.com/${GITHUB_REPO}`;
  const previewBuild = APP_VERSION.includes("-");
  const [historyVisited, setHistoryVisited] = useState(false);

  return (
    <Card className="flex min-w-0 flex-col gap-4">
      <header className="flex items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2.5">
          <XDeskLogo className="size-7 shrink-0" />
          <div className="min-w-0">
            <h2 id={ABOUT_HEADING_ID} tabIndex={-1} className="section-title scroll-mt-4">{tr("aboutXDesk")}</h2>
            <p className="text-xs text-muted-foreground">{tr("aboutProductDescription")}</p>
          </div>
        </div>
        <Badge className="shrink-0">{tr(previewBuild ? "previewChannel" : "stableChannel")}</Badge>
      </header>
      <div className="rounded-lg border border-border">
        <dl className="grid grid-cols-2 divide-x divide-border rounded-lg bg-muted/50 py-3">
          <div className="min-w-0 px-2 sm:px-3">
            <dt className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <Monitor aria-hidden className={iconClass} />{tr("clientBuild")}
            </dt>
            <dd className={versionClass}>v{APP_VERSION}</dd>
          </div>
          <div className="min-w-0 px-2 sm:px-3">
            <dt className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <Server aria-hidden className={iconClass} />{tr("serverBuild")}
            </dt>
            <dd className={versionClass}>
              {serverVersion ? `v${serverVersion}` : tr("unavailable")}
            </dd>
          </div>
        </dl>
        <BuildDetails build={build} />
      </div>
      <div>
        <button type="button" className={rowClass} onClick={() => {
          void copyText(diagnosticReport(health)).then(() => setCopyResult("diagnosticsCopied"), () => setCopyResult("copyPermissionError"));
        }}>
          <ClipboardCopy aria-hidden className={iconClass} />{tr("copyDiagnostics")}
        </button>
        {copyResult && <InlineFeedback tone={copyResult === "diagnosticsCopied" ? "success" : "error"} className="px-2 text-xs">
          {tr(copyResult)}
        </InlineFeedback>}
        <button type="button" onClick={() => void openExternalUrl(sourceUrl)} className={rowClass}>
          <ExternalLink aria-hidden className={iconClass} />{tr("projectSource")}
        </button>
        <details className="group/history" onToggle={e => { if (e.currentTarget.open) setHistoryVisited(true); }}>
          <DisclosureRow className="mx-0 py-2 text-sm">
            <History aria-hidden className={iconClass} />{tr("releaseHistory")}
          </DisclosureRow>
          {historyVisited && <PageBoundary><ReleaseHistory sourceUrl={sourceUrl} /></PageBoundary>}
        </details>
      </div>
    </Card>
  );
}

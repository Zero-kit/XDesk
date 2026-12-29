import { lazy, useState } from "react";
import { buildInfo, diagnosticReport } from "../../lib/diagnostics";
import { copyText } from "../../lib/copyText";
import type { HealthInfo } from "../../lib/api";
import { ExternalLink } from "lucide-react";
import { tr } from "../../i18n";
import { APP_VERSION, GITHUB_REPO } from "../../lib/product";
import { openExternalUrl } from "../../lib/updater";
import { Badge, Card, DisclosureRow } from "../ui";
import { PageBoundary } from "../PageBoundary";
import { XDeskLogo } from "../XDeskLogo";

const ReleaseHistory = lazy(() => import("./ReleaseHistory"));

export const ABOUT_HEADING_ID = "about-xdesk";

const rowClass = "flex w-full items-center gap-1.5 rounded-md px-2 py-1.5 text-left hover:bg-muted ";
const mutedClass = "text-muted-foreground ";

export function AboutSection({ health }: { health?: HealthInfo | null }) {
  const build = buildInfo(health);
  const [copyResult, setCopyResult] = useState<"diagnosticsCopied" | "copyPermissionError">();
  const sourceUrl = `https://github.com/${GITHUB_REPO}`;
  const previewBuild = APP_VERSION.includes("-");
  const [historyVisited, setHistoryVisited] = useState(false);

  return (
    <Card className="flex flex-col gap-3">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2.5">
          <XDeskLogo className="size-7 shrink-0" />
          <div className="min-w-0">
            <h2 id={ABOUT_HEADING_ID} tabIndex={-1} className="section-title scroll-mt-4">{tr("aboutXDesk")}</h2>
            <p className={`text-xs ${mutedClass}`}>{tr("aboutProductDescription")}</p>
          </div>
        </div>
        <Badge className="gap-1.5">
          <span className="font-mono">v{APP_VERSION}</span>
          {previewBuild && <span>{tr("previewChannel")}</span>}
        </Badge>
      </header>
      <div className="space-y-1 break-all rounded-md bg-muted p-3 font-mono text-xs select-text">
        <p>{tr("clientBuild")} · {build.client}</p>
        <p>{tr("serverBuild")} · {build.server} · {build.revision} · SQLite {build.schema ?? "—"}</p>
        <p>SHA-256 · {build.sha256}</p>
      </div>
      <button type="button" className={rowClass + "text-sm"} onClick={() => {
        void copyText(diagnosticReport(health)).then(() => setCopyResult("diagnosticsCopied"), () => setCopyResult("copyPermissionError"));
      }}>{tr("copyDiagnostics")}</button>
      {copyResult && <span role="status" className="secondary-text">{tr(copyResult)}</span>}
      <button type="button" onClick={() => void openExternalUrl(sourceUrl)} className={`${rowClass} text-sm`}>
        <span>{tr("projectSource")}</span>
        <ExternalLink aria-hidden="true" className={`ml-auto size-3 shrink-0 ${mutedClass}`} />
      </button>
      <details className="group/history" onToggle={e => { if (e.currentTarget.open) setHistoryVisited(true); }}>
        <DisclosureRow className="mx-0 text-sm font-medium">
          {tr("releaseHistory")}
        </DisclosureRow>
        {historyVisited && <PageBoundary><ReleaseHistory sourceUrl={sourceUrl} /></PageBoundary>}
      </details>
    </Card>
  );
}

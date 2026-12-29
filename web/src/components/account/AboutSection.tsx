import { lazy, useState } from "react";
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

export function AboutSection() {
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

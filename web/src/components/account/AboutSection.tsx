import releaseHistory from "../../../../config/release-history.json";
import { ExternalLink } from "lucide-react";
import { locale, tr } from "../../i18n";
import { APP_VERSION, GITHUB_REPO } from "../../lib/product";
import { cachedUpdateManifest, openExternalUrl } from "../../lib/updater";
import { Badge, Card, DisclosureRow } from "../ui";
import { XDeskLogo } from "../XDeskLogo";

export const ABOUT_HEADING_ID = "about-xdesk";

const rowClass = "flex w-full items-center gap-1.5 rounded-md px-2 py-1.5 text-left hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle";
const mutedClass = "text-light-muted-text dark:text-dark-muted-text";

export function AboutSection() {
  const sourceUrl = `https://github.com/${GITHUB_REPO}`;
  const previewBuild = APP_VERSION.includes("-");
  const entries = releaseHistory.filter(({ version }) => previewBuild || !version.includes("-"));
  const featured = entries.find(({ version }) => version === APP_VERSION) ?? entries[0];

  const knownVersions = new Set(entries.map(entry => `v${entry.version}`));
  const additionalTags = cachedUpdateManifest(previewBuild ? "preview" : "stable")?.manifest.releases
    .flatMap(release => release.tag_name && /^v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$/.test(release.tag_name)
      && !knownVersions.has(release.tag_name) && (previewBuild || !release.tag_name.includes("-")) ? [release.tag_name] : []) ?? [];

  function renderEntry({ version, changes, summaryEn }: (typeof entries)[number], expanded = false) {
    return (
      <details key={version} open={expanded} className="group/version rounded-md">
        <DisclosureRow className="text-sm font-medium">
          <span className="font-mono">v{version}</span>
          {version.includes("-") && <span className={mutedClass}>{tr("previewChannel")}</span>}
          {version === APP_VERSION && <Badge>{tr("currentRelease")}</Badge>}
        </DisclosureRow>
        <ul className="my-1 list-disc space-y-1 pl-8 pr-2 text-xs text-light-muted-text dark:text-dark-muted-text">
          {(locale() === "zh-CN" ? changes : [summaryEn]).map(change => <li key={change}>{change}</li>)}
        </ul>
      </details>
    );
  }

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
      <details className="group/history">
        <DisclosureRow className="mx-0 text-sm font-medium">
          {tr("releaseHistory")}
        </DisclosureRow>
        <div className="mt-2 max-h-80 space-y-1 overflow-y-auto rounded-md border border-light-border p-2 dark:border-dark-border">
          {featured && renderEntry(featured, true)}
          {additionalTags.map(tag => (
            <button key={tag} type="button" onClick={() => void openExternalUrl(`${sourceUrl}/releases/tag/${tag}`)}
              className={`${rowClass} flex-wrap text-xs`}>
              <span className="font-mono">{tag}</span>
              {tag === `v${APP_VERSION}` && <Badge>{tr("currentRelease")}</Badge>}
              <ExternalLink aria-hidden="true" className={`ml-auto size-3 shrink-0 ${mutedClass}`} />
            </button>
          ))}
          {entries.filter(entry => entry !== featured).map(entry => renderEntry(entry))}
        </div>
      </details>
    </Card>
  );
}

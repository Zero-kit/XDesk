import releaseHistory from "../../../../config/release-history.json";
import { ChevronRight } from "lucide-react";
import { locale, tr } from "../../i18n";
import { APP_VERSION, GITHUB_REPO } from "../../lib/product";
import { cachedUpdateManifest, openExternalUrl } from "../../lib/updater";
import { Card } from "../ui";

export const ABOUT_HEADING_ID = "about-xdesk";

const disclosureClass = "flex cursor-pointer select-none list-none items-center gap-1.5 rounded-md px-2 py-1.5 hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle [&::-webkit-details-marker]:hidden";

export function AboutSection() {
  const sourceUrl = `https://github.com/${GITHUB_REPO}`;
  const previewBuild = APP_VERSION.includes("-");
  const entries = releaseHistory.filter(({ version }) => previewBuild || !version.includes("-"));

  const knownVersions = new Set(entries.map(entry => `v${entry.version}`));
  const additionalTags = cachedUpdateManifest(previewBuild ? "preview" : "stable")?.manifest.releases
    .flatMap(release => release.tag_name && /^v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$/.test(release.tag_name)
      && !knownVersions.has(release.tag_name) && (previewBuild || !release.tag_name.includes("-")) ? [release.tag_name] : []) ?? [];

  return (
    <Card className="flex flex-col gap-3">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h2 id={ABOUT_HEADING_ID} tabIndex={-1} className="section-title scroll-mt-4">{tr("aboutXDesk")}</h2>
        <span className="font-mono text-xs text-light-muted-text dark:text-dark-muted-text">v{APP_VERSION}</span>
      </header>
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1 text-xs">
        <span>{tr("projectSource")}</span>
        <button type="button" onClick={() => void openExternalUrl(sourceUrl)}
          className="min-w-0 text-left underline underline-offset-2 break-all">
          {sourceUrl}
        </button>
      </div>
      <details className="group/history">
        <summary className={`${disclosureClass} text-sm font-medium`}>
          <ChevronRight aria-hidden="true" className="h-3.5 w-3.5 shrink-0 motion-safe:transition-transform group-open/history:rotate-90" />
          {tr("releaseHistory")}
        </summary>
        <div className="mt-2 max-h-80 space-y-1 overflow-y-auto rounded-md border border-light-border p-2 dark:border-dark-border">
          {additionalTags.map(tag => (
            <button key={tag} type="button" onClick={() => void openExternalUrl(`${sourceUrl}/releases/tag/${tag}`)}
              className="block rounded-md px-2 py-1.5 font-mono text-xs hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle">
              {tag}
            </button>
          ))}
          {entries.map(({ version, changes, summaryEn }) => (
            <details key={version} className="group/version rounded-md">
              <summary className={`${disclosureClass} font-mono text-xs`}>
                <ChevronRight aria-hidden="true" className="h-3.5 w-3.5 shrink-0 motion-safe:transition-transform group-open/version:rotate-90" />
                v{version}{version.includes("-") && ` · ${tr("previewChannel")}`}
              </summary>
              <ul className="my-1 list-disc space-y-1 pl-8 text-xs">
                {(locale() === "zh-CN" ? changes : [summaryEn]).map(change => <li key={change}>{change}</li>)}
              </ul>
            </details>
          ))}
        </div>
      </details>
    </Card>
  );
}

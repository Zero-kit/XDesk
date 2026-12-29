import releaseHistory from "../../../../config/release-history.json";
import { locale, tr } from "../../i18n";
import { APP_VERSION } from "../../lib/product";
import { normalizeReleaseSource, splitExternalReleaseTags } from "../../lib/releaseHistory";
import { cachedUpdateManifest, openExternalUrl } from "../../lib/updater";
import { Badge, DisclosureRow } from "../ui";
import { ExternalLink } from "lucide-react";

export default function ReleaseHistory({ sourceUrl }: { sourceUrl: string }) {
  const previewBuild = APP_VERSION.includes("-");
  const entries = releaseHistory.filter(({ version }) => previewBuild || !version.includes("-"));
  const featured = entries.find(({ version }) => version === APP_VERSION) ?? entries[0];

  const knownVersions = new Set(entries.map(entry => `v${entry.version}`));
  const repository = normalizeReleaseSource(sourceUrl);
  const tags = cachedUpdateManifest(previewBuild ? "preview" : "stable")?.manifest.releases
    .map(release => release?.tag_name) ?? [];
  const { newer, older } = splitExternalReleaseTags(tags, knownVersions, featured?.version ?? APP_VERSION, previewBuild);

  function renderExternalTag(tag: string) {
    const row = "flex w-full flex-wrap items-center gap-1.5 rounded-md px-2 py-1.5 text-left text-xs";
    const label = (
      <>
        <span className="font-mono">{tag}</span>
        {tag === `v${APP_VERSION}` && <Badge>{tr("currentRelease")}</Badge>}
      </>
    );
    if (!repository) return <div key={tag} className={row}>{label}</div>;
    const url = `${repository}/releases/tag/${encodeURIComponent(tag)}`;
    return (
      <button key={tag} type="button" onClick={() => void openExternalUrl(url)} className={row + " hover:bg-muted"}>
        {label}
        <ExternalLink aria-hidden="true" className="ml-auto size-3 shrink-0 text-muted-foreground" />
      </button>
    );
  }

  function renderEntry({ version, changes, summaryEn }: (typeof entries)[number], expanded = false) {
    return (
      <details key={version} open={expanded} className="group/version rounded-md">
        <DisclosureRow className="text-sm font-medium">
          <span className="font-mono">v{version}</span>
          {version.includes("-") && <span className="text-muted-foreground">{tr("previewChannel")}</span>}
          {version === APP_VERSION && <Badge>{tr("currentRelease")}</Badge>}
        </DisclosureRow>
        <ul className="my-1 list-disc space-y-1 pl-8 pr-2 text-xs text-muted-foreground">
          {(locale() === "zh-CN" ? changes : [summaryEn]).map((change, index) => <li key={index}>{change}</li>)}
        </ul>
      </details>
    );
  }

  return (
    <div className="mt-2 max-h-80 space-y-1 overflow-y-auto rounded-md border border-border p-2">
      {newer.map(renderExternalTag)}
      {featured && renderEntry(featured, true)}
      {older.map(renderExternalTag)}
      {entries.filter(entry => entry !== featured).map(entry => renderEntry(entry))}
    </div>
  );
}

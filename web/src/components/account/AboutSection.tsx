import releaseHistory from "../../../../config/release-history.json";
import { locale, tr } from "../../i18n";
import { APP_VERSION, GITHUB_REPO } from "../../lib/product";
import { openExternalUrl } from "../../lib/updater";
import { Card } from "../ui";

export function AboutSection() {
  const sourceUrl = `https://github.com/${GITHUB_REPO}`;
  const previewBuild = APP_VERSION.includes("-");
  const entries = releaseHistory.filter(({ version }) => previewBuild || !version.includes("-"));

  return (
    <Card className="flex flex-col gap-3">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="section-title">{tr("aboutXDesk")}</h2>
        <span className="font-mono text-xs text-light-muted-text dark:text-dark-muted-text">v{APP_VERSION}</span>
      </header>
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1 text-xs">
        <span>{tr("projectSource")}</span>
        <button type="button" onClick={() => void openExternalUrl(sourceUrl)}
          className="min-w-0 text-left underline underline-offset-2 break-all">
          {sourceUrl}
        </button>
      </div>
      <details>
        <summary className="cursor-pointer text-sm font-medium">{tr("releaseHistory")}</summary>
        <div className="mt-2 max-h-80 space-y-1 overflow-y-auto rounded-md border border-light-border p-2 dark:border-dark-border">
          {entries.map(({ version, changes, summaryEn }) => (
            <details key={version} className="rounded-sm px-2 py-1">
              <summary className="cursor-pointer font-mono text-xs">
                v{version}{version.includes("-") && ` · ${tr("previewChannel")}`}
              </summary>
              <ul className="mt-1 list-disc space-y-1 pl-5 text-xs">
                {(locale() === "zh-CN" ? changes : [summaryEn]).map(change => <li key={change}>{change}</li>)}
              </ul>
            </details>
          ))}
        </div>
      </details>
    </Card>
  );
}

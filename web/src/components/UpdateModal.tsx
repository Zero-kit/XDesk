import * as Dialog from "@radix-ui/react-dialog";
import { ArrowDownToLine, ArrowRight, CircleAlert, ExternalLink } from "lucide-react";
import { Badge, Button, InlineFeedback, ProgressBar } from "./ui";
import { tr } from "../i18n/index.ts";
import { ReleaseSummary } from "./ReleaseSummary";
import { openExternalUrl, type UpdateCheckResult } from "../lib/updater";
import type { useAppUpdater } from "../hooks/useAppUpdater";

function VersionComparison({ info }: { info: UpdateCheckResult }) {
  const { isRebuild, currentVersion, latestVersion, currentBuildId, latestBuildId } = info;
  const current = isRebuild ? currentBuildId : `v${currentVersion}`;
  const next = isRebuild ? latestBuildId : `v${latestVersion}`;
  const valueClass = isRebuild ? "font-mono text-[13px]" : "text-sm tabular-nums";
  return (
    <Dialog.Description asChild>
      <div className="select-text rounded-lg border border-border bg-muted/50 px-3 py-2.5">
        {(isRebuild || current === next) && (
          <p className="text-sm font-medium tabular-nums">v{latestVersion}</p>
        )}
        {current && next && current !== next && (
          <div className={`grid grid-cols-[1fr_auto_1fr] items-center gap-2 ${isRebuild ? "mt-2 border-t border-border pt-2" : ""}`}>
            <div className="min-w-0 text-muted-foreground">
              <p className="text-xs">{tr(isRebuild ? "updateInstalledBuild" : "updateInstalledVersion")}</p>
              <p className={`mt-1 ${valueClass}`}>{current}</p>
            </div>
            <ArrowRight aria-hidden className="size-4 text-muted-foreground" />
            <div className="min-w-0 text-right">
              <p className="text-xs text-muted-foreground">{tr(isRebuild ? "updateAvailableBuild" : "updateAvailableVersion")}</p>
              <p className={`mt-1 font-semibold ${valueClass}`}>{next}</p>
            </div>
          </div>
        )}
      </div>
    </Dialog.Description>
  );
}

export function UpdateModal({ update }: { update: ReturnType<typeof useAppUpdater> }) {
  const { updateInfo, showUpdate, setShowUpdate, channel, updating, updateProgress,
    updateHint, updateFailed, updateErrorDetail, handleSilentUpdate } = update;
  if (!updateInfo) return null;
  const downloadProgress = updateProgress?.stage === "downloading" && updateProgress.total > 0 ? updateProgress : null;
  const downloadPercent = downloadProgress ? Math.round(Math.min(100, Math.max(0, downloadProgress.downloaded / downloadProgress.total * 100))) : 0;
  return (
    <Dialog.Root open={showUpdate} onOpenChange={setShowUpdate}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 animate-backdrop-enter bg-black/45 backdrop-blur-sm" />
        <Dialog.Content
          className="fixed left-1/2 top-1/2 z-50 flex max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-md flex-col animate-modal-enter overflow-hidden rounded-xl border border-border bg-card text-card-foreground shadow-xl [translate:-50%_-50%]"
        >
          <header className="flex shrink-0 flex-wrap items-center gap-2 px-5 pb-3 pt-4">
            <ArrowDownToLine aria-hidden className="size-4" />
            <Dialog.Title className="section-title">{tr("guideDesktopUpdate")}</Dialog.Title>
            <Badge>{tr(channel === "preview" ? "previewChannel" : "stableChannel")}</Badge>
            {!!updateInfo.size && <span className="ml-auto text-xs tabular-nums text-muted-foreground">
              {(updateInfo.size / 1048576).toFixed(1)} MiB
            </span>}
          </header>
          <div className="min-h-0 space-y-3 overflow-y-auto overscroll-contain px-5 pb-4 [overflow-wrap:anywhere]">
            <VersionComparison info={updateInfo} />
            {updateInfo.important && (
              <div className="flex gap-2 rounded-lg border border-warning-border bg-warning-surface px-3 py-2 text-xs leading-5 text-warning-text">
                <CircleAlert aria-hidden className="mt-0.5 size-4 shrink-0" />
                <div>
                  <p className="font-semibold">{tr("importantUpdate")}</p>
                  <p>{updateInfo.importantReason || tr("importantUpdateHelp")}</p>
                </div>
              </div>
            )}
            <ReleaseSummary notes={updateInfo.notes} />
            <a href={updateInfo.releaseUrl} target="_blank" rel="noopener noreferrer" onClick={event => {
              event.preventDefault();
              void openExternalUrl(updateInfo.releaseUrl);
            }} className="inline-flex items-center gap-1 rounded-sm text-xs text-muted-foreground underline-offset-4 hover:text-card-foreground hover:underline">
              {tr("guideReleaseNotes")} <ExternalLink size={12} aria-hidden="true" />
            </a>
          </div>
          <footer className="shrink-0 space-y-3 border-t border-border px-5 py-3">
            {updating && <div className="space-y-1.5">
              <div className="flex flex-wrap items-center justify-between gap-x-2 text-xs">
                <span role="status" className="font-medium">
                  {tr(updateProgress?.stage === "verifying" ? "verifying" : updateProgress?.stage === "installing"
                    ? updateInfo.manualInstall ? "guidePackageManager" : "installing" : "downloadBusy")}
                </span>
                {downloadProgress && <span className="ml-auto tabular-nums text-muted-foreground">
                  {(downloadProgress.downloaded / 1048576).toFixed(1)} / {(downloadProgress.total / 1048576).toFixed(1)} MiB · {downloadPercent}%
                </span>}
              </div>
              {downloadProgress && <ProgressBar label={tr("downloadBusy")} value={downloadPercent} />}
            </div>}
            {!updating && updateHint && (
              <InlineFeedback tone={updateFailed ? "error" : "info"} className="max-h-[20dvh] overflow-y-auto text-xs">
                {updateErrorDetail || updateHint}
              </InlineFeedback>
            )}
            <div className="flex flex-wrap justify-end gap-2">
              <Button variant="secondary" onClick={() => setShowUpdate(false)}>
                {tr(updating ? "guideUpdateBackground" : updateInfo.important ? "guideLater" : "cancel")}
              </Button>
              {!updating && <Button variant="primary" disabled={!updateInfo.hasUpdate} onClick={() => void handleSilentUpdate()}>
                {tr(updateInfo.manualInstall ? "guideDownloadOpenPackage" : "guideUpdateNow")}
              </Button>}
            </div>
          </footer>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

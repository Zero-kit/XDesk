import * as Dialog from "@radix-ui/react-dialog";
import { ExternalLink } from "lucide-react";
import { Button, InlineFeedback, ProgressBar } from "./ui";
import { tr } from "../i18n/index.ts";
import { openExternalUrl } from "../lib/updater";
import type { useAppUpdater } from "../hooks/useAppUpdater";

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
          <Dialog.Content className="fixed inset-x-4 top-1/2 z-50 mx-auto max-h-[calc(100dvh-2rem)] max-w-md animate-modal-enter overflow-y-auto rounded-xl border border-border bg-card p-5 text-card-foreground shadow-lg [translate:0_-50%]   ">
            <Dialog.Title className="section-title">{tr("guideDesktopUpdate")}</Dialog.Title>
            {updateInfo.important && <div className="mt-2 space-y-1">
              <span className="inline-flex rounded-full bg-warning/15 px-2 py-0.5 text-xs font-medium text-warning-text dark:text-warning">
                {tr("importantUpdate")}
              </span>
              <p className="text-xs text-muted-foreground ">{updateInfo.importantReason || tr("importantUpdateHelp")}</p>
            </div>}
            <Dialog.Description className="mt-3 flex flex-wrap items-center gap-2 rounded-md bg-muted px-3 py-2 text-xs ">
              <span className="break-all font-mono tabular-nums">v{updateInfo.currentVersion} → v{updateInfo.latestVersion}</span>
              <span className="rounded-full border border-border bg-card px-2 py-0.5  ">
                {tr(channel === "preview" ? "previewChannel" : "stableChannel")}
              </span>
              {!!updateInfo.size && <span className="ml-auto whitespace-nowrap font-mono text-muted-foreground ">
                {(updateInfo.size / 1048576).toFixed(1)} MB
              </span>}
            </Dialog.Description>
            {updateInfo.notes && <p className="mt-3 max-h-32 overflow-y-auto whitespace-pre-wrap break-words rounded-md border border-border bg-muted/60 p-3 text-xs leading-relaxed  ">{updateInfo.notes}</p>}
            <a href={updateInfo.releaseUrl} target="_blank" rel="noopener noreferrer" onClick={event => {
              event.preventDefault();
              void openExternalUrl(updateInfo.releaseUrl);
            }} className="mt-2 inline-flex items-center gap-1 text-xs text-muted-foreground underline-offset-4 hover:text-card-foreground hover:underline  ">
              {tr("guideReleaseNotes")} <ExternalLink size={12} aria-hidden="true" />
            </a>
            {updating && <div className="mt-3 space-y-1.5">
              <div className="flex flex-wrap items-center justify-between gap-x-2 text-xs">
                <span role="status" className="font-medium">
                  {tr(updateProgress?.stage === "verifying" ? "verifying" : updateProgress?.stage === "installing"
                    ? updateInfo.manualInstall ? "guidePackageManager" : "installing" : "downloadBusy")}
                </span>
                {downloadProgress && <span className="ml-auto font-mono tabular-nums text-muted-foreground ">
                  {(downloadProgress.downloaded / 1048576).toFixed(1)} / {(downloadProgress.total / 1048576).toFixed(1)} MB · {downloadPercent}%
                </span>}
              </div>
              {downloadProgress && <ProgressBar label={tr("downloadBusy")} value={downloadPercent} />}
            </div>}
            {!updating && updateHint && (
              <InlineFeedback tone={updateFailed ? "error" : "info"} className="mt-2 text-xs">
                {updateErrorDetail || updateHint}
              </InlineFeedback>
            )}
            <div className="mt-4 flex flex-wrap justify-end gap-2">
              <Button variant="secondary" onClick={() => setShowUpdate(false)}>{tr(updating ? "guideUpdateBackground" : updateInfo.important ? "guideLater" : "cancel")}</Button>
              {!updating && <Button variant="primary" disabled={!updateInfo.hasUpdate} onClick={() => void handleSilentUpdate()}>
                {tr(updateInfo.manualInstall ? "guideDownloadOpenPackage" : "guideUpdateNow")}
              </Button>}
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
  );
}

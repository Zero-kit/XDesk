import { tr } from "../i18n/index.ts";
import { useContext, useEffect, useState } from "react";
import { ArrowDownUp, ChevronDown, X } from "lucide-react";
import { Button, InlineFeedback, Select, StreamOverlayContext } from "./ui";
import type { Transfers } from "../lib/transfers";

export function TransferTray({ queue: q, docked }: { queue: Transfers; docked?: boolean }) {
  const [mini, setMini] = useState(false);
  const streamOverlay = useContext(StreamOverlayContext);
  const floatingInStream = streamOverlay && !docked;
  const [dismissed, setDismissed] = useState("");
  const failed = q.tasks.some(t => t.state === "failed");
  const completed = q.tasks.filter(t => t.state === "completed");
  const completedKey = floatingInStream && q.tasks.length > 0 && completed.length === q.tasks.length
    ? completed.map(t => t.id).join(" ") : "";
  useEffect(() => {
    if (!completedKey) return;
    const timer = window.setTimeout(() => setDismissed(completedKey), 4000);
    return () => window.clearTimeout(timer);
  }, [completedKey]);
  if (!q.tasks.length || (completedKey && dismissed === completedKey)) return null;
  const compact = mini && !(floatingInStream && failed);
  const summary = (() => {
    const active = q.tasks.filter(t => !q.finished(t));
    if (!active.length) return completed.length ? tr("transferCompletedCount", completed.length) : tr("cancelled");
    if (active.some(t => t.total <= 0)) return tr("transferring");
    const bytes = active.reduce((sum, t) => sum + t.bytes, 0);
    const total = active.reduce((sum, t) => sum + t.total, 0);
    return `${tr("transferring")} ${Math.min(100, Math.round(bytes * 100 / total))}%`;
  })();
  const stop = (e: React.SyntheticEvent) => e.stopPropagation();
  const tray = (
    <aside
      data-transfer-tray
      className={docked
        ? "shrink-0 border-t border-light-border dark:border-dark-border bg-light-surface dark:bg-dark-surface p-2.5 text-xs"
        : `z-30 max-w-[calc(100vw-2rem)] border backdrop-blur-md shadow-lg text-xs cursor-auto ${
          completedKey ? "motion-safe:animate-[transfer-dismiss_200ms_ease_3800ms_forwards]" : ""
        } ${
          floatingInStream && compact ? "w-max rounded-full p-0.5" : "w-80 rounded-md p-2.5"
        } ${
          floatingInStream
            ? "dark relative self-end pointer-events-auto overflow-y-auto overscroll-contain border-hud-border bg-hud-surface/90 text-hud-text"
            : "fixed bottom-4 right-4 border-light-border dark:border-dark-border bg-light-surface/95 dark:bg-dark-surface/95 text-light-on-surface dark:text-dark-on-surface"
        }`}
      onClick={stop}
      onMouseDown={stop}
      onMouseUp={stop}
      onMouseMove={stop}
      onTouchStart={stop}
      onTouchMove={stop}
      onTouchEnd={stop}
      onWheel={stop}
    >
      <div className="flex flex-wrap gap-1 items-center">
        <Button variant="ghost" size="xs" className="mr-auto" aria-expanded={!compact} disabled={floatingInStream && failed} onClick={() => setMini(!compact)}>
          {floatingInStream && compact ? <><ArrowDownUp className="size-3.5" aria-hidden />{summary}</> : <>
            {tr("fileTransfers")} {q.tasks.length}
            <ChevronDown className={`h-3.5 w-3.5 transition-transform ${compact ? "-rotate-90" : ""}`} />
          </>}
        </Button>
        {compact && failed && <InlineFeedback tone="error">{tr("failed")}</InlineFeedback>}
        {!(floatingInStream && compact) && <>
        <Select
          aria-label={tr("transferSpeedLimit")}
          data-tip={tr("transferLimitHelp")}
          className="!h-7 !px-1.5 !py-0 !text-xs"
          value={String(q.limit)}
          onValueChange={(next) => {
            q.setRate(Number(next));
          }}
          options={[0, 0.25, 0.5, 1, 2, 5, 10].map((n) => ({
            value: String(n),
            label: n ? n + " MB/s" : tr("autoLimit"),
          }))}
        />
        <Button
          size="xs"
          variant="secondary"
          disabled={!q.tasks.some((t) => q.finished(t))}
          onClick={() => q.clearFinished()}
        >
          {tr("clear")}
        </Button>
        </>}
      </div>
      {!compact && (
        <div className="mt-2 border-t border-light-border dark:border-dark-border max-h-[36dvh] max-sm:max-h-[18dvh] overflow-auto overscroll-contain divide-y divide-light-border dark:divide-dark-border">
          {q.tasks.map((t) => {
            const finished = q.finished(t);
            const progress = t.total > 0 ? Math.min(100, Math.round((t.bytes * 100) / t.total)) : undefined;
            return (
              <div key={t.id} className="py-2">
                <div className="flex items-center gap-1.5">
                  <span className="truncate flex-1" data-tip={t.name} data-tip-truncate>
                    {"file" in t.source ? "↑" : "↓"} {t.name}
                  </span>
                  <span role={t.state === "failed" && !t.error ? "alert" : undefined}
                    className={`shrink-0 ${t.state === "completed" ? "text-emerald-text dark:text-online" : t.state === "failed" ? "text-error-text dark:text-hud-danger" : "text-light-muted-text dark:text-dark-muted-text"}`}>
                    {tr(t.state === "confirming" && "path" in t.source ? "saving" : t.state)}
                  </span>
                  {!finished ? (
                    <Button variant="secondary" size="xs" onClick={() => q.cancel(t)}>
                      {tr("cancel")}
                    </Button>
                  ) : (
                    <>
                      {t.state !== "completed" && (
                        <Button
                          size="xs"
                          variant="secondary"
                          onClick={() => q.retry(t)}
                        >
                          {tr("retry")}
                        </Button>
                      )}
                      <Button size="xs" variant="secondary" aria-label={tr("removeEntry")} data-tip={tr("removeEntry")} onClick={() => q.remove(t)}>
                        <X className="h-3.5 w-3.5" />
                      </Button>
                    </>
                  )}
                </div>
                {t.state === "failed" && t.error ? (
                  <InlineFeedback tone="error">{t.error}</InlineFeedback>
                ) : (
                  !finished && (
                    <>
                      <div
                        role="progressbar"
                        aria-label={t.name}
                        aria-valuenow={progress}
                        className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-light-border dark:bg-dark-border"
                      >
                        <div
                          className={`h-full rounded-full bg-online ${progress === undefined ? "w-1/3 motion-safe:animate-pulse" : "transition-[width]"}`}
                          style={progress === undefined ? undefined : { width: `${progress}%` }}
                        />
                      </div>
                      {progress !== undefined && (
                        <p className="mt-1 tabular-nums text-[11px] text-light-muted-text dark:text-dark-muted-text">
                          {progress}%
                          {t.speed > 0 &&
                            tr("transferEta", (t.speed / 1048576).toFixed(2), Math.max(0, Math.ceil((t.total - t.bytes) / t.speed)))}
                        </p>
                      )}
                    </>
                  )
                )}
              </div>
            );
          })}
        </div>
      )}
    </aside>
  );
  return floatingInStream ? <div className="contents dark">{tray}</div> : tray;
}

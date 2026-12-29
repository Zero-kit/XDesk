import { copyText } from "../../lib/copyText";
import { tr } from "../../i18n/index.ts";
import { useEffect, useState } from "react";
import { ClipboardCopy, FolderOpen } from "lucide-react";
import { Button, Card, InlineFeedback } from "../ui";
import { invokeTauriStrict } from "../../lib/platform";
import type { LocalHostConfig } from "../../lib/prefs";
import { diagnosticReport } from "../../lib/diagnostics";
import type { HealthInfo } from "../../lib/api";

type Feedback = { text: string; tone: "info" | "success" | "error" };

export function DiagnosticsCard({ config, health }: { config: LocalHostConfig; health?: HealthInfo | null }) {
  const [feedback, setFeedback] = useState<Feedback>();
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (feedback?.tone !== "success") return;
    const timer = window.setTimeout(() => setFeedback(undefined), 3000);
    return () => window.clearTimeout(timer);
  }, [feedback]);

  const run = async (action: "open" | "copy") => {
    if (busy) return;
    setBusy(true);
    setFeedback(undefined);
    try {
      if (action === "open") {
        const dir = await invokeTauriStrict<string>("open_log_dir");
        setFeedback(dir ? { tone: "success", text: tr("opened", dir) }
          : { tone: "error", text: tr("localFolderFailed") });
        return;
      }
      const [recentHostLog, recentViewerLog] = await Promise.all([
        invokeTauriStrict<string>("read_recent_host_log", { maxLines: 60 }),
        invokeTauriStrict<string>("read_recent_viewer_log", { maxLines: 60 }),
      ]);
      await copyText(diagnosticReport(health, { config, host: recentHostLog, viewer: recentViewerLog }));
      setFeedback({ tone: "success", text: tr("diagnosticsCopied") });
    } catch {
      setFeedback({ tone: "error", text: tr(action === "open" ? "localFolderFailed" : "diagnosticsCopyFailed") });
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="flex flex-col gap-4">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="section-title">{tr("logsDiagnostics")}</h2>
          <p className="secondary-text">{tr("diagnosticsHelp")}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="secondary" size="sm" disabled={busy} onClick={() => void run("open")}>
            <FolderOpen className="w-3.5 h-3.5" />
            {tr("openLogsFolder")}
          </Button>
          <Button variant="primary" size="sm" disabled={busy} onClick={() => void run("copy")}>
            <ClipboardCopy className="w-3.5 h-3.5" />
            {tr("copyDiagnostics")}
          </Button>
        </div>
      </header>
      {feedback && (
        <InlineFeedback tone={feedback.tone} className="text-xs font-mono select-text animate-panel-enter">
          {feedback.text}
        </InlineFeedback>
      )}
    </Card>
  );
}

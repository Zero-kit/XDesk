import { useCallback, useEffect, useState, useSyncExternalStore } from "react";
import { tr } from "../../i18n/index.ts";
import { accountPreferenceFields, accountSyncActive, accountSyncLoaded, subscribeAccountSync, updateAccountSync } from "../../lib/accountSync.ts";
import { streamShortcuts } from "../../lib/platform";
import { streamHintKey } from "../../lib/onboarding";

export function FirstStreamHint({ fixedViewOnly }: { fixedViewOnly: boolean }) {
  const cloudSeen = useSyncExternalStore(subscribeAccountSync, () => accountSyncActive()
    ? !accountSyncLoaded() || accountPreferenceFields().stream_hint_seen === true
    : false, () => false);
  const [visible, setVisible] = useState(() => {
    if (accountSyncActive()) return true;
    try { return !localStorage.getItem(streamHintKey); }
    catch { return false; }
  });
  const dismiss = useCallback(() => {
    setVisible(false);
    if (accountSyncActive()) {
      updateAccountSync({ stream_hint_seen: true });
      return;
    }
    try { localStorage.setItem(streamHintKey, "1"); }
    catch { /* Ignore storage policies in private windows. */ }
  }, []);
  useEffect(() => {
    if (!visible || cloudSeen) return;
    const timer = window.setTimeout(dismiss, 8000);
    return () => window.clearTimeout(timer);
  }, [visible, cloudSeen, dismiss]);
  if (!visible || cloudSeen) return null;
  const keys = streamShortcuts();
  return <aside data-stream-hint className="relative z-30 flex max-w-[calc(100%-2rem)] shrink-0 self-center cursor-default flex-wrap items-center gap-x-3 gap-y-1 overflow-y-auto overscroll-contain rounded-xl sm:rounded-full border border-hud-border bg-hud-surface/90 px-4 py-2 text-xs text-hud-text animate-toast-enter shadow-lg backdrop-blur-sm"
    onClick={e => e.stopPropagation()} onMouseDown={e => e.stopPropagation()}
    onMouseUp={e => e.stopPropagation()} onMouseMove={e => e.stopPropagation()}
    onWheel={e => e.stopPropagation()}
    onTouchStart={e => e.stopPropagation()} onTouchMove={e => e.stopPropagation()} onTouchEnd={e => e.stopPropagation()}>
    <span className="min-w-0 flex-[1_1_12rem] [overflow-wrap:anywhere]">{fixedViewOnly ? tr("guideWatchShortcuts", keys.toolbar, keys.metrics) : tr("guideStreamShortcuts", keys.toolbar, keys.metrics, keys.viewOnly)}</span>
    <button type="button" className="ml-auto shrink-0 cursor-default rounded-full px-2.5 py-1 hover:bg-white/15" onClick={dismiss}>{tr("guideDismissHint")}</button>
  </aside>;
}

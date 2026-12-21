import { tr } from "../../i18n/index.ts";
import type { HeadlessStatus } from "../../hooks/useHeadlessSession";

const states = {
  connected: { get label() { return tr("connected"); }, color: "bg-online" },
  error: { get label() { return tr("connectionLost"); }, color: "bg-error-text dark:bg-hud-danger" },
  connecting: { get label() { return tr("connecting"); }, color: "bg-amber-400 motion-safe:animate-pulse" },
};

export function SessionStatusDot({ status }: { status: HeadlessStatus }) {
  const { label, color } = states[status];
  return <span role="img" aria-label={label} data-tip={label} className={`w-2 h-2 rounded-full shrink-0 ${color}`} />;
}

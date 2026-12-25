import { createPortal } from "react-dom";
import { useMenuKeyboard } from "../hooks/useMenuKeyboard";
import { useMenuPlacement } from "../hooks/useMenuPlacement";
import * as Dialog from "@radix-ui/react-dialog";
import { ArrowRight, ArrowLeftRight, Copy, ExternalLink, MoreVertical, Plus } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { ToolFrame, useToolToast } from "../components/headless/ToolFrame";
import { Button, ConfirmDialog, DropdownMenuContent, DropdownMenuItem, Input, Switch } from "../components/ui";
import { usePortForwardStatus } from "../hooks/usePortForwardStatus";
import { tr } from "../i18n";
import { applyForwardTemplates, configureForwardRuntime, forwardBindHost, forwardError, forwardRequest, forwardTarget, forwardTargetHost, localForwardAddress, type ForwardRule, type ForwardStatus } from "../lib/portForward";
import { accountSyncOwner, fetchCurrentAccountSnapshot, forwardTemplates, writeForwardTemplate } from "../lib/accountSync";
import { openExternalUrl } from "../lib/updater";
import type { HeadlessPageProps } from "./headlessTypes";

type Draft = Omit<ForwardRule, "local_port" | "target_port"> & {
  local_port: string; target_port: string; override_port: string; expected_rev?: number;
};

const muted = "text-light-muted-text dark:text-dark-muted-text";
const fieldLabel = "text-xs font-medium";
const statusTone = {
  listening: "border-emerald-border bg-emerald-surface text-emerald-text dark:border-online/30 dark:bg-online/15 dark:text-online",
  warning: "border-warning-border bg-warning-surface text-warning-text dark:border-warning/30 dark:bg-warning/15 dark:text-warning",
  failed: "border-error-border bg-error-surface text-error-text dark:border-hud-danger/30 dark:bg-hud-danger-bg dark:text-hud-danger",
  neutral: `border-light-border bg-light-surface-subtle dark:border-dark-border dark:bg-dark-surface-subtle ${muted}`,
};

function forwardStatus(rule: ForwardStatus) {
  if (rule.enabling) return { label: "forwardEnabling", tone: "neutral" } as const;
  if (rule.listening) {
    return rule.error
      ? { label: "forwardLastFailed", tone: "warning" } as const
      : { label: "forwardListening", tone: "listening" } as const;
  }
  if (rule.error === "port_forward_device_offline") return { label: "offline", tone: "neutral" } as const;
  if (rule.error === "port_forward_template_changed") return { label: "forwardTemplateChanged", tone: "warning" } as const;
  if (rule.error) return { label: "forwardStartFailed", tone: "failed" } as const;
  return { label: "forwardStopped", tone: "neutral" } as const;
}

function draftFor(deviceId: string): Draft {
  return { id: crypto.randomUUID(), device_id: deviceId, name: "", local_port: "", override_port: "", listen_all_ipv4: false, target_host: "", target_port: "" };
}

function validPort(value: string) {
  return /^\d+$/.test(value) && Number(value) > 0 && Number(value) <= 65535;
}

function RuleActions({ disabled, edit, remove }: { disabled: boolean; edit: () => void; remove: () => void }) {
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  useMenuPlacement(open, anchor, menu);
  useMenuKeyboard(open, menu, anchor, () => setOpen(false));
  useEffect(() => {
    if (!open) return;
    const dismiss = (event: PointerEvent) => {
      const target = event.target as Node | null;
      if (!anchor.current?.contains(target) && !menu.current?.contains(target)) setOpen(false);
    };
    document.addEventListener("pointerdown", dismiss);
    return () => document.removeEventListener("pointerdown", dismiss);
  }, [open]);
  return (
    <>
      <button ref={anchor} type="button" disabled={disabled}
        className={`rounded-md p-1.5 hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle ${muted}`}
        aria-haspopup="menu" aria-expanded={open} aria-label={tr("forwardActions")} data-tip={tr("forwardActions")}
        onClick={() => setOpen(value => !value)}>
        <MoreVertical className="size-4" />
      </button>
      {open && createPortal(
        <DropdownMenuContent menuRef={menu} className="fixed">
          <DropdownMenuItem onClick={() => { setOpen(false); edit(); }}>{tr("edit")}</DropdownMenuItem>
          <DropdownMenuItem danger onClick={() => { setOpen(false); remove(); }}>{tr("delete")}</DropdownMenuItem>
        </DropdownMenuContent>, document.body,
      )}
    </>
  );
}

export function PortForwardPage(props: HeadlessPageProps) {
  const { device } = props;
  const online = device.online === true;
  const canEnable = online && device.allow_remote_control !== false;
  const { rules, error: loadError, refresh } = usePortForwardStatus(props.mode === "desktop");
  const [draft, setDraft] = useState<Draft>();

  const [confirm, setConfirm] = useState<ForwardStatus>();
  const [busy, setBusy] = useState(false); // Saving the dialog, without waiting for a handshake.
  const [changing, setChanging] = useState<Set<string>>(() => new Set());
  const [error, setError] = useState("");
  const { toast, notify } = useToolToast();
  const deviceRules = rules.filter(rule => rule.device_id === device.id);
  const count = deviceRules.filter(rule => rule.listening).length;
  const editingRule = deviceRules.find(rule => rule.id === draft?.id);
  const activeEdit = editingRule?.listening === true;
  const scopeLocked = activeEdit || editingRule?.enabling === true;

  const openEditor = (rule?: ForwardStatus) => {
    setError("");
    if (!rule) {
      setDraft(draftFor(device.id));
      return;
    }
    const template = forwardTemplates()?.find(row => row.id === rule.id);
    if (!template) {
      setError(tr("accountTemplateNotFound"));
      return;
    }
    setDraft({
      id: template.id, device_id: template.device_id, name: template.name, target_host: template.target_host,
      local_port: String(template.local_port), listen_all_ipv4: rule.listen_all_ipv4,
      target_port: String(template.target_port), override_port: rule.local_port_override?.toString() ?? "",
      expected_rev: template.rev,
    });
  };

  const run = async (id: string, action: "enable" | "disable" | "delete", checkedRevision?: number, owner = accountSyncOwner()) => {
    if (action !== "enable") setChanging(ids => new Set(ids).add(id));
    setError("");
    try {
      if (action === "delete") {
        await writeForwardTemplate("DELETE", {}, id);
        await applyForwardTemplates(owner);
      } else if (action === "enable") {
        const expected = checkedRevision ?? forwardTemplates()?.find(rule => rule.id === id)?.rev;
        const snapshot = await fetchCurrentAccountSnapshot();
        if (expected === undefined || snapshot.port_forward_rules?.find(rule => rule.id === id)?.rev !== expected) {
          throw new Error("port_forward_template_changed");
        }
        const revision = await applyForwardTemplates(owner);
        if (forwardTemplates()?.find(rule => rule.id === id)?.rev !== expected) throw new Error("port_forward_template_changed");
        await forwardRequest({ action, id, revision }, owner);
      } else {
        await forwardRequest({ action, id }, owner);
      }
    } catch (failure) {
      setError(forwardError(failure));
    } finally {
      if (action !== "enable") setChanging(ids => {
        const next = new Set(ids);
        next.delete(id);
        return next;
      });
      void refresh();
    }
  };

  const save = (event: FormEvent, enable: boolean) => {
    event.preventDefault();
    if (!draft || !validPort(draft.local_port) || !validPort(draft.target_port) ||
      (draft.override_port && !validPort(draft.override_port))) {
      setError(tr("forwardInvalidRule"));
      return;
    }
    const cloud = {
      name: draft.name.trim(), target_host: draft.target_host.trim(),
      local_port: Number(draft.local_port), target_port: Number(draft.target_port),
    };
    setBusy(true);
    setError("");
    const owner = accountSyncOwner();
    void (async () => {
      try {
        const snapshot = await fetchCurrentAccountSnapshot();
        const previous = snapshot.port_forward_rules?.find(template => template.id === draft.id);
        if (editingRule && (!previous || previous.rev !== draft.expected_rev)) {
          throw new Error("port_forward_template_changed");
        }
        let templateRevision = previous?.rev ?? 1;
        if (!previous) {
          await writeForwardTemplate("POST", { ...cloud, id: draft.id, device_id: draft.device_id });
        } else if (cloud.name !== previous.name || cloud.target_host !== previous.target_host ||
          cloud.local_port !== previous.local_port || cloud.target_port !== previous.target_port) {
          await writeForwardTemplate("PATCH", { ...cloud, expected_rev: previous.rev }, draft.id);
          templateRevision++;
        }
        await configureForwardRuntime(draft.id, {
          listen_all_ipv4: !!draft.listen_all_ipv4,
          local_port_override: draft.override_port ? Number(draft.override_port) : null,
        }, templateRevision, owner);
        setDraft(undefined);
        if (enable) void run(draft.id, "enable", templateRevision, owner);
      } catch (failure) {
        setError(forwardError(failure));
      } finally {
        setBusy(false);
        void refresh();
      }
    })();
  };

  const choosePort = async () => {
    if (!draft) return;
    const listen_all_ipv4 = !!draft.listen_all_ipv4;
    try {
      const port = await forwardRequest<number>({ action: "random", rule: { listen_all_ipv4 } });
      setDraft(current => current?.id === draft.id && !!current.listen_all_ipv4 === listen_all_ipv4
        ? { ...current, local_port: String(port) }
        : current);
    } catch (failure) {
      setError(forwardError(failure));
    }
  };

  const remove = (rule: ForwardStatus) => {
    setConfirm(undefined);
    void run(rule.id, "delete");
  };

  return (
    <ToolFrame {...props} status={online ? "connected" : "error"} toast={toast} actions={
      <>
        <span className={`text-xs ${muted}`}>{tr(online ? "online" : "offline")} · {tr("forwardListeningCount", count)}</span>
        <Button variant="primary" size="xs" disabled={busy} onClick={() => openEditor()}><Plus className="size-4" />{tr("forwardNew")}</Button>
      </>
    }>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className={`border-b border-light-border dark:border-dark-border px-5 py-3 text-xs ${muted}`}>{tr("forwardBackground")}</div>
        <div className="mx-auto max-w-5xl p-5 space-y-3">
          {(loadError != null || (error && !draft)) && (
            <p role="alert" className="rounded-md bg-error-surface dark:bg-hud-danger-bg px-3 py-2 text-error-text dark:text-hud-danger">
              {error || forwardError(loadError)}
            </p>
          )}
          {!deviceRules.length && loadError == null && (
            <div className={`grid justify-items-center gap-3 py-16 text-center ${muted}`}>
              <ArrowLeftRight className="size-6" />
              <p>{tr("forwardEmpty", device.name)}</p>
            </div>
          )}
          {deviceRules.map(rule => {
            const local = localForwardAddress(rule.local_port, rule.listen_all_ipv4);
            const target = forwardTarget(rule.target_host, rule.target_port);
            const { label, tone } = forwardStatus(rule);
            return (
              <section key={rule.id} className="rounded-lg border border-light-border dark:border-dark-border bg-light-surface dark:bg-dark-surface p-4 space-y-3">
                <div className="flex flex-wrap items-center gap-3">
                  <h2 className="min-w-0 break-all font-semibold">{rule.name || target}</h2>
                  <span className={`inline-flex max-w-full items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium ${statusTone[tone]}`}>
                    <span aria-hidden="true" className={`size-1.5 shrink-0 rounded-full ${tone === "neutral" ? "border border-current" : "bg-current"}`} />
                    {tr(label)}
                  </span>
                  <div className="ml-auto flex items-center gap-2">
                    <Switch
                      label={rule.name || target} checked={rule.listening || !!rule.enabling} disabled={changing.has(rule.id) || (!canEnable && !rule.listening && !rule.enabling)}
                      onChange={on => void run(rule.id, on ? "enable" : "disable")}
                    />
                    <RuleActions disabled={changing.has(rule.id)} edit={() => openEditor(rule)}
                      remove={() => rule.listening ? setConfirm(rule) : remove(rule)} />
                  </div>
                </div>
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1 font-mono text-xs tabular-nums">
                  <span>{local}</span>
                  <Button variant="ghost" size="xs" aria-label={tr("forwardCopy")} data-tip={tr("forwardCopy")} onClick={() => {
                    void navigator.clipboard.writeText(localForwardAddress(rule.local_port)).then(() => notify(tr("copied")), () => notify(tr("copyPermissionError")));
                  }}><Copy className="size-3.5" /></Button>
                  {rule.listening && (
                    <Button variant="ghost" size="xs" aria-label={tr("forwardOpenBrowser")} data-tip={tr("forwardOpenBrowser")}
                      onClick={() => void openExternalUrl(`http://${localForwardAddress(rule.local_port)}`)}>
                      <ExternalLink className="size-3.5" />
                    </Button>
                  )}
                  <ArrowRight className={`size-3.5 ${muted}`} />
                  <span className={muted}>{device.name}</span>
                  <ArrowRight className={`size-3.5 ${muted}`} />
                  <span className="break-all">{target}</span>
                </div>
                {(rule.listening || rule.listen_all_ipv4) && (
                  <div className={`flex flex-wrap gap-x-3 gap-y-1 text-xs ${muted}`}>
                    {rule.listening && <span>{tr("forwardActiveCount", rule.active_connections)}</span>}
                    {rule.listen_all_ipv4 && <span>{tr("forwardExternalAddress", rule.local_port)}</span>}
                  </div>
                )}
                {rule.error && (
                  <p role="status" className={`rounded-md border px-3 py-2 text-xs leading-relaxed ${statusTone[tone === "failed" ? "failed" : "warning"]}`}>
                    {forwardError(rule.error)}
                  </p>
                )}
              </section>
            );
          })}
        </div>
      </div>
      <Dialog.Root open={Boolean(draft)} onOpenChange={open => { if (!open && !busy) setDraft(undefined); }}>
        <Dialog.Portal>
          <Dialog.Overlay className="fixed inset-0 z-50 bg-black/50 backdrop-blur-sm animate-backdrop-enter" />
          <Dialog.Content className="fixed z-50 left-1/2 top-1/2 [translate:-50%_-50%] w-[min(30rem,calc(100vw-2rem))] max-h-[calc(100dvh-2rem)] overflow-y-auto rounded-xl animate-modal-enter text-light-on-surface dark:text-dark-on-surface border border-light-border dark:border-dark-border bg-light-surface dark:bg-dark-surface p-5 shadow-xl">
            <Dialog.Title className="font-semibold">{tr(editingRule ? "forwardEdit" : "forwardNew")}</Dialog.Title>
            <Dialog.Description className={`mt-1 text-xs ${muted}`}>{device.name}</Dialog.Description>
            {draft && (
              <form className="mt-4 space-y-3" onSubmit={event => save(event, canEnable && !activeEdit)}>
                <label className="block space-y-1"><span className={`block ${fieldLabel}`}>{tr("forwardRuleName")}</span>
                  <Input maxLength={64} value={draft.name} disabled={busy} onChange={event => setDraft({ ...draft, name: event.target.value })} />
                </label>
                <div className="space-y-1">
                  <div className="flex items-center justify-between gap-2"><label htmlFor="forward-local" className={fieldLabel}>{tr("forwardTemplateLocalPort")}</label>
                    <Button type="button" variant="ghost" size="xs" disabled={busy} onClick={() => void choosePort()}>{tr("forwardRandom")}</Button>
                  </div>
                  <div className="flex items-center gap-2">
                    <span className={`font-mono text-xs ${muted}`}>{forwardBindHost(draft.listen_all_ipv4)}:</span>
                    <Input id="forward-local" inputMode="numeric" required maxLength={5} value={draft.local_port} disabled={busy} onChange={event => setDraft({ ...draft, local_port: event.target.value })} />
                  </div>
                </div>
                <label className="block space-y-1"><span className={`block ${fieldLabel}`}>{tr("forwardLocalOverride")}</span>
                  <Input inputMode="numeric" maxLength={5} placeholder={draft.local_port} value={draft.override_port} disabled={busy}
                    onChange={event => setDraft({ ...draft, override_port: event.target.value })} />
                  <span className={`block text-xs ${muted}`}>{tr("forwardLocalOverrideHint")}</span>
                </label>
                <div className="space-y-1">
                  <div className="flex items-center justify-between gap-3">
                    <span className={fieldLabel}>{tr("forwardAllIPv4")}</span>
                    <Switch label={tr("forwardAllIPv4")} checked={!!draft.listen_all_ipv4} disabled={busy || scopeLocked}
                      onChange={listen_all_ipv4 => setDraft({ ...draft, listen_all_ipv4 })} />
                  </div>
                  {scopeLocked && <p className={`text-xs ${muted}`}>{tr("forwardStopBeforeScopeChange")}</p>}
                  {draft.listen_all_ipv4 && (
                    <p className={`rounded-md border px-3 py-2 text-xs leading-relaxed ${statusTone.warning}`}>{tr("forwardAllIPv4Hint")}</p>
                  )}
                </div>
                <label className="block space-y-1"><span className={`block ${fieldLabel}`}>{tr("forwardTargetHost")}</span>
                  <Input maxLength={254} placeholder={forwardTargetHost("")} value={draft.target_host} disabled={busy} onChange={event => setDraft({ ...draft, target_host: event.target.value })} />
                  <span className={`block text-xs ${muted}`}>{tr("forwardHostHint")}</span>
                </label>
                <label className="block space-y-1"><span className={`block ${fieldLabel}`}>{tr("forwardTargetPort")}</span>
                  <Input inputMode="numeric" required maxLength={5} value={draft.target_port} disabled={busy} onChange={event => setDraft({ ...draft, target_port: event.target.value })} />
                </label>
                <div className={`rounded-md border border-light-border dark:border-dark-border p-2 font-mono text-xs break-all ${muted}`}>
                  {localForwardAddress(draft.override_port || draft.local_port || "…", draft.listen_all_ipv4)} → {device.name} → {forwardTarget(forwardTargetHost(draft.target_host), draft.target_port || "…")}
                </div>
                {error && <p role="alert" className="text-xs text-error-text dark:text-hud-danger">{error}</p>}
                <footer className="flex flex-wrap justify-end gap-2">
                  <Button type="button" size="sm" variant="secondary" disabled={busy} onClick={() => setDraft(undefined)}>{tr("cancel")}</Button>
                  {canEnable && !activeEdit && (
                    <Button type="button" size="sm" variant="secondary" disabled={busy} onClick={event => save(event, false)}>{tr("forwardSaveOnly")}</Button>
                  )}
                  <Button type="submit" variant="primary" size="sm" disabled={busy}>{tr(canEnable && !activeEdit ? "forwardSaveEnable" : "save")}</Button>
                </footer>
              </form>
            )}
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
      <ConfirmDialog
        open={Boolean(confirm)} title={tr("forwardDeleteTitle")} description={tr("forwardDeleteBody")}
        danger confirmLabel={tr("delete")} onCancel={() => setConfirm(undefined)} onConfirm={() => { if (confirm) remove(confirm); }}
      />
    </ToolFrame>
  );
}

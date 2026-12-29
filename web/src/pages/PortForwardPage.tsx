import { copyText } from "../lib/copyText";
import * as Dialog from "@radix-ui/react-dialog";
import { ArrowRight, ArrowLeftRight, Copy, ExternalLink, MoreVertical, Plus } from "lucide-react";
import { useState, type FormEvent } from "react";
import { ToolFrame, useToolToast } from "../components/headless/ToolFrame";
import { Badge, Button, ConfirmDialog, DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, InlineFeedback, Input, SegmentedControl, Switch } from "../components/ui";
import { usePortForwardStatus } from "../hooks/usePortForwardStatus";
import { tr } from "../i18n";
import { applyForwardTemplates, configureForwardRuntime, forwardBindHost, forwardError, forwardRequest, forwardTarget, forwardTargetHost, localForwardAddress, type ForwardRule, type ForwardStatus } from "../lib/portForward";
import { accountSyncOwner, fetchCurrentAccountSnapshot, forwardTemplates, writeForwardTemplate } from "../lib/accountSync";
import { openExternalUrl } from "../lib/updater";
import type { HeadlessPageProps } from "./headlessTypes";

type Draft = Omit<ForwardRule, "local_port" | "target_port"> & {
  local_port: string; target_port: string; override_port: string; expected_rev?: number;
};

const muted = "text-muted-foreground ";
const fieldLabel = "text-xs font-medium";
const statusTone = {
  listening: "border-emerald-border bg-emerald-surface text-emerald-text",
  warning: "border-warning-border bg-warning-surface text-warning-text",
  failed: "border-error-border bg-error-surface text-error-text",
  neutral: `border-border bg-muted   ${muted}`,
};

function forwardStatus(rule: ForwardStatus) {
  if (rule.enabling) return { label: "forwardEnabling", tone: "neutral" } as const;
  if (rule.listening) {
    return rule.error
      ? { label: rule.protocol === "udp" ? "forwardLastUDPFailed" : "forwardLastFailed", tone: "warning" } as const
      : { label: "forwardListening", tone: "listening" } as const;
  }
  if (rule.error === "port_forward_device_offline") return { label: "offline", tone: "neutral" } as const;
  if (rule.error === "port_forward_template_changed") return { label: "forwardTemplateChanged", tone: "warning" } as const;
  if (rule.error) return { label: "forwardStartFailed", tone: "failed" } as const;
  return { label: "forwardStopped", tone: "neutral" } as const;
}

function draftFor(deviceId: string): Draft {
  return { id: crypto.randomUUID(), device_id: deviceId, name: "", protocol: "tcp", local_port: "", override_port: "", listen_all_ipv4: false, target_host: "", target_port: "" };
}

function validPort(value: string) {
  return /^\d+$/.test(value) && Number(value) > 0 && Number(value) <= 65535;
}

function RuleActions({ disabled, edit, remove }: { disabled: boolean; edit: () => void; remove: () => void }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" disabled={disabled}
          className={`rounded-md p-1.5 hover:bg-muted ${muted}`}
          aria-label={tr("forwardActions")} data-tip={tr("forwardActions")}>
          <MoreVertical className="size-4" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent>
        <DropdownMenuItem onClick={edit}>{tr("edit")}</DropdownMenuItem>
        <DropdownMenuItem danger onClick={remove}>{tr("delete")}</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function PortForwardPage(props: HeadlessPageProps) {
  const { device } = props;
  const online = device.online === true;
  const canEnable = online && device.allow_remote_control !== false;
  const { rules, loading, error: loadError, refresh } = usePortForwardStatus(props.mode === "desktop");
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
      id: template.id, device_id: template.device_id, name: template.name, protocol: template.protocol, target_host: template.target_host,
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
      protocol: draft.protocol, name: draft.name.trim(), target_host: draft.target_host.trim(),
      local_port: Number(draft.local_port), target_port: Number(draft.target_port),
    };
    const options = {
      listen_all_ipv4: !!draft.listen_all_ipv4,
      local_port_override: draft.override_port ? Number(draft.override_port) : null,
    };
    const restartAfterSave = activeEdit && editingRule.protocol !== draft.protocol &&
      (editingRule.local_port_override ?? null) !== options.local_port_override;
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
        if (restartAfterSave) {
          // Keep the template watcher from reopening the rule with the old local port.
          await forwardRequest({ action: "disable", id: draft.id }, owner);
        }
        let templateRevision = previous?.rev ?? 1;
        if (!previous) {
          await writeForwardTemplate("POST", { ...cloud, id: draft.id, device_id: draft.device_id });
        } else if (cloud.name !== previous.name || cloud.target_host !== previous.target_host ||
          cloud.protocol !== previous.protocol || cloud.local_port !== previous.local_port || cloud.target_port !== previous.target_port) {
          await writeForwardTemplate("PATCH", { ...cloud, expected_rev: previous.rev }, draft.id);
          templateRevision++;
        }
        await configureForwardRuntime(draft.id, options, templateRevision, owner);
        setDraft(undefined);
        if (enable || restartAfterSave) void run(draft.id, "enable", templateRevision, owner);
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
    const protocol = draft.protocol;
    try {
      const port = await forwardRequest<number>({ action: "random", rule: { listen_all_ipv4, protocol } });
      setDraft(current => current?.id === draft.id && current.protocol === protocol && !!current.listen_all_ipv4 === listen_all_ipv4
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
        <span className={`text-xs ${muted}`}>
          {tr(online ? "online" : "offline")}
          {!loading && loadError == null && ` · ${tr("forwardListeningCount", count)}`}
        </span>
        <Button variant="primary" size="xs" disabled={busy} onClick={() => openEditor()}><Plus className="size-4" />{tr("forwardNew")}</Button>
      </>
    }>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className={`border-b border-border  px-5 py-3 text-xs ${muted}`}>{tr("forwardBackground")}</div>
        <div className="mx-auto max-w-5xl p-5 space-y-3">
          {loading && <p role="status" className="py-16 text-center secondary-text">{tr("loadingForwards")}</p>}
          {loadError != null && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-md bg-error-surface px-3 py-2">
              <InlineFeedback tone="error">{forwardError(loadError)}</InlineFeedback>
              <Button size="sm" onClick={() => void refresh()}>{tr("retry")}</Button>
            </div>
          )}
          {error && !draft && <InlineFeedback tone="error" className="rounded-md bg-error-surface px-3 py-2">{error}</InlineFeedback>}
          {!loading && !deviceRules.length && loadError == null && !error && (
            <div role="status" className={`grid justify-items-center gap-3 py-16 text-center [overflow-wrap:anywhere] ${muted}`}>
              <ArrowLeftRight className="size-6" />
              <p>{tr("forwardEmpty", device.name)}</p>
            </div>
          )}
          {deviceRules.map(rule => {
            const local = localForwardAddress(rule.local_port, rule.listen_all_ipv4);
            const target = forwardTarget(rule.target_host, rule.target_port);
            const { label, tone } = forwardStatus(rule);
            return (
              <section key={rule.id} className="rounded-lg border border-border bg-card p-4 space-y-3">
                <div className="flex flex-wrap items-center gap-3">
                  <h2 className="min-w-0 break-all font-semibold">{rule.name || target}</h2>
                  <Badge>{rule.protocol.toUpperCase()}</Badge>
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
                  <Button variant="ghost" size="xs" aria-label={tr("forwardCopy")} data-tip={tr("forwardCopy")} onClick={async () => {
                    try {
                      await copyText(localForwardAddress(rule.local_port));
                      notify(tr("copied"), 3000, "success");
                    } catch {
                      notify(tr("copyPermissionError"));
                    }
                  }}><Copy className="size-3.5" /></Button>
                  {rule.listening && rule.protocol === "tcp" && (
                    <Button variant="ghost" size="xs" aria-label={tr("forwardOpenBrowser")} data-tip={tr("forwardOpenBrowser")}
                      onClick={() => void openExternalUrl(`http://${localForwardAddress(rule.local_port)}`)}>
                      <ExternalLink className="size-3.5" />
                    </Button>
                  )}
                  <ArrowRight className={`size-3.5 ${muted}`} />
                  <span className={`min-w-0 [overflow-wrap:anywhere] ${muted}`}>{device.name}</span>
                  <ArrowRight className={`size-3.5 ${muted}`} />
                  <span className="break-all select-text">{target}</span>
                </div>
                {(rule.listening || rule.listen_all_ipv4) && (
                  <div className={`flex flex-wrap gap-x-3 gap-y-1 text-xs ${muted}`}>
                    {rule.listening && <span>{tr(rule.protocol === "udp" ? "forwardActiveUDPCount" : "forwardActiveCount", rule.active_connections)}</span>}
                    {rule.listen_all_ipv4 && <span>{tr("forwardExternalAddress", rule.local_port)}</span>}
                  </div>
                )}
                {rule.error && (
                  <p role={tone === "failed" ? "alert" : "status"} className={`rounded-md border px-3 py-2 text-xs leading-relaxed [overflow-wrap:anywhere] ${statusTone[tone === "failed" ? "failed" : "warning"]}`}>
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
          <Dialog.Content className="fixed z-50 left-1/2 top-1/2 [translate:-50%_-50%] w-[min(30rem,calc(100vw-2rem))] max-h-[calc(100dvh-2rem)] flex flex-col overflow-hidden rounded-xl animate-modal-enter text-card-foreground border border-border bg-card shadow-xl">
            <div className="px-5 pt-4 pb-3 border-b border-border/60 shrink-0">
              <Dialog.Title className="font-semibold">{tr(editingRule ? "forwardEdit" : "forwardNew")}</Dialog.Title>
              <Dialog.Description className={`mt-1 text-xs [overflow-wrap:anywhere] ${muted}`}>{device.name}</Dialog.Description>
            </div>
            {draft && (
              <form className="flex flex-col min-h-0 flex-1" onSubmit={event => save(event, canEnable && !activeEdit)}>
                <div className="flex-1 min-h-0 overflow-y-auto px-5 py-3.5 space-y-3">
                  <label className="block space-y-1"><span className={`block ${fieldLabel}`}>{tr("forwardRuleName")}</span>
                    <Input maxLength={64} value={draft.name} disabled={busy} onChange={event => setDraft({ ...draft, name: event.target.value })} />
                  </label>
                  <div className="flex items-center justify-between gap-3">
                    <span className={fieldLabel}>{tr("forwardProtocol")}</span>
                    <SegmentedControl<Draft["protocol"]> ariaLabel={tr("forwardProtocol")} value={draft.protocol}
                      onChange={protocol => setDraft({ ...draft, protocol })}
                      options={[{ value: "tcp", label: "TCP", disabled: busy }, { value: "udp", label: "UDP", disabled: busy }]} />
                  </div>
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
                  <div className="space-y-1">
                    <div className="grid grid-cols-1 sm:grid-cols-[minmax(0,1fr)_7.5rem] gap-3 items-start">
                      <label className="block space-y-1 min-w-0"><span className={`block ${fieldLabel}`}>{tr("forwardTargetHost")}</span>
                        <Input maxLength={254} placeholder={forwardTargetHost("")} value={draft.target_host} disabled={busy} onChange={event => setDraft({ ...draft, target_host: event.target.value })} />
                      </label>
                      <label className="block space-y-1"><span className={`block ${fieldLabel}`}>{tr("forwardTargetPort")}</span>
                        <Input inputMode="numeric" required maxLength={5} value={draft.target_port} disabled={busy} onChange={event => setDraft({ ...draft, target_port: event.target.value })} />
                      </label>
                    </div>
                    <span className={`block text-xs ${muted}`}>{tr("forwardHostHint")}</span>
                  </div>
                  <div className={`rounded-md border border-border  p-2 font-mono text-xs break-all ${muted}`}>
                    {draft.protocol.toUpperCase()} · {localForwardAddress(draft.override_port || draft.local_port || "…", draft.listen_all_ipv4)} → {device.name} → {forwardTarget(forwardTargetHost(draft.target_host), draft.target_port || "…")}
                  </div>
                  {error && <p role="alert" className="text-xs text-error-text [overflow-wrap:anywhere]">{error}</p>}
                </div>
                <footer className="px-5 py-3 border-t border-border/60 bg-card shrink-0 flex flex-wrap justify-end gap-2">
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

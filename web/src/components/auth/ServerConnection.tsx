import { useEffect, useId, useRef, useState } from "react";
import { Globe, Loader2, Lock, LockOpen, Pencil, RefreshCw, Shield, ShieldAlert, X } from "lucide-react";
import { tr, type MessageKey } from "../../i18n/index.ts";
import { ApiError, fetchHealth, setStoredToken, type HealthInfo } from "../../lib/api";
import {
  applyDesktopServerTlsState, getDefaultDesktopServerUrl, getServerBaseUrl,
  invokeTauri, invokeTauriStrict, desktopServerPin, isLoopbackServerUrl, isTauriRuntime, normalizeServerUrl,
  setCustomServerUrl, type DesktopServerTlsState,
} from "../../lib/platform";
import { Button, DisclosureRow, Input, Switch } from "../ui";
import { Digest } from "../Digest";

function CleartextNotice({ address }: { address: string }) {
  const url = normalizeServerUrl(address);
  if (!url?.startsWith("http:") || isLoopbackServerUrl(url)) return null;
  return (
    <div className="flex items-start gap-2 rounded-md border border-warning-border bg-warning-surface p-2.5 text-warning-text">
      <LockOpen aria-hidden className="mt-0.5 size-3.5 shrink-0" />
      <div className="space-y-0.5">
        <p className="font-medium">{tr("connectionNotEncrypted")}</p>
        <p className="leading-relaxed">{tr("serverCleartext")}</p>
      </div>
    </div>
  );
}

function SavedCertificate({ value }: { value: string }) {
  return (
    <details key={value} className="min-w-0 border-t border-border pt-1">
      <DisclosureRow className="text-muted-foreground">
        <Shield aria-hidden className="size-3.5 shrink-0" />{tr("certificateSaved")}
      </DisclosureRow>
      <Digest value={value} label={tr("savedFingerprint")} />
    </details>
  );
}

function CertificateNotice({ changed, value }: { changed: boolean; value: string }) {
  const tone = changed ? "border-error-border bg-error-surface text-error-text"
    : "border-warning-border bg-warning-surface text-warning-text";
  return (
    <div role="alert" className={`min-w-0 space-y-2 rounded-lg border p-2.5 ${tone}`}>
      <p className="flex items-center gap-1.5 font-medium">
        <ShieldAlert aria-hidden className="size-4 shrink-0" />
        {tr(changed ? "certificateChangedTitle" : "certificateUntrusted")}
      </p>
      <p className="leading-relaxed text-secondary-foreground">
        {tr(changed ? "serverCertificateChanged" : "serverCertificateRejected")}
      </p>
      <Digest value={value} label={tr(changed ? "presentedFingerprint" : "certificateFingerprint")} />
    </div>
  );
}

// Native windows bind their CSP to the saved server when the document loads.
function scopedNetwork() {
  return isTauriRuntime() && "__XDESK_SCOPED_NETWORK__" in window;
}

interface ServerConnectionProps {
  health: HealthInfo | null;
  checking: boolean;
  editable: boolean;
  editing: boolean;
  initialAddress: boolean;
  disabled: boolean;
  onEditingChange: (open: boolean) => void;
  onRetry: () => void;
  onVerified: (health: HealthInfo, changed: boolean) => void;
}

export function ServerConnection({
  health, checking, editable, editing, initialAddress, disabled, onEditingChange, onRetry, onVerified,
}: ServerConnectionProps) {
  const addressId = useId();
  const server = getServerBaseUrl();
  const [draft, setDraft] = useState(server);
  const [confirmed, setConfirmed] = useState(false);
  const [error, setError] = useState<MessageKey>();
  const [fingerprint, setFingerprint] = useState<string>();
  const [busy, setBusy] = useState(false);
  const probe = useRef<AbortController>();
  const editButton = useRef<HTMLButtonElement>(null);
  useEffect(() => () => probe.current?.abort(), []);

  function edit(open: boolean) {
    if (busy && !probe.current) return;
    probe.current?.abort();
    probe.current = undefined;
    setBusy(false);
    setError(undefined);
    setFingerprint(undefined);
    setDraft(server);
    setConfirmed(false);
    onEditingChange(open);
    if (!open) editButton.current?.focus();
  }

  async function save(reset = false) {
    if (disabled || busy) return;
    const target = normalizeServerUrl(reset ? getDefaultDesktopServerUrl() : draft);
    if (!target) {
      setError("invalidServerAddress");
      return;
    }
    if (reset) setDraft(target);
    const candidate = !reset && confirmed && error === "serverCertificateRejected" ? fingerprint : undefined;
    let pin: string | null = null;
    const controller = new AbortController();
    probe.current = controller;
    const checkCertificate = isTauriRuntime() && target.startsWith("https:");
    const timer = window.setTimeout(() => {
      // Native probes cannot be cancelled by AbortSignal. Release the editor
      // here too, and disregard a late result after another probe starts.
      if (probe.current !== controller || controller.signal.aborted) return;
      probe.current = undefined;
      controller.abort();
      setError("serverProbeTimeout");
      setBusy(false);
    }, 5000);
    setBusy(true);
    setConfirmed(false);
    setError(undefined);
    setFingerprint(undefined);
    let result: HealthInfo;
    try {
      if (checkCertificate) {
        // Resolve a saved pin before any direct request, even when returning
        // to an earlier server whose certificate now passes system trust.
        const saved = desktopServerPin(target) ?? await invokeTauriStrict<string | null>("saved_server_pin", { url: target });
        if (controller.signal.aborted) return;
        pin = saved ?? candidate ?? null;
      }
      result = pin
        ? await invokeTauriStrict<HealthInfo>("test_pinned_server_health", { url: target, certificateSha256: pin })
        : scopedNetwork()
          ? await invokeTauriStrict<HealthInfo>("test_server_health", { url: target })
          : await fetchHealth(controller.signal, target, { direct: true });
    } catch (e) {
      if (probe.current === controller) {
        const invalidResponse = e instanceof ApiError || e === "invalid_health_response" ||
          (typeof e === "string" && e.startsWith("health_http_"));
        const presented = !invalidResponse && checkCertificate
          ? await invokeTauri<string>("diagnose_https_certificate", { url: target })
          : null;
        if (probe.current === controller) {
          const changed = Boolean(pin && presented && pin.toUpperCase() !== presented.toUpperCase());
          setFingerprint(changed || !pin ? presented ?? undefined : undefined);
          setError(invalidResponse ? "serverUnexpectedResponse" :
            changed ? "serverCertificateChanged" :
            presented && !pin ? "serverCertificateRejected" : "serverUnreachable");
          setBusy(false);
        }
      }
      return;
    } finally {
      window.clearTimeout(timer);
      if (probe.current === controller) probe.current = undefined;
    }
    if (controller.signal.aborted) return;
    try {
      const custom = reset ? "" : target;
      const previousPin = desktopServerPin(server);
      if (isTauriRuntime()) {
        const state = await invokeTauriStrict<DesktopServerTlsState>("set_custom_server_url", {
          url: custom || null,
          certificateSha256: pin,
        });
        applyDesktopServerTlsState(state);
      }
      const changed = target !== server || previousPin !== pin;
      if (changed) setStoredToken("");
      setCustomServerUrl(custom);
      // Saving also repairs a stale native origin after storage migration.
      // The current document keeps the previous CSP until it is reloaded.
      if (scopedNetwork()) {
        window.location.reload();
        return;
      }
      onVerified(result, changed);
      onEditingChange(false);
    } catch (reason) {
      setError(reason === "permission_denied" ? "serverApprovalCancelled"
        : reason === "approval_timeout" ? "serverApprovalTimeout"
        : reason === "approval_unavailable" ? "serverApprovalFailed" : "saveFailed");
    } finally {
      setBusy(false);
    }
  }

  const secure = server.startsWith("https://");
  // The draft can be a different origin. Read only the matching local pin here.
  const currentPin = desktopServerPin(editing ? draft : server);
  const offline = !health && !checking;
  const hint = currentPin ? "pinnedServerUnavailable" : secure ? "serverHttpsFailed" : "serverUnreachable";

  return (
    <div className="flex w-full min-w-0 flex-col gap-2 rounded-lg border border-border bg-muted/50 px-3 py-2 text-left text-xs">
      <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
        {editing ? (
          <label htmlFor={addressId} className="flex items-center gap-1.5 font-medium text-card-foreground">
            <Globe aria-hidden className="size-3.5 shrink-0 text-muted-foreground" />
            {tr("serverAddressHint")}
          </label>
        ) : (
          <span className="flex min-w-0 max-w-full items-center gap-1.5 text-muted-foreground">
            {!health ? <Globe aria-hidden className="size-3.5 shrink-0" /> :
              secure ? <Lock aria-hidden className="size-3.5 shrink-0" /> :
              <LockOpen role="img" aria-label={tr("serverCleartext")} className="size-3.5 shrink-0 text-warning-text" />}
            <span className="break-all font-mono text-[11px]">{server}</span>
          </span>
        )}
        <div className="ml-auto flex items-center gap-1">
          {!editing && (
            <span role="status" className={`inline-flex items-center gap-1.5 text-[11px] tabular-nums ${checking ? "text-muted-foreground" : health ? "text-emerald-text" : "text-error-text"}`}>
              {checking ? <Loader2 aria-hidden className="size-3 motion-safe:animate-spin" /> :
                <span className={`size-1.5 rounded-full ${health ? "bg-online" : "bg-error dark:bg-hud-danger"}`} />}
              {checking ? tr("checking") : !health ? tr("offline") : health.rttMs == null ? tr("online") : tr("onlineMs", health.rttMs)}
            </span>
          )}
          {offline && !editing && (
            <Button variant="ghost" size="xs" className="size-7 px-0" disabled={disabled}
              aria-label={tr("retryConnection")} data-tip={tr("retryConnection")} onClick={onRetry}>
              <RefreshCw className="size-3.5" />
            </Button>
          )}
          {editable && (
            <Button ref={editButton} variant="ghost" size="xs" className="size-7 px-0" disabled={disabled}
              aria-expanded={editing} aria-label={tr(editing ? "cancel" : "customServerAddress")}
              data-tip={tr(editing ? "cancel" : "customServerAddress")} onClick={() => edit(!editing)}>
              {editing ? <X className="size-4" /> : <Pencil className="size-3.5" />}
            </Button>
          )}
        </div>
      </div>
      {editing ? (
        <div className="flex flex-col gap-2 animate-panel-enter">
          {initialAddress && <p className="text-muted-foreground">{tr("firstServerAddressHelp")}</p>}
          <Input id={addressId} type="url" inputMode="url" autoComplete="off" autoCapitalize="off"
            spellCheck={false} readOnly={busy} autoFocus value={draft} aria-invalid={!!error && error !== "serverApprovalCancelled"}
            onFocus={event => {
              if (initialAddress && draft === server) event.currentTarget.select();
            }}
            onKeyDown={event => {
              if (event.nativeEvent.isComposing || !["Enter", "Escape"].includes(event.key)) return;
              event.preventDefault();
              if (event.key === "Escape") edit(false);
              else void save();
            }}
            onChange={event => {
              const next = event.target.value;
              setDraft(next);
              setError(undefined);
              setFingerprint(undefined);
              setConfirmed(false);
            }}
            placeholder="desk.example.com:8080" className="h-8 font-mono text-xs" />
          <CleartextNotice address={draft} />
          {currentPin && <SavedCertificate value={currentPin} />}
          {fingerprint && (error === "serverCertificateRejected" || error === "serverCertificateChanged") ? (
            <CertificateNotice changed={error === "serverCertificateChanged"} value={fingerprint} />
          ) : error === "serverApprovalCancelled" ? (
            <p role="status" className="text-muted-foreground">{tr(error)}</p>
          ) : error ? <p role="alert" className="text-error-text">{tr(error)}</p> : null}
          {fingerprint && error === "serverCertificateRejected" && (
            <label className="flex cursor-pointer items-center justify-between gap-2 py-1 font-medium leading-relaxed text-card-foreground">
              <span>{tr("trustServerFingerprint")}</span>
              <Switch checked={confirmed} disabled={busy} label={tr("trustServerFingerprint")} onChange={setConfirmed} />
            </label>
          )}
          <div className="flex flex-wrap justify-end gap-2">
            <Button disabled={busy} onClick={() => void save(true)}>{tr("reset")}</Button>
            <Button variant="primary" disabled={busy} onClick={() => void save()}>
              {busy ? tr("testing") : tr("saveAndTest")}
            </Button>
          </div>
        </div>
      ) : (
        <>
          {offline && <p className="text-muted-foreground">{tr(hint)}</p>}
          {currentPin ? <SavedCertificate value={currentPin} /> : <CleartextNotice address={server} />}
        </>
      )}
    </div>
  );
}

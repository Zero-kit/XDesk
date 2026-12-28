import { useEffect, useRef, useState } from "react";
import { Globe, Loader2, Lock, LockOpen, Pencil, RefreshCw, X } from "lucide-react";
import { tr, type MessageKey } from "../../i18n/index.ts";
import { ApiError, fetchHealth, setStoredToken, type HealthInfo } from "../../lib/api";
import {
  applyDesktopServerTlsState, getDefaultDesktopServerUrl, getServerBaseUrl,
  invokeTauri, invokeTauriStrict, isDesktopInsecureTls, isTauriRuntime, normalizeServerUrl,
  setCustomServerUrl, type DesktopServerTlsState,
} from "../../lib/platform";
import { Button, Input, Switch } from "../ui";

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
  const server = getServerBaseUrl();
  const [draft, setDraft] = useState(server);
  const [insecureTls, setInsecureTls] = useState(() => isDesktopInsecureTls(server));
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
    setInsecureTls(isDesktopInsecureTls(server));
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
    const allowInsecure = isTauriRuntime() && !reset && target.startsWith("https://") && insecureTls;
    const controller = new AbortController();
    probe.current = controller;
    const checkCertificate = target.startsWith("https:") && !allowInsecure;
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
    setError(undefined);
    setFingerprint(undefined);
    let result: HealthInfo;
    try {
      result = allowInsecure
        ? await invokeTauriStrict<HealthInfo>("test_insecure_server_health", { url: target })
        // Check the address directly with the browser's TLS validation before saving.
        : await fetchHealth(controller.signal, target, { direct: true });
    } catch (e) {
      if (probe.current === controller) {
        const invalidResponse = e instanceof ApiError || e === "invalid_health_response" ||
          (typeof e === "string" && e.startsWith("health_http_"));
        const presented = !invalidResponse && checkCertificate
          ? await invokeTauri<string>("diagnose_https_certificate", { url: target })
          : null;
        if (probe.current === controller) {
          setFingerprint(presented ?? undefined);
          setError(invalidResponse ? "serverUnexpectedResponse" :
            presented ? "serverCertificateRejected" : "serverUnreachable");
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
      const prevInsecure = isDesktopInsecureTls(server);
      if (isTauriRuntime()) {
        const state = await invokeTauriStrict<DesktopServerTlsState>("set_custom_server_url", {
          url: custom || null,
          insecureTls: allowInsecure,
        });
        applyDesktopServerTlsState(state);
      }
      const changed = target !== server || prevInsecure !== allowInsecure;
      if (changed) setStoredToken("");
      setCustomServerUrl(custom);
      onVerified(result, changed);
      onEditingChange(false);
    } catch {
      setError("saveFailed");
    } finally {
      setBusy(false);
    }
  }

  const secure = server.startsWith("https://");
  const insecureCurrent = secure && isDesktopInsecureTls(server);
  const loopback = /^http:\/\/(localhost|127\.0\.0\.1|\[::1\])(:|\/|$)/i.test(server);
  const offline = !health && !checking;
  const hint = secure ? "serverHttpsFailed" : "serverUnreachable";
  const normalizedDraft = normalizeServerUrl(draft);
  const draftIsHttps = Boolean(normalizedDraft?.startsWith("https://"));

  return (
    <div className="flex w-full min-w-0 flex-col gap-2 rounded-lg border border-border bg-muted/50 px-3 py-2 text-left text-xs">
      <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
        <span className="flex min-w-0 max-w-full items-center gap-1.5 text-muted-foreground">
          {!health ? <Globe aria-hidden className="size-3.5 shrink-0" /> :
            secure && !insecureCurrent ? <Lock aria-hidden className="size-3.5 shrink-0" /> :
            <LockOpen role="img" aria-label={tr(insecureCurrent ? "serverInsecureHttpsWarning" : "serverCleartext")} className="size-3.5 shrink-0 text-warning-text dark:text-warning" />}
          <span className="break-all font-mono text-[11px]">{server}</span>
        </span>
        <div className="ml-auto flex items-center gap-1">
          <span role="status" className={`inline-flex items-center gap-1.5 text-[11px] tabular-nums ${checking ? "text-muted-foreground" : health ? "text-emerald-text dark:text-online" : "text-error-text dark:text-hud-danger"}`}>
            {checking ? <Loader2 aria-hidden className="size-3 motion-safe:animate-spin" /> :
              <span className={`size-1.5 rounded-full ${health ? "bg-online" : "bg-error dark:bg-hud-danger"}`} />}
            {checking ? tr("checking") : !health ? tr("offline") : health.rttMs == null ? tr("online") : tr("onlineMs", health.rttMs)}
          </span>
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
        <div className="flex flex-col gap-2 border-t border-border pt-2 animate-panel-enter">
          {initialAddress && <p className="text-muted-foreground">{tr("firstServerAddressHelp")}</p>}
          <label className="flex flex-col gap-1.5 text-muted-foreground">
            {tr("serverAddressHint")}
            <Input type="url" inputMode="url" autoComplete="off" autoCapitalize="off"
              spellCheck={false} readOnly={busy} autoFocus value={draft} aria-invalid={!!error}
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
                const norm = normalizeServerUrl(next);
                setInsecureTls(Boolean(norm && isDesktopInsecureTls(norm)));
              }}
              placeholder="desk.example.com:8080" className="h-8 font-mono text-xs" />
          </label>
          {isTauriRuntime() && draftIsHttps && (
            <div className="flex flex-col gap-1.5">
              <label className="flex cursor-pointer items-center justify-between gap-2 text-muted-foreground has-[:disabled]:cursor-not-allowed">
                <span>{tr("allowInsecureHttps")}</span>
                <Switch
                  checked={insecureTls}
                  disabled={busy}
                  label={tr("allowInsecureHttps")}
                  onChange={setInsecureTls}
                />
              </label>
              {insecureTls && (
                <p className="text-warning-text dark:text-warning">{tr("serverInsecureHttpsWarning")}</p>
              )}
            </div>
          )}
          {error && (
            <div role="alert" className="text-error-text dark:text-hud-danger">
              <p>{tr(error)}</p>
              {fingerprint && <p className="break-all font-mono">SHA-256 {fingerprint}</p>}
            </div>
          )}
          <div className="flex flex-wrap justify-end gap-2">
            <Button disabled={busy} onClick={() => void save(true)}>{tr("reset")}</Button>
            <Button variant="primary" disabled={busy} onClick={() => void save()}>
              {busy ? tr("testing") : tr("saveAndTest")}
            </Button>
          </div>
        </div>
      ) : offline ? (
        <p className="text-muted-foreground">{tr(hint)}</p>
      ) : insecureCurrent ? (
        <p className="text-warning-text dark:text-warning">{tr("serverInsecureHttpsWarning")}</p>
      ) : !secure && !loopback && (
        <p className="text-warning-text dark:text-warning">{tr("serverCleartext")}</p>
      )}
    </div>
  );
}

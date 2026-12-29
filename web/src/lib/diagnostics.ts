import type { HealthInfo } from "./api.ts";
import type { LocalHostConfig } from "./prefs.ts";
import { APP_VERSION } from "./product.ts";

function commit(value: unknown) {
  return typeof value === "string" && /^(?:[a-f0-9]{40}|[a-f0-9]{64})(?:-dirty)?$/.test(value) ? value : undefined;
}

export function buildInfo(health?: HealthInfo | null) {
  const hash = health?.build_sha256;
  const version = health?.version;
  const schema = health?.schema_version;
  // The shared frontend may have been built before a platform-specific retry.
  const nativeId = typeof window !== "undefined" ? window.__XDESK_NATIVE_BUILD_ID__ : null;
  return {
    clientBuildId: typeof nativeId === "string" && /^[1-9]\d{0,19}-[1-9]\d{0,19}$/.test(nativeId) ? nativeId : undefined,
    clientRevision: commit(typeof __XDESK_REVISION__ === "string" ? __XDESK_REVISION__ : undefined),
    frontendBuiltAt: typeof __XDESK_BUILD_TIME__ === "string" ? __XDESK_BUILD_TIME__ : undefined,
    server: typeof version === "string" && /^v?\d+\.\d+\.\d+(?:-(?:dev|rc|beta|alpha)\.\d+)?$/.test(version) ? version : "unknown",
    revision: commit(health?.revision) ?? "unknown",
    schema: Number.isSafeInteger(schema) ? schema : null,
    sha256: typeof hash === "string" && /^[a-f0-9]{64}$/.test(hash) ? hash : "unknown",
  };
}

// Only fixed labels and bounded counters cross the window boundary.
function measured(value: unknown) {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 && value <= 1000 ? Math.round(value) : null;
}

function frameSummary(sample: {
  capture?: number; encode?: number; send?: number; received?: number | null; decoded?: number | null;
  output?: number | null; source?: string | null;
}) {
  const source = sample.source === "rendered" || sample.source === "compositor" || sample.source === "canvas" ? sample.source : null;
  return {
    capture: measured(sample.capture), encode: measured(sample.encode), send: measured(sample.send),
    received: measured(sample.received), decoded: measured(sample.decoded),
    output: source ? measured(sample.output) : null, source,
  };
}

let lastFrames: ReturnType<typeof frameSummary> | null = null;
export function traceFrameRates(sample: Parameters<typeof frameSummary>[0]) {
  lastFrames = frameSummary(sample);
  try {
    window.opener?.postMessage({ type: "xdesk.stream.frames", sample: lastFrames }, location.origin);
  } catch { /* A detached viewer can outlive the opener. */ }
}

const events = ["connecting", "connected", "error", "recovering", "webrtc", "ws-relay", "closed",
  "keyframe.req", "capture.restart", "reconnect", "try-rtc", "chroma-fallback"] as const;
type EventName = typeof events[number];
const trace: { event: EventName; ms: number }[] = [];
function record(event: EventName) {
  if (!events.includes(event)) return;
  if (event === "connecting") lastFrames = null;
  trace.push({ event, ms: Math.round(performance.now()) });
  if (trace.length > 48) trace.shift();
}

export function traceStream(event: EventName) {
  record(event);
  try {
    window.opener?.postMessage({ type: "xdesk.stream.event", event }, location.origin);
  } catch { /* The opener may already be closed. */ }
}

export function listenForStreamEvents() {
  const receive = (message: MessageEvent) => {
    if (message.origin !== location.origin) return;
    if (message.data?.type === "xdesk.stream.event") record(message.data.event);
    if (message.data?.type === "xdesk.stream.frames" && message.data.sample) lastFrames = frameSummary(message.data.sample);
  };
  window.addEventListener("message", receive);
  return () => {
    window.removeEventListener("message", receive);
    trace.length = 0;
    lastFrames = null;
  };
}

// Summarize native logs by category. No substring of a log record is exported.
function counts(log: string) {
  const lines = (log || "").split(/\r?\n/).filter(Boolean);
  const count = (pattern: RegExp) => lines.filter(line => pattern.test(line)).length;
  return {
    lines: lines.length, errors: count(/error|fail|denied/i), timeout: count(/timeout|timed out/i),
    relay: count(/relay/i), quic: count(/quic/i), webrtc: count(/webrtc/i),
    keyframe: count(/keyframe|key.frame/i), fallback: count(/fallback/i),
    h264: count(/h\.?264|avc/i), h265: count(/h\.?265|hevc/i), av1: count(/av1/i),
  };
}

export function diagnosticReport(health?: HealthInfo | null, native?: {
  config: LocalHostConfig; host: string; viewer: string;
}) {
  const rtt = health?.rttMs;
  const { clientBuildId, clientRevision, frontendBuiltAt, ...serverBuild } = buildInfo(health);
  const client = [`v${APP_VERSION}`, clientRevision, clientBuildId, frontendBuiltAt].filter(Boolean).join(" · ");
  return JSON.stringify({
    build: { client, ...serverBuild },
    rtt_ms: typeof rtt === "number" && Number.isFinite(rtt) ? Math.round(rtt) : null,
    last_frame_rates_fps: lastFrames,
    stream: trace.map(({ event, ms }) => ({ event, elapsed_ms: ms - trace[0].ms })),
    desktop: native && {
      incoming: native.config.allow_remote_control === true,
      virtual_display: native.config.virtual_display === true,
      encoder: ["auto", "native", "nvenc", "amf", "qsv", "videotoolbox"].includes(native.config.encoder)
        ? native.config.encoder : "unknown",
      host: counts(native.host), viewer: counts(native.viewer),
    },
  }, null, 2);
}

import assert from "node:assert/strict";
import test from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

test("missing telemetry stays distinct from measured zero and configured permissions", async () => {
  const vite = await createServer({
    server: { middlewareMode: true, ws: false, hmr: false, watch: null },
    optimizeDeps: { noDiscovery: true }, logLevel: "error",
  });
  const load = path => vite.ssrLoadModule("/src/" + path);
  const original = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  try {
    Object.defineProperty(globalThis, "localStorage", {
      configurable: true, value: { getItem: key => key === "xdesk.metrics.mode" ? "full" : null },
    });
    const { DEFAULT_HOST_CONFIG: config } = await load("lib/prefs.ts");
    const { LocalHostPage } = await load("pages/LocalHostPage.tsx");
    const { LoginPage } = await load("pages/LoginPage.tsx");
    const { DeviceCard } = await load("components/devices/DeviceCard.tsx");
    const { StreamMetricsOverlay } = await load("components/stream/StreamMetricsOverlay.tsx");
    const { tr } = await load("i18n/index.ts");
    const render = (View, props) => renderToStaticMarkup(createElement(View, props));
    const text = markup => markup.replace(/<[^>]*>/g, "");
    const { hostStatus } = await load("lib/hostStatus.ts");
    const host = (running, online, allowed = true) => text(render(LocalHostPage, { config, hostState: hostStatus(allowed, running, online) }));
    assert.ok(host(null).includes(tr("hostStatusUnknown")));
    assert.ok(host(false).includes(tr("hostStopped")));
    assert.ok(host(true, true).includes(tr("hostRunning")));
    assert.ok(host(true, false).includes(tr("hostOffline")));
    assert.ok(host(true, null).includes(tr("hostStatusUnknown")));
    assert.ok(host(true, true, false).includes(tr("incomingConnectionsPaused")));
    const offline = text(render(LoginPage, { mode: "web", theme: "system", health: null }));
    assert.ok(!offline.includes(tr("serverV")));
    assert.ok(offline.includes("Web v"));

    const readings = values => text(render(DeviceCard, {
      device: { id: "1", name: "PC", os: "windows", online: true, allow_remote_control: true, codecs: "", ...values },
      mode: "web", localDeviceId: "",
    }));
    assert.ok(readings({ mem_percent: 48 }).includes("CPU —" + tr("ramSeparator") + "48%"));
    assert.ok(readings({ cpu_percent: 0, mem_percent: 0 }).includes("CPU 0%" + tr("ramSeparator") + "0%"));
    const panel = (value, props) => render(StreamMetricsOverlay, {
      expanded: true, transportMode: "ws-relay", fpsHistory: [], mediaBytes: 0, rates: {},
      stats: { fps: value, rttMs: value, packetLoss: value, videoKbps: value, codec: "" },
      ...props,
    });
    assert.ok(text(panel(null)).includes(tr("videoLoss") + "—"));
    assert.match(panel(null), /rounded-full shrink-0 bg-light-muted-text/);
    assert.ok(text(panel(0)).includes(tr("videoLoss") + "0.0%"));
    assert.ok(text(panel(0)).includes("0 kbps"));
    assert.match(panel(0), /rounded-full shrink-0 bg-online/);
    const viewing = text(panel(0, { viewOnly: true, smartMouse: "relative" }));
    assert.ok(viewing.includes(tr("adaptiveBitrate")));
    assert.ok(!viewing.includes(tr("smartMouse")));
    assert.ok(!viewing.includes(tr("label3dLockClickToActivate")));
    assert.ok(text(panel(0, { viewOnly: false, smartMouse: "relative" })).includes(tr("label3dLockClickToActivate")));
    assert.ok(!text(panel(0, { viewOnly: true, fixedProfile: true })).includes(tr("adaptiveBitrate")));
  } finally {
    if (original) Object.defineProperty(globalThis, "localStorage", original);
    else delete globalThis.localStorage;
    await vite.close();
  }
});

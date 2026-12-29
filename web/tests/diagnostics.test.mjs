import assert from "node:assert/strict";
import test from "node:test";
import { buildInfo, diagnosticReport, traceStream } from "../src/lib/diagnostics.ts";

test("diagnostics use the installed desktop build even when the web bundle was built earlier", () => {
  const health = { version: "v0.6.4-dev.3", revision: "ab".repeat(32), build_sha256: "cd".repeat(32) };
  globalThis.window = { __XDESK_NATIVE_BUILD_ID__: "52528238397-4" };
  globalThis.__XDESK_BUILD_ID__ = "52528238397-1";
  try {
    const { build } = JSON.parse(diagnosticReport(health));
    assert.equal(buildInfo(health).clientBuildId, "52528238397-4");
    assert.match(build.client, /52528238397-4/);
    assert.doesNotMatch(build.client, /52528238397-1/);
    assert.equal(build.sha256, health.build_sha256);
    assert.equal(build.revision, health.revision);
    for (const invalid of [null, undefined, "token=fixture", "123-0", "123-1\n"]) {
      window.__XDESK_NATIVE_BUILD_ID__ = invalid;
      assert.equal(buildInfo().clientBuildId, undefined);
      assert.doesNotMatch(diagnosticReport(), /52528238397|fixture/);
    }
  } finally {
    delete globalThis.window;
    delete globalThis.__XDESK_BUILD_ID__;
  }
});

test("reports retain only known events, build fields and symptom counts", () => {
  const secret = "private.example xdp1_secret /Users/test 10.0.0.1 token=fixture";
  traceStream("connecting");
  traceStream(secret);
  traceStream("connected");
  const report = diagnosticReport({ version: secret, revision: secret, build_sha256: secret, schema_version: 8 }, {
    config: { encoder: secret, allow_remote_control: true, custom_server_url: secret },
    host: secret + " QUIC timeout\nAV1 fallback", viewer: "keyframe " + secret,
  });
  assert.doesNotMatch(report, /private|xdp1|Users|10\.0\.0|fixture/);
  const data = JSON.parse(report);
  assert.equal(data.build.schema, 8);
  assert.equal(data.desktop.host.timeout, 1);
  assert.equal(data.desktop.host.av1, 1);
  assert.equal(data.desktop.viewer.keyframe, 1);
  assert.deepEqual(data.stream.map(row => row.event), ["connecting", "connected"]);
});

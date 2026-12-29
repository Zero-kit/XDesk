import assert from "node:assert/strict";
import test from "node:test";
import { diagnosticReport, traceStream } from "../src/lib/diagnostics.ts";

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

import assert from "node:assert/strict";
import test from "node:test";
import { forwardTarget, forwardTargetHost, localForwardAddress } from "../src/lib/portForward.ts";

test("an empty forward target defaults to loopback on the remote device", () => {
  assert.equal(forwardTarget(forwardTargetHost(""), 8080), "127.0.0.1:8080");
  assert.equal(forwardTargetHost("  "), "127.0.0.1");
  assert.equal(forwardTargetHost("  nas.example  "), "nas.example");
  assert.equal(forwardTarget(forwardTargetHost("::1"), 8080), "[::1]:8080");
});

test("the local URL uses loopback even for a rule listening on all IPv4 interfaces", () => {
  assert.equal(localForwardAddress(18080, true), "0.0.0.0:18080");
  assert.equal(`http://${localForwardAddress(18080)}`, "http://127.0.0.1:18080");
});

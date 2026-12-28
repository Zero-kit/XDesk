import assert from "node:assert/strict";
import test from "node:test";
import { icePath, RelayDelay, WarmRouteDelay } from "../src/lib/routeTelemetry.ts";

test("only the selected ICE pair can promote a route and a cached RTT stays one sample", () => {
  const pair = {type:"candidate-pair", nominated:true, state:"succeeded", localCandidateId:"l",
    remoteCandidateId:"r", currentRoundTripTime:.014, responsesReceived:4};
  const stats = new Map([
    ["previous", {...pair, currentRoundTripTime:.9}],
    ["pair", pair],
    ["l", {candidateType:"host"}],
    ["r", {candidateType:"srflx"}],
    ["transport", {type:"transport", selectedCandidatePairId:"pair"}],
  ]);
  const first = icePath(stats);
  assert.ok(first.direct);
  assert.equal(first.rttMs, 14);
  assert.equal(first.route, "p2p");
  pair.timestamp = 20;
  assert.equal(icePath(stats).sample, first.sample);
  pair.responsesReceived++;
  assert.notEqual(icePath(stats).sample, first.sample);
  stats.get("r").candidateType = "relay";
  assert.equal(icePath(stats).direct, false);
  assert.equal(icePath(stats).route, "turn");
  stats.delete("transport");
  assert.equal(icePath(stats), undefined);
  stats.delete("previous");
  assert.equal(icePath(stats).direct, false);
});

test("one WS pong is visible across two HUD refreshes but is consumed once by ABR", () => {
  const delay = new RelayDelay();
  delay.record(80, 2000);
  assert.equal(delay.take(2500), 80);
  assert.equal(delay.recent(3500), 80);
  assert.equal(delay.take(3500), null);
  delay.record(80, 4000);
  assert.equal(delay.take(4500), 80);
  assert.equal(delay.recent(10000), null);
});

test("warm fallback needs consistently worse direct delay and a live relay", () => {
  const route = new WarmRouteDelay(20);
  assert.equal(route.slower(0, 200, 10), false);
  assert.equal(route.slower(1000, 44, 20), false);
  assert.equal(route.slower(2000, 100, 20), false);
  assert.equal(route.slower(3000, 100, 90), false);
  assert.equal(route.slower(4000, 100, 20), false);
  assert.equal(route.slower(5000, 100, 20), false);
  assert.equal(route.slower(6000, 100, 20), true);
  assert.equal(route.slower(7000, 200, null), false);
  assert.equal(route.slower(10000, 200, 20), false);
});

test("late standby pongs can confirm a slow route, a changed poll timestamp cannot", () => {
  const warm = new WarmRouteDelay(null);
  assert.equal(warm.slower(100, 110, null), false);
  assert.equal(warm.slower(1100, 110, 10), false);
  assert.equal(warm.slower(2100, 110, 10), false);
  assert.equal(warm.slower(3100, 110, 10), true);
  const pair = {currentRoundTripTime:.12, timestamp:100};
  const report = new Map([["transport", {type:"transport", selectedCandidatePairId:"p"}], ["p", pair]]);
  const sample = icePath(report).sample;
  pair.timestamp += 1000;
  assert.equal(icePath(report).sample, sample);
});

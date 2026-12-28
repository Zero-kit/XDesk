import assert from "node:assert/strict";
import test from "node:test";
import { GamepadReports } from "../src/lib/gamepadReports.ts";

test("rumble targets only reported slots and expires if a stop is lost", () => {
  const events = [];
  const pad = { connected: true, vibrationActuator: {
    playEffect: async (kind, args) => events.push([kind, args]),
    reset: async () => events.push("stop"),
  } };
  const reports = new GamepadReports();
  reports.update([2, 1, 0, 0, 0, 0, 0, 0], true, 0);
  reports.rumble(1, 12, 34, pad);
  reports.rumble(2, 255, 51, pad);
  reports.rumble(2, 0, 0);
  reports.rumble(2, 255, 51, pad);
  reports.reset();
  reports.rumble(2, 255, 51, pad);
  const effect = ["dual-rumble", {startDelay: 0, duration: 800, strongMagnitude: 1, weakMagnitude: 0.2}];
  assert.deepEqual(events, [effect, "stop", effect, "stop"]);
});

test("an unplugged actuator cannot prevent resetting other slots", () => {
  const reports = new GamepadReports();
  const stopped = [];
  for (const i of [0, 3]) {
    reports.update([i, 1, 0, 0, 0, 0, 0, 0], true, 0);
    reports.rumble(i, 50, 0, { connected: true, vibrationActuator: {
      playEffect: async () => {},
      reset() { stopped.push(i); if (!i) throw new Error("gone"); return Promise.resolve(); },
    } });
  }
  reports.reset();
  reports.reset();
  assert.deepEqual(stopped, [0, 3]);
});

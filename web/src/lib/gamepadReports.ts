import { encodeGamepad, type GamepadSample } from "./inputBinary.ts";

export function gamepadIdle(mask: number, lt: number, rt: number, ...axes: number[]) {
  return mask === 0 && lt <= 4 && rt <= 4 && axes.every(v => Math.abs(v) <= 2048);
}

export class GamepadReports {
  private seq = 0;
  private motors = new Map<number, GamepadHapticActuator>();
  private slots = new Map<number, { sample: GamepadSample; state: Uint8Array; next: number; retries: number; busy: boolean }>();

  get hasReports() { return this.slots.size > 0; }

  get idle() {
    for (const slot of this.slots.values()) if (slot.busy) return false;
    return true;
  }

  private advance() {
    this.seq = ((this.seq + 1) >>> 0) || 1;
    return this.seq;
  }

  reset() {
    for (const index of this.motors.keys()) this.stopRumble(index);
    this.slots.clear();
    return this.advance();
  }

  stopRumble(index: number) {
    const motor = this.motors.get(index);
    if (!motor) return;
    this.motors.delete(index);
    try {
      void motor.reset?.().catch(() => {});
    } catch {
      // The platform may have already invalidated the unplugged device.
    }
  }

  rumble(index: number, large: number, small: number, pad?: Gamepad | null) {
    if (!Number.isInteger(index) || index < 0 || index >= 4 || !this.slots.has(index)) return;
    const motor = pad?.connected ? pad.vibrationActuator : undefined;
    if (!motor?.playEffect || !Number.isInteger(large) || !Number.isInteger(small) ||
        large < 0 || large > 255 || small < 0 || small > 255 || !(large || small)) {
      return this.stopRumble(index);
    }
    if (this.motors.get(index) !== motor) this.stopRumble(index);
    this.motors.set(index, motor);
    // A host renews continuous effects. A lost stop must expire on hardware.
    void motor.playEffect("dual-rumble", {
      startDelay: 0, duration: 800, strongMagnitude: large / 255, weakMagnitude: small / 255,
    }).catch(() => {});
  }

  update(sample: GamepadSample, reliable: boolean, now: number) {
    const [index, buttons, lt, rt, lx, ly, rx, ry] = sample;
    const busy = !gamepadIdle(buttons, lt, rt, lx, ly, rx, ry);
    const old = this.slots.get(index);
    if (old && (!busy && !old.busy || sample.every((value, i) => old.sample[i] === value))) return;
    if (!busy) sample = [index, 0, 0, 0, 0, 0, 0, 0];
    const state = encodeGamepad(sample, this.advance());
    this.slots.set(index, { sample, state, busy, next: now + 40, retries: reliable ? 0 : 2 });
    return state;
  }

  sendFailed(state: Uint8Array) {
    // A WS socket can still be opening when the first state is sampled.
    const slot = this.slots.get(state[1]);
    if (slot?.state === state) slot.retries = 2;
  }

  retry(now: number, send: (packet: Uint8Array) => void) {
    for (const slot of this.slots.values()) {
      if (slot.retries > 0 && now >= slot.next) {
        send(slot.state);
        slot.next = now + 80;
        slot.retries--;
      }
    }
  }
}

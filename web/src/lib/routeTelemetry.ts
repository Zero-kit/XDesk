// Multiple nominated pairs can survive an ICE restart. Only the pair used by
// the bundled transport can attest a direct path. Older browsers may expose
// a single nominated pair, which is useful for display but not for promotion.
export function icePath(report: RTCStatsReport) {
  let selected: string | undefined;
  let nominated: string | undefined;
  let count = 0;
  for (const [id, entry] of report) {
    if (entry.type === "transport" && entry.selectedCandidatePairId) {
      selected = entry.selectedCandidatePairId;
      break;
    }
    if (entry.type === "candidate-pair" && entry.nominated && (!entry.state || entry.state === "succeeded")) {
      nominated = id;
      count++;
    }
  }
  const id = selected ?? (count === 1 ? nominated : undefined);
  if (!id) return;
  const pair = report.get(id);
  if (!pair || (pair.state && pair.state !== "succeeded")) return;
  const local = report.get(pair.localCandidateId)?.candidateType;
  const remote = report.get(pair.remoteCandidateId);
  const relay = local === "relay" || remote?.candidateType === "relay";
  const known = !!local && !!remote?.candidateType;
  const route = relay ? "turn" : !known ? "" : local === "host" && remote.candidateType === "host" ? "lan" : "p2p";
  const rtt = pair.currentRoundTripTime;
  return {
    direct: !!selected && known && !relay,
    route: route as "turn" | "lan" | "p2p" | "",
    remoteIP: remote?.address || remote?.ip || "",
    rttMs: Number.isFinite(rtt) && rtt >= 0 && rtt < 60 ? Math.round(rtt * 1000) : null,
    sample: `${id}/${pair.responsesReceived ?? pair.totalRoundTripTime ?? rtt}`,
  };
}

// Reading a cached value for the HUD must not make it a new ABR sample.
export class RelayDelay {
  private last?: { ms: number; at: number };
  private consumed = -1;

  record(ms: number, at: number) {
    if (ms >= 0 && ms < 60000 && (!this.last || this.last.at < at)) this.last = { ms, at };
  }

  recent(now: number, since = 0) {
    return this.last && this.last.at >= since && now - this.last.at < 6000 ? this.last.ms : null;
  }

  take(now: number) {
    if (!this.last || this.last.at === this.consumed) return null;
    this.consumed = this.last.at;
    return this.recent(now);
  }
}

// Compare distinct ICE measurements against the still responding relay.
// Do not switch routes on a single startup spike or an old standby sample.
export class WarmRouteDelay {
  private slow = 0;
  private previous = 0;
  private firstRelay: number | null;

  constructor(relayMs: number | null) { this.firstRelay = relayMs; }

  slower(now: number, direct: number, relay: number | null) {
    if (relay == null) return false;
    this.firstRelay ??= relay;
    const baseline = Math.max(this.firstRelay, relay);
    const worse = direct >= baseline + Math.max(25, baseline / 2);
    if (now - this.previous > 2500 || !worse) this.slow = 0;
    if (!worse) return false;
    this.previous = now;
    return ++this.slow >= 3;
  }
}

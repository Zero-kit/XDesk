function normalizeVersion(v: string): string {
  return v.trim().replace(/^v/i, "");
}

function splitVersion(v: string): [number[], string[]] {
  const clean = normalizeVersion(v).split("+")[0];
  const dash = clean.indexOf("-");
  const coreStr = dash >= 0 ? clean.slice(0, dash) : clean;
  const preStr = dash >= 0 ? clean.slice(dash + 1) : "";
  const core = coreStr.split(".").map((n) => parseInt(n, 10) || 0);
  const pre = preStr ? preStr.split(".") : [];
  return [core, pre];
}

export function compareSemver(a: string, b: string): number {
  const [pa, preA] = splitVersion(a);
  const [pb, preB] = splitVersion(b);
  const len = Math.max(pa.length, pb.length, 3);
  for (let i = 0; i < len; i++) {
    const va = pa[i] ?? 0;
    const vb = pb[i] ?? 0;
    if (va > vb) return 1;
    if (va < vb) return -1;
  }
  if (preA.length === 0 && preB.length === 0) return 0;
  if (preA.length === 0) return 1;
  if (preB.length === 0) return -1;
  const preLen = Math.max(preA.length, preB.length);
  for (let i = 0; i < preLen; i++) {
    const ia = preA[i];
    const ib = preB[i];
    if (ia === undefined) return -1;
    if (ib === undefined) return 1;
    if (ia === ib) continue;
    const numA = /^\d+$/.test(ia);
    const numB = /^\d+$/.test(ib);
    if (numA && numB) return parseInt(ia, 10) > parseInt(ib, 10) ? 1 : -1;
    if (numA !== numB) return numA ? -1 : 1;
    return ia > ib ? 1 : -1;
  }
  return 0;
}

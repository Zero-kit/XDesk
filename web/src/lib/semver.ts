import parse from "semver/functions/parse.js";

function version(value: unknown) {
  if (typeof value !== "string") return null;
  const text = value.trim().replace(/^V/, "v");
  return parse(text);
}

// For UI labels only: strip the optional v prefix and +build metadata.
// The updater and installer still receive the original version from the server.
export function displayVersion(value: unknown): string {
  return version(value)?.version ?? "";
}

export function isVersion(value: unknown): value is string {
  return version(value) !== null;
}

// Invalid reports cannot satisfy an update or trigger a newer-version prompt.
export function compareSemver(a: string, b: string): number {
  const left = version(a);
  const right = version(b);
  if (!left || !right) return NaN;
  const core = left.compareMain(right);
  if (core) return core;
  // node-semver coerces long numeric prerelease identifiers to Number when
  // comparing. Preserve the first differing identifier beyond MAX_SAFE_INTEGER.
  for (let i = 0; i < Math.min(left.prerelease.length, right.prerelease.length); i++) {
    const x = left.prerelease[i], y = right.prerelease[i];
    if (x === y) continue;
    if (typeof x === "string" && typeof y === "string" && /^\d+$/.test(x) && /^\d+$/.test(y)) {
      return BigInt(x) < BigInt(y) ? -1 : 1;
    }
    break;
  }
  return left.comparePre(right);
}

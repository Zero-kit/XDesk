import { compareSemver } from "./semver.ts";

const releaseTag = /^v\d+\.\d+\.\d+(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/;

export function normalizeReleaseSource(source: string): string | null {
  try {
    const url = new URL(source.trim());
    if (!["https:", "http:"].includes(url.protocol) || url.username || url.password || url.search || url.hash) {
      return null;
    }
    const repoPath = url.pathname.replace(/\/+$/, "");
    return repoPath ? url.origin + repoPath : null;
  } catch {
    return null;
  }
}

export function splitExternalReleaseTags(
  tags: readonly unknown[],
  known: ReadonlySet<string>,
  featured: string,
  previews: boolean,
): { newer: string[]; older: string[] } {
  const unique = new Set(tags.filter((tag): tag is string =>
    typeof tag === "string" && releaseTag.test(tag) && !known.has(tag) && (previews || !tag.includes("-")),
  ));
  const newer: string[] = [];
  const older: string[] = [];
  for (const tag of [...unique].sort((a, b) => compareSemver(b, a))) {
    (compareSemver(tag, featured) > 0 ? newer : older).push(tag);
  }
  return { newer, older };
}

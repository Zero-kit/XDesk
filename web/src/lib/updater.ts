import { tr } from "../i18n/index.ts";
import { invokeTauri, invokeTauriStrict, isTauriRuntime, localPlatform } from "./platform";
import { newerDesktopBuild } from "./desktopBuild.ts";
import { APP_VERSION, GITHUB_REPO } from "./product";

const APP_BUILD_TIME =
  typeof __XDESK_BUILD_TIME__ === "string" ? __XDESK_BUILD_TIME__ : "";

const APP_BUILD_ID =
  typeof __XDESK_BUILD_ID__ === "string" ? __XDESK_BUILD_ID__ : "";

export interface UpdateCheckResult {
  hasUpdate: boolean;
  isRebuild: boolean;
  isBuilding: boolean;
  currentVersion: string;
  latestVersion: string;
  downloadUrl: string;
  releaseUrl: string;
  publishedAt: string;
}

interface GitHubReleaseAsset {
  name: string;
  browser_download_url?: string;
  download_url?: string;
  updated_at?: string;
}

interface GitHubReleaseResponse {
  tag_name?: string;
  html_url?: string;
  release_url?: string;
  published_at?: string;
  assets?: GitHubReleaseAsset[];
}

function normalizeVersion(v: string): string {
  return v.trim().replace(/^v/i, "");
}

export function compareSemver(a: string, b: string): number {
  const pa = normalizeVersion(a)
    .split("-")[0]
    .split(".")
    .map((n) => parseInt(n, 10) || 0);
  const pb = normalizeVersion(b)
    .split("-")[0]
    .split(".")
    .map((n) => parseInt(n, 10) || 0);
  const len = Math.max(pa.length, pb.length, 3);
  for (let i = 0; i < len; i++) {
    const va = pa[i] ?? 0;
    const vb = pb[i] ?? 0;
    if (va > vb) return 1;
    if (va < vb) return -1;
  }
  return 0;
}

function pickPlatformAsset(
  assets: GitHubReleaseAsset[],
): GitHubReleaseAsset | undefined {
  const os = localPlatform();
  if (os === "windows") {
    return (
      assets.find((a) => /-setup\.exe$/i.test(a.name)) ||
      assets.find((a) => /\.msi$/i.test(a.name)) ||
      assets.find(
        (a) =>
          /^xdesk[_-].*\.exe$/i.test(a.name) &&
          !/xdesk-(server|host|viewer)/i.test(a.name),
      )
    );
  }
  if (os === "macos") {
    return assets.find((a) => /\.dmg$/i.test(a.name));
  }
  return (
    assets.find((a) => /\.AppImage$/i.test(a.name)) ||
    assets.find((a) => /\.deb$/i.test(a.name))
  );
}

export async function checkForUpdates(currentVersionOverride?: string): Promise<UpdateCheckResult> {
  let rel: GitHubReleaseResponse;
  if (isTauriRuntime()) {
    rel = await invokeTauriStrict<GitHubReleaseResponse>("check_update");
  } else {
    const controller = new AbortController();
    const timer = window.setTimeout(() => controller.abort(), 8000);
    try {
      const res = await fetch(`https://api.github.com/repos/${GITHUB_REPO}/releases/latest`, {
        headers: { Accept: "application/vnd.github+json" },
        cache: "no-store",
        signal: controller.signal,
      });
      if (!res.ok) {
        throw new Error(`HTTP ${res.status}`);
      }
      rel = (await res.json()) as GitHubReleaseResponse;
    } finally {
      window.clearTimeout(timer);
    }
  }

  const isServerCheck = Boolean(currentVersionOverride);
  const currentVersion = normalizeVersion(currentVersionOverride || APP_VERSION);
  if (!rel.tag_name?.trim()) throw new Error(tr("checkFailed"));
  const latestVersion = normalizeVersion(rel.tag_name);
  const releaseUrl =
    rel.release_url || rel.html_url || `https://github.com/${GITHUB_REPO}/releases/latest`;
  const assets = Array.isArray(rel.assets) ? rel.assets : [];
  const matched = pickPlatformAsset(assets);
  const downloadUrl =
    matched?.download_url || matched?.browser_download_url || "";
  const publishedAt = matched?.updated_at || rel.published_at || "";

  const semverCmp = compareSemver(latestVersion, currentVersion);
  const isNewerSameTagBuild = !isServerCheck && semverCmp === 0 && Boolean(matched) &&
    newerDesktopBuild(APP_BUILD_ID, APP_BUILD_TIME, publishedAt, localPlatform(), assets);

  return {
    hasUpdate: isServerCheck ? semverCmp > 0 : Boolean(matched) && (semverCmp > 0 || isNewerSameTagBuild),
    isRebuild: !isServerCheck && Boolean(matched) && semverCmp === 0 && isNewerSameTagBuild,
    isBuilding: !isServerCheck && !matched && semverCmp > 0,
    currentVersion,
    latestVersion,
    downloadUrl,
    releaseUrl,
    publishedAt,
  };
}

export interface UpdateProgress {
  stage: "downloading" | "verifying" | "installing";
  downloaded: number;
  total: number;
  pct: number;
}

export async function subscribeUpdateProgress(
  onProgress: (p: UpdateProgress) => void,
): Promise<() => void> {
  if (!isTauriRuntime()) return () => {};
  try {
    const { listen } = await import("@tauri-apps/api/event");
    const unlisten = await listen<UpdateProgress>("xdesk-update-progress", (ev) => {
      if (ev.payload) onProgress(ev.payload);
    });
    return unlisten;
  } catch {
    return () => {};
  }
}

export async function installSilentUpdate(downloadUrl: string): Promise<boolean> {
  if (isTauriRuntime()) {
    const ok = await invokeTauriStrict<boolean>("install_update", { url: downloadUrl });
    return ok === true;
  }
  return false;
}

export async function openExternalUrl(url: string): Promise<void> {
  if (isTauriRuntime()) {
    const ok = await invokeTauri<boolean>("open_external_url", { url });
    if (ok === true) return;
  }
  window.open(url, "_blank", "noopener,noreferrer");
}

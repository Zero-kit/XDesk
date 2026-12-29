import { readBrowserStorage, writeBrowserStorage } from "./browserStorage.ts";
import { desktopArch } from "./deviceOs.ts";
import { tr } from "../i18n/index.ts";
import { invokeTauri, invokeTauriStrict, isTauriRuntime, localPlatform } from "./platform.ts";
import { desktopChecksumManifest, newerDesktopBuild } from "./desktopBuild.ts";
import { APP_VERSION, GITHUB_REPO } from "./product.ts";
export { compareSemver } from "./semver.ts";
import { compareSemver, isVersion } from "./semver.ts";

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
  size?: number;
  notes?: string;
  important?: boolean;
  importantReason?: string;
  manualInstall?: boolean;
}

interface GitHubReleaseAsset {
  name: string;
  browser_download_url?: string;
  download_url?: string;
  updated_at?: string;
  size?: number;
  build_id?: string;
  state?: string;
}

interface GitHubReleaseResponse {
  manifest?: string;
  tag_name?: string;
  draft?: boolean;
  html_url?: string;
  release_url?: string;
  published_at?: string;
  notes?: string;
  important?: boolean;
  important_reason?: string;
  installer_suffix?: string;
  arch?: string;
  assets?: GitHubReleaseAsset[];
}

function normalizeVersion(v: string): string {
  return v.trim().replace(/^v/i, "");
}

function pickPlatformAsset(
  assets: GitHubReleaseAsset[],
  suffix?: string,
  architecture?: string,
): GitHubReleaseAsset | undefined {
  const os = localPlatform();
  const defaultArch = os === "macos" ? "arm64" : "amd64";
  const arch = desktopArch(architecture) || defaultArch;
  assets = assets.filter(asset => {
    if (!/^xdesk(?:[-_.]|$)/i.test(asset.name) || /^xdesk[-_](?:server|host|viewer|android)(?:[-_.]|$)/i.test(asset.name)) return false;
    const tokens = asset.name.toLowerCase().replaceAll("x86_64", "amd64").split(/[-_.]/);
    if (tokens.includes("universal")) return arch === "amd64" || arch === "arm64";
    if (tokens.some(token => ["amd64", "x64"].includes(token))) return arch === "amd64";
    if (tokens.some(token => ["arm64", "aarch64"].includes(token))) return arch === "arm64";
    if (tokens.some(token => ["x86", "i386", "i686"].includes(token))) return arch === "386";
    if (tokens.some(token => ["arm", "armhf", "riscv64"].includes(token))) {
      return tokens.includes(arch) || (arch === "arm" && tokens.includes("armhf"));
    }
    return arch === defaultArch;
  });
  if (os === "windows") {
    return (
      assets.find((a) => /-setup\.exe$/i.test(a.name)) ||
      assets.find((a) => /\.msi$/i.test(a.name))
    );
  }
  if (os === "macos") {
    return assets.find((a) => /\.dmg$/i.test(a.name));
  }
  if (suffix) return assets.find(asset => asset.name.toLowerCase().endsWith(suffix.toLowerCase()));
  return (
    assets.find((a) => /\.AppImage$/i.test(a.name)) ||
    assets.find((a) => /\.deb$/i.test(a.name))
  );
}

export type UpdateChannel = "stable" | "preview";

const updateChannelKey = "xdesk_update_channel";

export function getUpdateChannel(): UpdateChannel {
  return readBrowserStorage(updateChannelKey) === "preview"
    ? "preview" : "stable";
}

export function setUpdateChannel(channel: UpdateChannel) {
  writeBrowserStorage(updateChannelKey, channel);
}

type UpdateManifest = { schema: number; releases: GitHubReleaseResponse[] };

function manifestKey(channel: UpdateChannel) {
  return `xdesk_update_manifest:${channel}`;
}

export function cachedUpdateManifest(channel: UpdateChannel): { fetchedAt: number; manifest: UpdateManifest } | null {
  try {
    const cached = JSON.parse(localStorage.getItem(manifestKey(channel)) ?? "null");
    return Number.isFinite(cached?.fetchedAt) && cached?.manifest?.schema === 1 && Array.isArray(cached.manifest.releases) ? cached : null;
  } catch {
    return null;
  }
}

function cacheUpdateManifest(channel: UpdateChannel, input: UpdateManifest | string) {
  try {
    const manifest = typeof input === "string" ? JSON.parse(input) as UpdateManifest : input;
    if (manifest?.schema !== 1 || !Array.isArray(manifest.releases)) return;
    localStorage.setItem(manifestKey(channel), JSON.stringify({ fetchedAt: Date.now(), manifest }));
  } catch {
    // A storage quota failure must not invalidate the fresh manifest.
  }
}

export async function checkForUpdates(currentVersionOverride?: string, channelOverride?: UpdateChannel): Promise<UpdateCheckResult> {
  let rel: GitHubReleaseResponse;
  const channel = currentVersionOverride ? "stable" : channelOverride ?? getUpdateChannel();
  try {
    if (isTauriRuntime()) {
      rel = await invokeTauriStrict<GitHubReleaseResponse>("check_update", { preview: channel === "preview" });
      if (rel.manifest) cacheUpdateManifest(channel, rel.manifest);
    } else {
      const controller = new AbortController();
      const timer = window.setTimeout(() => controller.abort(), 8000);
      try {
        const [owner, repo] = GITHUB_REPO.split("/");
        const res = await fetch(`https://${owner.toLowerCase()}.github.io/${repo}/manifest-${channel}.json`, {
          headers: { Accept: "application/json" },
          signal: controller.signal,
          cache: "no-store",
        });
        if (!res.ok) {
          throw new Error(`HTTP ${res.status}`);
        }
        const manifest = await res.json() as UpdateManifest;
        const latest = manifest.schema === 1 && Array.isArray(manifest.releases)
          ? manifest.releases.filter(release => !release.draft && isVersion(release.tag_name) && (channel === "preview" || !release.tag_name.includes("-")))
            .sort((a, b) => compareSemver(b.tag_name!, a.tag_name!))[0]
          : undefined;
        if (!latest) throw new Error(tr("checkFailed"));
        cacheUpdateManifest(channel, manifest);
        rel = latest;
      } finally {
        window.clearTimeout(timer);
      }
    }
  } catch (err) {
    const cached = cachedUpdateManifest(channel);
    if (!cached?.fetchedAt) throw err;
    const date = new Date(cached.fetchedAt).toLocaleString();
    throw new Error(`${tr("checkFailed")} · ${tr("lastManifestCache", date)}`);
  }

  const isServerCheck = Boolean(currentVersionOverride);
  const currentVersion = normalizeVersion(currentVersionOverride || APP_VERSION);
  if (!isVersion(rel.tag_name) || !isVersion(currentVersionOverride || APP_VERSION)) throw new Error(tr("checkFailed"));
  const latestVersion = normalizeVersion(rel.tag_name);
  const releaseUrl =
    rel.release_url || rel.html_url || `https://github.com/${GITHUB_REPO}/releases/latest`;
  const assets = Array.isArray(rel.assets)
    ? rel.assets.filter((asset) => asset.state === undefined || asset.state === "uploaded")
    : [];
  const matched = pickPlatformAsset(assets, rel.installer_suffix, rel.arch);
  const downloadUrl =
    matched?.download_url || matched?.browser_download_url || "";
  const publishedAt = matched?.updated_at || rel.published_at || "";

  const semverCmp = compareSemver(latestVersion, currentVersion);
  const platform = localPlatform();
  const desktopReady = !isServerCheck && Boolean(downloadUrl) &&
    Boolean(desktopChecksumManifest(matched?.updated_at ?? "", platform, assets));
  const isRebuild = desktopReady && semverCmp === 0 &&
    newerDesktopBuild(APP_BUILD_ID, APP_BUILD_TIME, publishedAt, platform, assets);

  return {
    hasUpdate: isServerCheck ? semverCmp > 0 : (desktopReady && semverCmp > 0) || isRebuild,
    isRebuild,
    isBuilding: !isServerCheck && !desktopReady && semverCmp > 0,
    currentVersion,
    latestVersion,
    downloadUrl,
    releaseUrl,
    publishedAt,
    size: matched?.size,
    notes: rel.notes,
    important: rel.important === true,
    importantReason: typeof rel.important_reason === "string" ? rel.important_reason : undefined,
    manualInstall: platform === "linux" && rel.installer_suffix !== ".AppImage",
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

export async function installSilentUpdate(downloadUrl: string, channel: UpdateChannel = getUpdateChannel()): Promise<boolean> {
  if (isTauriRuntime()) {
    const ok = await invokeTauriStrict<boolean>("install_update", { url: downloadUrl, preview: channel === "preview" });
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

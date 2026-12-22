interface BuildAsset {
  name: string;
  updated_at?: string;
  build_id?: string;
  state?: string;
}

const SAME_VERSION_DELAY_MS = 10 * 60 * 1000;

export function desktopChecksumManifest(
  installerPublishedAt: string,
  platform: "windows" | "macos" | "linux",
  assets: BuildAsset[],
): BuildAsset | undefined {
  const uploaded = Date.parse(installerPublishedAt);
  return assets.find((asset) =>
    asset.name === `SHA256SUMS-${platform}.txt` &&
    (asset.state === undefined || asset.state === "uploaded") &&
    Date.parse(asset.updated_at ?? "") >= uploaded
  );
}

export function newerDesktopBuild(
  currentId: string,
  buildTime: string,
  installerPublishedAt: string,
  platform: "windows" | "macos" | "linux",
  assets: BuildAsset[],
): boolean {
  const built = Date.parse(buildTime);
  const uploaded = Date.parse(installerPublishedAt);
  if (!Number.isFinite(built) || !(uploaded > built + SAME_VERSION_DELAY_MS)) return false;
  const manifest = desktopChecksumManifest(installerPublishedAt, platform, assets);
  if (!manifest?.build_id) return false;
  return (
    /^\d+-\d+$/.test(manifest.build_id) &&
    manifest.build_id !== currentId
  );
}

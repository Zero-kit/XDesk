interface BuildAsset {
  name: string;
  updated_at?: string;
}

const SAME_VERSION_DELAY_MS = 10 * 60 * 1000;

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
  const prefix = `XDesk-build-${platform}-`;
  const currentMarker = `${prefix}${currentId}.txt`;
  // The marker is uploaded after the corresponding installer and checksums.
  // An older marker may still be visible while the next rebuild is uploading.
  const marker = assets.find(asset =>
    asset.name.startsWith(prefix) && /^\d+-\d+\.txt$/.test(asset.name.slice(prefix.length)) &&
    Date.parse(asset.updated_at ?? "") >= uploaded
  );
  return !currentId || !marker || marker.name !== currentMarker;
}

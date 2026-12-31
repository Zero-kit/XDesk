interface BuildAsset {
  name: string;
  updated_at?: string;
  build_id?: string;
  state?: string;
}

// Publication order establishes that the checksum belongs to this upload.
// Only the native updater decides whether its build number is newer.
export function desktopChecksumManifest(
  installerPublishedAt: string,
  platform: "windows" | "macos" | "linux",
  assets: BuildAsset[],
): BuildAsset | undefined {
  const uploaded = Date.parse(installerPublishedAt);
  const name = `SHA256SUMS-${platform}.txt`;
  const sorted = assets.filter(asset => asset.name === `90-${name}`);
  const candidates = sorted.length ? sorted : assets.filter(asset => asset.name === name);
  if (candidates.length !== 1) return undefined;
  const [asset] = candidates;
  return (asset.state === undefined || asset.state === "uploaded") &&
    Date.parse(asset.updated_at ?? "") >= uploaded ? asset : undefined;
}

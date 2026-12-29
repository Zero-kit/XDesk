export function installerInventory(version) {
  return {
    version, source: "local",
    installers: [["Windows", "x64-setup.exe"], ["macOS", "aarch64.dmg"], ["Linux", "amd64.deb"]].map(([os, suffix]) =>
      ({ os, name: "XDesk_" + version + "_" + suffix, size: 23592001, sha256: "a".repeat(64) })),
  };
}

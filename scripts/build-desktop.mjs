// Tauri runs this hook from client/. Resolve every project path from the script
// so the same build also works when invoked from the repository root.
import { execFileSync, execSync } from "node:child_process";
import { copyFileSync, existsSync, mkdirSync, readFileSync, rmSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../", import.meta.url));
const tauri = join(root, "client", "src-tauri");
const server = join(root, "server");
const resources = join(tauri, "target", "xdesk-sidecars");
const target = process.env.TAURI_ENV_TARGET_TRIPLE;
const platform = process.env.TAURI_ENV_PLATFORM || process.platform;
const arch = target?.split("-")[0] || process.env.TAURI_ENV_ARCH || process.arch;
const GOOS = { windows: "windows", win32: "windows", macos: "darwin", darwin: "darwin", linux: "linux" }[platform];
const GOARCH = { x86_64: "amd64", x64: "amd64", aarch64: "arm64", arm64: "arm64" }[arch];
if (!GOOS || !GOARCH) throw new Error(`Unsupported desktop target: ${target || platform + "/" + arch}`);

if (process.env.XDESK_PREBUILT_WEB !== "1") {
  const env = { ...process.env };
  if (!env.VITE_SERVER_URL && env.XDESK_SERVER_URL) env.VITE_SERVER_URL = env.XDESK_SERVER_URL;
  execSync("npm run build", { cwd: join(root, "web"), env, stdio: "inherit" });
}
if (!existsSync(join(server, "internal", "webui", "dist", "index.html"))) {
  throw new Error("Missing XDesk Web frontend");
}

const windows = GOOS === "windows";
const env = { ...process.env, GOOS, GOARCH, CGO_ENABLED: windows ? "0" : "1" };
let viewerFlags = windows ? "-H=windowsgui" : "";
if (GOOS === "darwin") {
  const config = JSON.parse(readFileSync(join(tauri, "tauri.conf.json"), "utf8"));
  const minimum = config.bundle.macOS.minimumSystemVersion;
  env.MACOSX_DEPLOYMENT_TARGET = minimum;
  // The pinned release toolchain still supports macOS 12.
  const toolchain = readFileSync(join(server, "go.mod"), "utf8").match(/^toolchain (go[\d.]+)$/m)?.[1];
  if (!toolchain) throw new Error("Missing release Go toolchain in server/go.mod");
  env.GOTOOLCHAIN ||= toolchain;
  for (const key of ["CGO_CFLAGS", "CGO_LDFLAGS"]) {
    env[key] = `${env[key] || "-O2 -g"} -mmacosx-version-min=${minimum}`;
  }
  const plist = join(server, "cmd", "xdesk-viewer", "Info.plist");
  viewerFlags = `-extldflags '"-Wl,-sectcreate,__TEXT,__info_plist,${plist}"'`;
}

// Tauri maps only this generated directory to the resource root. Never include
// previous platforms' executables, debug copies, or files matched by a glob.
rmSync(resources, { recursive: true, force: true });
mkdirSync(resources, { recursive: true });
for (const name of ["xdesk-host", "xdesk-viewer"]) {
  const output = join(resources, name + (windows ? ".exe" : ""));
  const flags = name === "xdesk-viewer" && viewerFlags ? "-s -w " + viewerFlags : "-s -w";
  console.log(`Building ${name} for ${GOOS}/${GOARCH}`);
  execFileSync("go", ["build", "-ldflags", flags, "-o", output, "./cmd/" + name],
    { cwd: server, env, stdio: "inherit" });
}
if (windows && process.env.XDESK_BUNDLE_FFMPEG) {
  copyFileSync(process.env.XDESK_BUNDLE_FFMPEG, join(resources, "ffmpeg.exe"));
}

// Build a local macOS app without modifying the installed Electron binary.
// Use a real certificate when available so the Keychain trusts rebuilds.
const { execFileSync } = require("node:child_process");
const {
  copyFileSync, existsSync, mkdirSync, mkdtempSync, readdirSync, renameSync, rmSync,
  writeFileSync,
} = require("node:fs");
const { dirname, join, resolve } = require("node:path");
const { installMacAppIcon } = require("./mac-app-icon.cjs");
const { findSigningIdentity } = require("./mac-signing.cjs");
const { writeAppInfoPlistLocalizations } = require("./mac-info-plist.cjs");

if (process.platform !== "darwin") throw Error("package:mac 必须在 macOS 上运行");
const desktop = resolve(__dirname, "..");
const root = resolve(desktop, "../..");
const web = join(root, "apps/web");
const pkg = require("../package.json");
const executable = "Skiff";
const englishDisplayName = "PaiCo";
const output = join(desktop, "dist-app");
const destination = join(output, pkg.productName + ".app");
const identity = findSigningIdentity();
console.log("macOS 签名：" + (identity.hash === "-" ? "ad-hoc" : "codesign"));
if (identity.hash === "-")
  console.warn("无持久钥匙串会话：ad-hoc 签名应用仅保存本次运行的登录会话。");
const run = (program, args, options = {}) =>
  execFileSync(program, args, { stdio: "inherit", cwd: desktop, ...options });

run("npm", ["run", "build"]);
// Always rebuild the shared Web UI for the real gateway, never ship a preview.
const { loadBuildConfig } = require("../dist/server-settings");
const buildConfig = loadBuildConfig(false);
const { gateway_origin: baseUrl, oidc_client_id: clientId, apple_bundle_id: bundleId } = buildConfig;
if (!existsSync(join(web, "node_modules/.bin/vite")))
  run("npm", ["ci"], { cwd: web });
run("npm", ["run", "build"], {
  cwd: web, env: {
    ...process.env,
    VITE_MODE: "remote",
    VITE_API_BASE: "/",
    VITE_BASE_PATH: "/",
    // Bundled pages are served from the desktop's loopback relay; their
    // initial gateway/OIDC defaults match the fixed packaged main process.
    VITE_GATEWAY_URL: baseUrl,
    VITE_OIDC_CLIENT_ID: clientId,
    VITE_OIDC_REDIRECT_URI: baseUrl + "/skiff/callback",
    VITE_OIDC_RESOURCE: baseUrl + "/api/skiff",
  },
});
mkdirSync(output, { recursive: true });
const stage = mkdtempSync(join(output, ".stage-"));
try {
  const app = join(stage, pkg.productName + ".app");
  const contents = join(app, "Contents");
  const resources = join(contents, "Resources");
  const frameworks = join(contents, "Frameworks");
  const appRoot = join(resources, "app");
  const copy = (from, to) => run("/usr/bin/ditto", [from, to]);
  const plist = join(contents, "Info.plist");
  const set = (file, key, value) => run("/usr/bin/plutil", ["-replace", key, "-string", value, file]);
  const sign = (path, deep = false) => run("/usr/bin/codesign", [
    "--force", ...(deep ? ["--deep"] : []), "--sign", identity.hash, "--timestamp=none", path,
  ]);

  // require("electron") also downloads the matching release on first use.
  const electronApp = resolve(dirname(require("electron")), "../..");
  copy(electronApp, app);
  renameSync(join(contents, "MacOS/Electron"), join(contents, "MacOS", executable));
  for (const [key, value] of Object.entries({
    CFBundleDisplayName: pkg.productName,
    CFBundleName: pkg.productName,
    CFBundleIdentifier: bundleId,
    CFBundleExecutable: executable,
    CFBundleShortVersionString: pkg.version,
    CFBundleVersion: pkg.version,
    LSApplicationCategoryType: "public.app-category.productivity",
  })) set(plist, key, value);
  run("/usr/bin/plutil", ["-remove", "ElectronAsarIntegrity", plist]);
  run("/usr/bin/plutil", ["-replace", "CFBundleDevelopmentRegion", "-string", "zh-Hans", plist]);
  writeAppInfoPlistLocalizations(plist, resources, pkg.productName, englishDisplayName, set);

  // Electron resolves helper executables from the unlocalized CFBundleName.
  for (const folder of readdirSync(frameworks).filter((name) => /^Electron Helper.*\.app$/.test(name))) {
    const oldName = folder.slice(0, -4);
    const newName = oldName.replace(/^Electron/, pkg.productName);
    const kind = /\((.+)\)/.exec(newName)?.[1];
    const helper = join(frameworks, newName + ".app");
    renameSync(join(frameworks, folder), helper);
    const helperContents = join(helper, "Contents");
    const helperPlist = join(helperContents, "Info.plist");
    renameSync(join(helperContents, "MacOS", oldName), join(helperContents, "MacOS", newName));
    set(helperPlist, "CFBundleName", newName);
    set(helperPlist, "CFBundleExecutable", newName);
    set(helperPlist, "CFBundleIdentifier", bundleId + ".helper" + (kind ? "." + kind.toLowerCase() : ""));
    sign(helper);
  }
  // The downloaded Electron release has linker-signed binaries, but not
  // sealed framework bundles. Seal these before signing the enclosing app.
  for (const folder of readdirSync(frameworks).filter((name) => name.endsWith(".framework")))
    sign(join(frameworks, folder), true);

  rmSync(join(resources, "default_app.asar"), { force: true });
  rmSync(join(resources, "electron.icns"), { force: true });
  installMacAppIcon(stage, contents, join(desktop,"assets"));
  // This manifest is sealed by the app signature and ties the Chromium and
  // encrypted session namespace to the same signing identity across builds.
  writeFileSync(join(resources, "skiff-signing.json"), JSON.stringify({
    certificate: identity.hash === "-" ? null : identity.hash,
  }));
  writeFileSync(join(resources, "skiff-build-config.json"), JSON.stringify(buildConfig));
  mkdirSync(appRoot);
  for (const file of ["package.json", "package-lock.json"])
    copyFileSync(join(desktop, file), join(appRoot, file));
  copy(join(desktop, "dist"), join(appRoot, "dist"));
  copy(join(desktop, "assets"), join(appRoot, "assets"));
  copy(join(web, "dist"), join(resources, "web"));
  run("npm", ["ci", "--omit=dev"], { cwd: appRoot });
  run("go", ["build", "-o", join(resources, "node-runner"), "./node-runner"], { cwd: root });

  // Finder-launched apps do not inherit a Homebrew Node installation's PATH.
  // Use Electron's own Node runtime for the existing built-in Pi CLI.
  mkdirSync(join(appRoot, "bin"));
  writeFileSync(join(appRoot, "bin/pi"), [
    "#!/bin/sh",
    'APP_ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"',
    'exec env ELECTRON_RUN_AS_NODE=1 "$APP_ROOT/../../MacOS/Skiff" "$APP_ROOT/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js" "$@"',
    "",
  ].join("\n"), { mode: 0o755 });
  sign(join(resources, "node-runner"));
  sign(app);
  run("/usr/bin/codesign", ["--verify", "--deep", "--strict", app]);
  run("/usr/bin/plutil", ["-lint", plist]);

  // Publish only after successful build and validation.
  rmSync(destination, { recursive: true, force: true });
  renameSync(app, destination);
  console.log("打包完成：" + destination);
  console.log("启动：open " + JSON.stringify(destination));
} finally {
  rmSync(stage, { recursive: true, force: true });
}

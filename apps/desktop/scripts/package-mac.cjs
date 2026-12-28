// Build a local macOS app without modifying the installed Electron binary.
// Use a real certificate when available so the Keychain trusts rebuilds.
const { execFileSync } = require("node:child_process");
const {
  copyFileSync, mkdirSync, mkdtempSync, readdirSync, renameSync, rmSync,
  writeFileSync,
} = require("node:fs");
const { dirname, join, resolve } = require("node:path");
const { installMacAppIcon } = require("./mac-app-icon.cjs");
const { findSigningIdentity } = require("./mac-signing.cjs");
const { writeAppInfoPlistLocalizations } = require("./mac-info-plist.cjs");

if (process.platform !== "darwin") throw Error("package:mac 必须在 macOS 上运行");
const { desktop, root, web, buildDesktop, bundleHost } = require("./package-build.cjs");
const pkg = require("../package.json");
const executable = "Skiff";
const englishDisplayName = "PaiCo";
const arch = process.env.PAICO_MAC_ARCH ?? process.arch;
if (!["x64", "arm64"].includes(arch)) throw Error("PAICO_MAC_ARCH 仅支持 x64 或 arm64");
const cross = arch !== process.arch;
const notarize = process.argv.includes("--notarize");
const distribution = notarize || process.argv.includes("--distribution");
const profile = process.env.PAICO_NOTARY_PROFILE;
if (notarize && !profile?.trim()) throw Error("公证需要 PAICO_NOTARY_PROFILE 钥匙串配置");
const output = join(desktop, "dist-app", distribution || cross ? arch : "");
const destination = join(output, pkg.productName + ".app");
const identity = findSigningIdentity();
if (distribution && !identity.name.startsWith("Developer ID Application:"))
  throw Error("正式打包需要 Developer ID Application 签名身份");
console.log("macOS 签名：" + (identity.hash === "-" ? "ad-hoc" : "codesign"));
if (identity.hash === "-")
  console.warn("无持久钥匙串会话：ad-hoc 签名应用仅保存本次运行的登录会话。");
const run = (program, args, options = {}) =>
  execFileSync(program, args, { stdio: "inherit", cwd: desktop, ...options });

const buildConfig = buildDesktop();
const bundleId = buildConfig.apple_bundle_id;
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
  const sign = (path, entitlements) => run("/usr/bin/codesign", [
    "--force", "--sign", identity.hash,
    ...(distribution ? ["--timestamp", "--options", "runtime"] : ["--timestamp=none"]),
    ...(distribution && entitlements ? ["--entitlements", join(__dirname, entitlements)] : []), path,
  ]);

  let nodeSource = process.execPath;
  if (cross) {
    const download = (url, checksum) => {
      const file = join(stage, url.split("/").pop());
      run("/usr/bin/curl", ["-q", "-fsSL", "--proto", "=https", "--retry", "2", "--max-time", "600", "-o", file, url]);
      if (execFileSync("/usr/bin/shasum", ["-a", "256", file], { encoding: "utf8" }).split(" ")[0] !== checksum)
        throw Error("SHA-256 校验失败：" + file);
      return file;
    };
    const version = pkg.devDependencies.electron;
    const zip = `electron-v${version}-darwin-${arch}.zip`;
    const archive = download(`https://github.com/electron/electron/releases/download/v${version}/${zip}`,
      require("electron/checksums.json")[zip]);
    run("/usr/bin/ditto", ["-x", "-k", archive, stage]);
    renameSync(join(stage, "Electron.app"), app);
    const nodeDir = `node-v24.15.0-darwin-${arch}`;
    const tar = download(`https://nodejs.org/dist/v24.15.0/${nodeDir}.tar.gz`, arch === "arm64"
      ? "372331b969779ab5d15b949884fc6eaf88d5afe87bde8ba881d6400b9100ffc4"
      : "ffd5ee293467927f3ee731a553eb88fd1f48cf74eebc2d74a6babe4af228673b");
    nodeSource = join(stage, nodeDir, "bin/node");
    run("/usr/bin/tar", ["-xzf", tar, "-C", stage, nodeDir + "/bin/node"]);
  } else {
    copy(resolve(dirname(require("electron")), "../.."), app);
  }
  renameSync(join(contents, "MacOS/Electron"), join(contents, "MacOS", executable));
  for (const [key, value] of Object.entries({
    CFBundleDisplayName: pkg.productName,
    CFBundleName: pkg.productName,
    CFBundleIdentifier: bundleId,
    CFBundleExecutable: executable,
    CFBundleShortVersionString: pkg.version,
    CFBundleVersion: String(pkg.build_number),
    LSApplicationCategoryType: "public.app-category.productivity",
  })) set(plist, key, value);
  run("/usr/bin/plutil", ["-replace", "CFBundleURLTypes", "-json",
    JSON.stringify([{CFBundleURLName: bundleId, CFBundleURLSchemes: ["skiff"]}]), plist]);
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
    sign(helper, !kind || kind === "Renderer" ? "mac-jit.plist" : undefined);
  }
  // Sign nested binaries before sealing their containing frameworks.
  sign(join(frameworks, "Squirrel.framework/Versions/A/Resources/ShipIt"));
  const electron = join(frameworks, "Electron Framework.framework/Versions/A");
  for (const dir of ["Libraries", "Helpers"])
    for (const file of readdirSync(join(electron, dir)))
      if (dir === "Helpers" || file.endsWith(".dylib")) sign(join(electron, dir, file));
  for (const folder of readdirSync(frameworks).filter((name) => name.endsWith(".framework")))
    sign(join(frameworks, folder));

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
  mkdirSync(join(appRoot, "assets"));
  for (const name of ["icon-light.png", "icon-dark.png", "trayTemplate.png", "trayTemplate@2x.png"])
    copyFileSync(join(desktop, "assets", name), join(appRoot, "assets", name));
  copy(join(web, "dist"), join(resources, "web"));
  run("npm", ["ci", "--omit=dev"], { cwd: appRoot });
  run("go", ["build", "-o", join(resources, "node-runner"), "./node-runner"], {
    cwd: root, env: { ...process.env, GOOS: "darwin", GOARCH: arch === "x64" ? "amd64" : arch,
      ...(cross ? { CGO_ENABLED: "0" } : {}) },
  });

  const node = bundleHost(resources, false, nodeSource);
  if (distribution || cross) {
    for (const file of [join(contents, "MacOS", executable), node, join(resources, "node-runner")])
      run("/usr/bin/lipo", [file, "-verify_arch", arch === "x64" ? "x86_64" : arch]);
  }
  // Intel Node 24 uses executable pages outside MAP_JIT. Limit this exception to Node.
  sign(node, arch === "x64" ? "mac-node-x64.plist" : "mac-jit.plist");
  if (distribution && !cross) run(node, [join(resources, "runtime/bot-runtime/host.mjs"), "--check"]);
  sign(join(resources, "node-runner"));
  sign(app, "mac-jit.plist");
  run("/usr/bin/codesign", ["--verify", "--deep", "--strict", app]);
  run("/usr/bin/plutil", ["-lint", plist]);

  // AppleDouble sidecars next to framework symlinks break strict code signing on extraction.
  const archiveApp = (source, zip) => run("/usr/bin/ditto", [
    "-c", "-k", "--norsrc", "--noextattr", "--noacl", "--keepParent", source, zip,
  ]);
  if (notarize) {
    const upload = join(stage, "PaiCo.zip");
    archiveApp(app, upload);
    const result = execFileSync("xcrun", ["notarytool", "submit", upload, "--keychain-profile", profile,
      "--wait", "--output-format", "json"], { encoding: "utf8" });
    if (JSON.parse(result).status !== "Accepted") throw Error("Apple 未通过公证");
    run("xcrun", ["stapler", "staple", app]);
    run("xcrun", ["stapler", "validate", app]);
    run("/usr/sbin/spctl", ["--assess", "--type", "execute", app]);
  }

  // Publish only after successful build and validation.
  rmSync(destination, { recursive: true, force: true });
  renameSync(app, destination);
  const release = resolve(process.env.PAICO_RELEASE_DIR || join(desktop, "release", notarize ? "notarized" : distribution ? "signed" : ""));
  mkdirSync(release, { recursive: true });
  const archive = join(release, `PaiCo-${pkg.version}-macOS-${arch}.zip`);
  archiveApp(destination, archive);
  console.log("打包完成：" + archive);
  if (cross) console.log("未运行目标架构应用，须在对应 Mac 验证启动");
  else console.log("启动：open " + JSON.stringify(destination));
} finally {
  rmSync(stage, { recursive: true, force: true });
}

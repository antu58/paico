const { execFileSync } = require("node:child_process");
const { cpSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } = require("node:fs");
const { dirname, join, resolve } = require("node:path");
const { desktop, root, web, npm, buildDesktop, bundleHost } = require("./package-build.cjs");
const pkg = require("../package.json");

function releasePath(env) {
  const version = env.PAICO_PACKAGE_VERSION || pkg.version;
  if (!/^[A-Za-z0-9][A-Za-z0-9.+_-]*$/.test(version)) throw Error("PAICO_PACKAGE_VERSION 无效");
  return resolve(env.PAICO_RELEASE_DIR || join(desktop, "release"), `PaiCo-${version}-Windows-x64.zip`);
}

function python(args, cwd) {
  return execFileSync(process.platform === "win32" ? "python" : "python3", ["-I", ...args], {
    cwd, encoding: "utf8",
  });
}

async function electronZip() {
  const { downloadArtifact, initializeProxy } = require("@electron/get");
  if (!(process.env.HTTPS_PROXY || process.env.https_proxy || process.env.HTTP_PROXY || process.env.http_proxy)) {
    const proxy = python(["-c", "from urllib.request import getproxies; p = getproxies(); print(p.get('https') or p.get('http') or '')"]).trim();
    if (proxy) process.env.HTTPS_PROXY = proxy;
  }
  initializeProxy();
  return downloadArtifact({
    version: pkg.devDependencies.electron, artifactName: "electron", platform: "win32", arch: "x64",
    cacheRoot: process.env.electron_config_cache,
    // Electron ships its release SHASUMS256 in npm. Verify cache hits offline too.
    checksums: require("electron/checksums.json"),
  });
}

// Explorer uses the EXE resource, independently of Electron's window and tray icons.
function installWindowsIcon(executable) {
  const { NtExecutable, NtExecutableResource, Resource, Data } = require("resedit");
  const exe = NtExecutable.from(readFileSync(executable));
  const resources = NtExecutableResource.from(exe);
  const groups = Resource.IconGroupEntry.fromEntries(resources.entries);
  if (groups.length !== 1) throw Error("Expected one Electron application icon group");
  const { id, lang } = groups[0];
  const icons = Data.IconFile.from(readFileSync(join(desktop, "assets/icon-light.ico"))).icons;
  Resource.IconGroupEntry.replaceIconsForResource(resources.entries, id, lang, icons.map(icon => icon.data));
  resources.outputResource(exe);
  writeFileSync(executable, Buffer.from(exe.generate()));
}

function verifyEntries(entries) {
  const files = new Set(entries);
  for (const file of [
    "PaiCo.exe", "resources/node-runner.exe", "resources/node.exe", "resources/runtime/bot-runtime/host.mjs", "resources/runtime/bot-runtime/actions/catalog.json", "resources/skiff-build-config.json", "resources/web/index.html",
    "resources/app/package.json", "resources/app/package-lock.json", "resources/app/dist/main.js",
    "resources/app/dist/preload.js", "resources/app/assets/icon-light.ico", "resources/app/assets/icon-dark.ico",
  ]) {
    if (!files.has("PaiCo/" + file)) throw Error(`Windows 包缺少 ${file}`);
  }
  const unwanted = /\/(?:electron\.exe|default_app\.asar|skiff\.local\.json|builtin-pi|pi-coding-agent|pi-agent-core|pi-ai)(?:[./]|$)|\.node$/i;
  for (const file of entries) {
    if (!file.startsWith("PaiCo/") || file.includes("\\") || file.includes("//") ||
        /\/(?:\.|__MACOSX|Thumbs\.db|__pycache__)/i.test(file) || unwanted.test(file))
      throw Error(`Windows 包含多余文件：${file}`);
  }
}

function archive(stage) {
  const entries = python(["-c", `
import json, pathlib, zipfile
with zipfile.ZipFile('release.zip', 'x', zipfile.ZIP_DEFLATED) as out:
    for path in sorted(pathlib.Path('PaiCo').rglob('*')):
        if any(p.startswith('.') or p in ('__MACOSX', 'Thumbs.db', '__pycache__') for p in path.parts):
            continue
        if path.is_symlink():
            raise ValueError(path)
        if path.is_file():
            out.write(path, path.as_posix())
with zipfile.ZipFile('release.zip') as result:
    bad = result.testzip()
    if bad:
        raise ValueError(bad)
    print(json.dumps(result.namelist()))
`], stage);
  verifyEntries(JSON.parse(entries));
  return join(stage, "release.zip");
}

async function main() {
  const destination = releasePath(process.env);
  const config = buildDesktop();
  const zip = await electronZip();
  const output = dirname(destination);
  mkdirSync(output, { recursive: true });
  const stage = mkdtempSync(join(output, ".stage-"));
  try {
    const app = join(stage, "PaiCo");
    const resources = join(app, "resources");
    const appRoot = join(resources, "app");
    python(["-m", "zipfile", "-e", zip, app]);
    renameSync(join(app, "electron.exe"), join(app, "PaiCo.exe"));
    installWindowsIcon(join(app, "PaiCo.exe"));
    rmSync(join(resources, "default_app.asar"), { force: true });
    writeFileSync(join(resources, "skiff-build-config.json"), JSON.stringify({
      ...config, version: pkg.version, build_number: pkg.build_number,
    }));
    mkdirSync(appRoot);
    for (const file of ["package.json", "package-lock.json", "dist", "assets"])
      cpSync(join(desktop, file), join(appRoot, file), { recursive: true });
    npm(["ci", "--omit=dev", "--ignore-scripts"], appRoot);
    cpSync(join(web, "dist"), join(resources, "web"), { recursive: true });
    execFileSync("go", ["build", "-trimpath", "-o", join(resources, "node-runner.exe"), "./node-runner"], {
      cwd: root, stdio: "inherit", env: { ...process.env, GOOS: "windows", GOARCH: "amd64", CGO_ENABLED: "0" },
    });
    bundleHost(resources, true);
    renameSync(archive(stage), destination);
    console.log("打包完成：" + destination);
  } finally {
    rmSync(stage, { recursive: true, force: true, maxRetries: 3 });
  }
}

module.exports = { releasePath, verifyEntries, installWindowsIcon };
if (require.main === module) main().catch(error => {
  console.error(error.response ? `Electron 下载失败：HTTP ${error.response.status}` : error.message);
  process.exitCode = 1;
});

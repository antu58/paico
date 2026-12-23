import { execFile, spawn } from "node:child_process";
import { once } from "node:events";
import { access, lstat, mkdtemp, readFile, readdir, rm } from "node:fs/promises";
import { constants, writeFileSync } from "node:fs";
import { basename, dirname, join, resolve } from "node:path";
import { promisify } from "node:util";

const run = promisify(execFile);
export type Build = { version: string; build_number: number };
export type InstallTarget = { packaged: boolean; exe: string; bundleId: string; userData?: string };

// The helper, not the new process, owns both the deadline and the backup.
export function updateHealthy(connected: boolean) {
  const stage = process.env.PAICO_HEALTH_STAGE;
  if (!stage || !/^\.paico-update-[a-zA-Z0-9]{6}$/.test(stage) || (!connected && process.env.PAICO_WAIT_NODE === "1")) return;
  delete process.env.PAICO_HEALTH_STAGE;
  const root = process.platform === "darwin" ? resolve(dirname(process.execPath), "../../..") : dirname(process.execPath);
  try { writeFileSync(join(root, stage, "healthy"), String(process.pid), {flag:"wx", mode:0o600}); }
  catch { /* A missing receipt is a failed health check. */ }
}

export const macHelper = `set -eu
pid=$1; target=$2; source=$3; stage=$4; download=$5
backup="$stage/previous"
exe="$target/Contents/MacOS/$6"
shift 6
i=0
while kill -0 "$pid" 2>/dev/null; do
  [ "$i" -lt 150 ] || exit 1
  sleep 0.2; i=$((i+1))
done
if mv "$target" "$backup"; then
  if mv "$source" "$target"; then
    PAICO_HEALTH_STAGE="$(basename "$stage")" "$exe" "$@" &
    child=$!
    i=0
    while kill -0 "$child" 2>/dev/null && [ "$i" -lt 450 ]; do
      if [ -f "$stage/healthy" ] && [ "$(cat "$stage/healthy")" = "$child" ]; then
        rm -rf "$stage" "$download"
        exit 0
      fi
      sleep 0.2; i=$((i+1))
    done
    kill -TERM "$child" 2>/dev/null || :
    sleep 1
    kill -KILL "$child" 2>/dev/null || :
    wait "$child" 2>/dev/null || :
    mv "$target" "$source"
  fi
  mv "$backup" "$target"
fi
rm -rf "$stage" "$download"
"$exe" "$@" &
exit 1`;

// Only swap shipped program entries. A portable install can share its parent with other files.
export const windowsHelper = String.raw`$ErrorActionPreference = 'Stop'
$target = $env:PAICO_TARGET
$source = $env:PAICO_SOURCE
$backup = Join-Path $env:PAICO_STAGE 'previous'
$runner = Join-Path $target 'resources\node-runner.exe'
$deadline = (Get-Date).AddSeconds(30)
while ((Get-Process -Id $env:PAICO_PID -ErrorAction SilentlyContinue) -or
       (Get-Process -Name node-runner -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $runner })) {
  if ((Get-Date) -ge $deadline) { exit 1 }
  Start-Sleep -Milliseconds 200
}
[IO.Directory]::CreateDirectory($backup) | Out-Null
$installed = @()
$exe = Join-Path $target 'PaiCo.exe'
$launch = @{ FilePath=$exe; WorkingDirectory=$target }
if ($env:PAICO_USER_DATA) { $launch.ArgumentList = '--user-data-dir="' + $env:PAICO_USER_DATA + '"' }
try {
  foreach ($item in Get-ChildItem -LiteralPath $source -Force) {
    $dest = Join-Path $target $item.Name
    if (Test-Path -LiteralPath $dest) {
      if ((Get-Item -LiteralPath $dest -Force).PSIsContainer -ne $item.PSIsContainer) { throw 'Invalid install directory' }
      Move-Item -LiteralPath $dest -Destination $backup
    }
    Move-Item -LiteralPath $item.FullName -Destination $target
    $installed += $dest
  }
  $env:PAICO_HEALTH_STAGE = Split-Path $env:PAICO_STAGE -Leaf
  $marker = Join-Path $env:PAICO_STAGE 'healthy'
  $child = Start-Process @launch -PassThru
  $deadline = (Get-Date).AddSeconds(90)
  while (!$child.HasExited -and (Get-Date) -lt $deadline) {
    if ((Test-Path -LiteralPath $marker) -and (Get-Content -LiteralPath $marker -Raw) -eq "$($child.Id)") { break }
    Start-Sleep -Milliseconds 200
  }
  if ($child.HasExited -or (Get-Date) -ge $deadline) { throw 'Update health check failed' }
} catch {
  Remove-Item Env:PAICO_HEALTH_STAGE -ErrorAction SilentlyContinue
  if ($child -and !$child.HasExited) {
    & taskkill.exe /PID $child.Id /T /F | Out-Null
    $child.WaitForExit(5000) | Out-Null
  }
  foreach ($dest in $installed) { Move-Item -LiteralPath $dest -Destination $source }
  Get-ChildItem -LiteralPath $backup -Force | Move-Item -Destination $target
  Remove-Item -LiteralPath $env:PAICO_STAGE,$env:PAICO_DOWNLOAD -Recurse -Force
  Start-Process @launch
  exit 1
}
Remove-Item -LiteralPath $env:PAICO_STAGE,$env:PAICO_DOWNLOAD -Recurse -Force`;

function powershell(command: string) {
  return ["-NoProfile", "-NonInteractive", "-Command", command];
}
const ps = () => join(process.env.SystemRoot!, "System32/WindowsPowerShell/v1.0/powershell.exe");

// A portable unsigned copy has no trusted signer to match against the downloaded package.
export async function canInstallArchive(packaged: boolean, mockKeychain: boolean) {
  if (!packaged) return false;
  if (process.platform === "darwin") return !mockKeychain;
  if (process.platform !== "win32" || process.arch !== "x64") return false;
  try {
    await run(ps(), powershell("if ((Get-AuthenticodeSignature -LiteralPath $env:PAICO_EXE).Status -ne 'Valid') { exit 1 }"),
      { windowsHide: true, timeout: 10000, env: { ...process.env, PAICO_EXE: process.execPath } });
    return true;
  } catch { return false; }
}

async function verifyMac(source: string, target: string, current: InstallTarget, build: Build) {
  const { stdout } = await run("/usr/bin/plutil", ["-convert", "json", "-o", "-", join(source, "Contents/Info.plist")]);
  const plist = JSON.parse(stdout);
  if (plist.CFBundleIdentifier !== current.bundleId || plist.CFBundleShortVersionString !== build.version ||
      plist.CFBundleVersion !== String(build.build_number)) throw Error("identity");
  await run("/usr/bin/codesign", ["--verify", "--deep", "--strict", source]);
  if (!current.packaged) return;
  const { stdout: identifier } = await run("/usr/bin/plutil", ["-extract", "CFBundleIdentifier", "raw", join(target, "Contents/Info.plist")]);
  if (identifier.trim() !== plist.CFBundleIdentifier) throw Error("identity");
  const team = async (path: string) => {
    const { stderr } = await run("/usr/bin/codesign", ["-dv", "--verbose=4", path]);
    const id = /^TeamIdentifier=(.+)$/m.exec(stderr)?.[1];
    if (!id) throw Error("identity");
    return id;
  };
  const previous = await team(target);
  if (previous === "not set" || previous !== await team(source)) throw Error("identity");
  const certificate = async (path: string) =>
    JSON.parse(await readFile(join(path, "Contents/Resources/skiff-signing.json"), "utf8")).certificate;
  const fingerprint = await certificate(target);
  if (!/^[a-f0-9]{40}$/i.test(fingerprint) || fingerprint !== await certificate(source)) throw Error("identity");
  await run("/usr/bin/codesign", ["--verify", '-R=certificate leaf = H"' + fingerprint + '"', source]);
}

export async function windowsSource(stage: string, build: Build) {
  const entries = await readdir(stage, { withFileTypes: true });
  const source = entries.length === 1 && entries[0].isDirectory() ? join(stage, entries[0].name) : stage;
  for (const path of ["PaiCo.exe", "resources/node-runner.exe"]) {
    if (!(await lstat(join(source, path))).isFile()) throw Error("identity");
  }
  const pkg = JSON.parse(await readFile(join(source, "resources/app/package.json"), "utf8"));
  if (pkg.name !== "@paico/desktop" || pkg.version !== build.version || pkg.build_number !== build.build_number)
    throw Error("identity");
  for (const entry of await readdir(source, { withFileTypes: true })) {
    const program = entry.isDirectory() ? ["resources", "locales"].includes(entry.name)
      : entry.isFile() && /^(PaiCo\.exe|LICENSE|LICENSES\.chromium\.html|version|vk_swiftshader_icd\.json|[\w.-]+\.(dll|pak|bin|dat))$/i.test(entry.name);
    if (!program) throw Error("identity");
  }
  return source;
}

export async function installArchive(zip: string, build: Build, current: InstallTarget, drain?: () => Promise<boolean>) {
  const mac = process.platform === "darwin";
  const target = mac ? resolve(dirname(current.exe), "../..") : dirname(current.exe);
  if (current.packaged) {
    if (mac ? !target.endsWith(".app") || target.includes("/AppTranslocation/") : basename(current.exe).toLowerCase() !== "paico.exe")
      throw Error("readonly");
    await access(mac ? dirname(target) : target, constants.W_OK).catch(() => { throw Error("readonly"); });
  }
  const download = dirname(zip);
  const parent = current.packaged ? (mac ? dirname(target) : target) : download;
  const stage = await mkdtemp(join(parent, ".paico-update-")).catch(() => { throw Error("readonly"); });
  const unpack = join(stage, "unpack");
  try {
    let source: string;
    if (mac) {
      await run("/usr/bin/ditto", ["-xk", zip, unpack]);
      const apps = (await readdir(unpack, { withFileTypes: true })).filter(e => e.isDirectory() && e.name.endsWith(".app"));
      if (apps.length !== 1) throw Error("identity");
      source = join(unpack, apps[0].name);
      await verifyMac(source, target, current, build).catch(() => { throw Error("identity"); });
    } else {
      await run(ps(), powershell("$ErrorActionPreference='Stop'; Expand-Archive -LiteralPath $env:PAICO_ZIP -DestinationPath $env:PAICO_UNPACK"),
        { windowsHide: true, env: { ...process.env, PAICO_ZIP: zip, PAICO_UNPACK: unpack } });
      source = await windowsSource(unpack, build);
      if (current.packaged) await run(ps(), powershell(String.raw`
        $ErrorActionPreference='Stop'
        $installed = Get-AuthenticodeSignature -LiteralPath $env:PAICO_EXE
        if ($installed.Status -ne 'Valid') { throw 'Unsigned install' }
        foreach ($file in 'PaiCo.exe','resources\node-runner.exe','resources\paico.cat') {
          $next = Get-AuthenticodeSignature -LiteralPath (Join-Path $env:PAICO_SOURCE $file)
          if ($next.Status -ne 'Valid' -or $next.SignerCertificate.Thumbprint -ne $installed.SignerCertificate.Thumbprint) { throw 'Invalid signer' }
        }
        $catalog = Join-Path $env:PAICO_STAGE 'paico.cat'
        Move-Item -LiteralPath (Join-Path $env:PAICO_SOURCE 'resources\paico.cat') -Destination $catalog
        if ((Test-FileCatalog -Path $env:PAICO_SOURCE -CatalogFilePath $catalog) -ne 'Valid') { throw 'Invalid package catalog' }
        `), { windowsHide:true, env:{...process.env, PAICO_STAGE:stage, PAICO_EXE:current.exe, PAICO_SOURCE:source} }).catch(() => { throw Error("identity"); });
    }
    if (!current.packaged) throw Error("development");
    const waitNode = await drain?.() ? "1" : "0";
    const pid = String(process.pid);
    const helper = spawn(mac ? "/bin/sh" : ps(), mac
      ? ["-c", macHelper, "paico-update", pid, target, source, stage, download, basename(current.exe), ...(current.userData ? ["--user-data-dir=" + current.userData] : [])]
      : powershell(windowsHelper), {
      detached: true, stdio: "ignore", windowsHide: true, cwd: dirname(target),
      env: mac ? { PATH: "/usr/bin:/bin", HOME:process.env.HOME, TMPDIR:process.env.TMPDIR, PAICO_WAIT_NODE:waitNode } : { ...process.env, PAICO_WAIT_NODE:waitNode, PAICO_USER_DATA:current.userData, PAICO_TARGET: target, PAICO_SOURCE: source,
        PAICO_STAGE: stage, PAICO_DOWNLOAD: download, PAICO_PID: pid },
    });
    await once(helper, "spawn");
    helper.unref();
  } catch (error) {
    await rm(stage, { recursive: true, force: true });
    throw error;
  }
}

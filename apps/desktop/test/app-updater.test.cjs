const test = require("node:test");
const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const { execFileSync, spawnSync } = require("node:child_process");
const { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } = require("node:fs");
const { join, dirname } = require("node:path");
const { tmpdir } = require("node:os");
const { AppUpdater, newer, download, downloadURL } = require("../dist/app-updater");
const { installArchive, macHelper, windowsHelper, windowsSource } = require("../dist/app-install");

const gateway = "https://gateway.example.org";
const current = { version: "1.0.2", build_number: 8 };
const build = { ...current, build_number: 12 };
const fixture = Buffer.from("archive bytes");
const id = "1".repeat(32);
const path = `/release/v1/public/apps/paico/artifacts/${id}/download`;
const artifact = { id, kind: "zip", filename: "PaiCo.zip", arch: "arm64", size_bytes: fixture.length,
  sha256: createHash("sha256").update(fixture).digest("hex"), download_url: gateway + path };
const release = (channel = "stable", force_update = false) => ({ has_update: true, force_update, latest: {
  ...build, channel, platform:"macos", arch:"arm64", release_id: "r12", release_notes: "Faster startup", artifacts: [{ ...artifact, arch: "x64", download_url: "invalid" }, artifact],
} });

function temporary(t) {
  const root = mkdtempSync(join(tmpdir(), "paico update 'test'-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  return root;
}

function setup(t, request) {
  const notices = [], states = [];
  const config = { canInstall:Promise.resolve(true), settings: join(temporary(t), "settings.json"), current, platform: "macos", arch: "arm64", gateway: () => gateway,
    target: { packaged: false }, request, notify: item => { notices.push(item); return true; }, publish: state => states.push(state),
    quit: () => assert.fail("unexpected quit") };
  return { updater: new AppUpdater(config), config, notices, states };
}

test("rejects off-origin, non-TLS, credentialed, ambiguous or redirected downloads", async t => {
  assert.equal(downloadURL(path, gateway), artifact.download_url);
  for (const value of ["http://gateway.example.org/app", "https://gateway.example.org:8443/app", "//other.example.org/",
    "https://gateway.example.org.evil.example/app", "https://user@gateway.example.org/app", "file:///tmp/app", "/\\other.example.org", "", null])
    assert.throws(() => downloadURL(value, gateway));
  await assert.rejects(download(artifact, gateway, async (_, init) => {
    assert.equal(init.redirect, "error");
    return Response.redirect("https://other.example.org");
  }, join(temporary(t), "file"), () => {}), /download/);
});

test("compares versions numerically and allows 1.0.2 (8) -> 1.0.2 (12) only in the forward direction", () => {
  assert.ok(newer(current, build));
  assert.ok(!newer(build, current));
  assert.ok(!newer(current, current));
  assert.ok(newer(build, {version:"1.0.10", build_number:1}));
  assert.ok(!newer(current, {version:"1.0.1", build_number:100}));
  assert.ok(!newer(current, {version:"bad", build_number:100}));
});

test("check sends this platform's version and integer build; dismissed releases reappear on channel switch, banners do not", async t => {
  const { updater, config, notices } = setup(t, async (url, init) => {
    const parsed = new URL(url);
    assert.equal(parsed.origin + parsed.pathname, gateway + "/release/v1/public/apps/paico/check");
    assert.equal(init.credentials, "omit");
    assert.equal(init.redirect, "error");
    assert.equal(init.cache, "no-store");
    const channel = parsed.searchParams.get("channel");
    assert.deepEqual(Object.fromEntries(parsed.searchParams), {platform:"macos", arch:"arm64", channel, current_version:"1.0.2", current_build:"8"});
    return Response.json(release(channel));
  });
  assert.equal(updater.state.beta, false);
  await updater.check();
  await updater.check();
  assert.deepEqual(notices.map(n => n.label), ["1.0.2 (12)"]);
  updater.dismiss("r12");
  await updater.check();
  assert.equal(updater.state.status, "idle");
  updater.setBeta(true);
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(updater.state.status, "available");
  const restored = new AppUpdater(config);
  assert.equal(restored.state.beta, true);
  await restored.check();
  assert.equal(restored.state.release.label, "1.0.2 (12)");
  assert.equal(notices.length, 1);
  config.request = async () => Response.json(release("beta", true));
  await restored.check();
  restored.dismiss("r12");
  assert.equal(restored.state.release.forced, true);
});

test("426 and newer forced releases gate even without a usable archive", async t => {
  const { updater, config } = setup(t, async () => new Response(null, {status:426}));
  await updater.check();
  assert.equal(updater.state.required, true);
  assert.equal(updater.state.origin, gateway);
  config.request = async () => Response.json({has_update:false});
  await updater.check();
  assert.equal(updater.state.required, true);
  let origin = "https://other.example.org";
  config.gateway = () => origin;
  const reply = release("stable", true);
  delete reply.latest.artifacts;
  reply.latest.build_number = current.build_number;
  config.request = async () => Response.json(reply);
  await updater.check();
  assert.equal(updater.state.required, false);
  reply.latest.build_number++;
  await updater.check();
  assert.equal(updater.state.required, true);
  assert.equal(updater.state.release, undefined);
  updater.setBeta(true);
  assert.equal(updater.state.beta, false);
  origin = "http://localhost";
  let requested = false;
  config.request = async () => { requested = true; return Response.json(reply); };
  await updater.check();
  assert.equal(requested, false);
  assert.equal(updater.state.required, false);
});

test("gateway changes invalidate in-flight checks and never retarget a relative download", async t => {
  const requests = [];
  const { updater, config, notices } = setup(t, async url => {
    requests.push(new URL(url).origin);
    const result = release();
    result.latest.artifacts = [{ ...artifact, download_url: path }];
    return Response.json(result);
  });
  let origin = gateway;
  config.gateway = () => origin;
  const old = updater.check();
  origin = "https://other.example.org";
  await old;
  assert.equal(updater.state.status, "idle");
  assert.deepEqual(notices, []);
  await updater.check();
  assert.equal(updater.state.status, "available");
  origin = gateway;
  await updater.install("r12");
  assert.equal(updater.state.error, "download");
  assert.deepEqual(requests, [gateway, "https://other.example.org"]);
});

test("optional service failures are silent and a stale stable check cannot replace beta", async t => {
  const { updater, config, notices } = setup(t, async () => new Response(null, {status:404}));
  await updater.check();
  assert.equal(updater.state.status, "idle");
  config.request = async () => { throw Error("offline"); };
  await updater.check();
  assert.equal(updater.state.status, "idle");
  assert.deepEqual(notices, []);
  let resolve;
  config.request = () => new Promise(done => { resolve = done; });
  const old = updater.check();
  config.request = async () => Response.json(release("beta"));
  updater.setBeta(true);
  resolve(Response.json(release()));
  await old;
  await new Promise(done => setImmediate(done));
  assert.equal(updater.state.release.label, "1.0.2 (12)");
  assert.ok(updater.state.beta);
});

test("757: Beta opt-in compares both channels, resolves ties to stable and keeps a mandatory update", async t => {
  const stable = release(), beta = release("beta");
  beta.latest.release_id = "b13";
  const channels = [];
  const {updater, config, notices} = setup(t, async url => {
    const channel = new URL(url).searchParams.get("channel");
    channels.push(channel);
    return Response.json(channel === "stable" ? stable : beta);
  });
  updater.setBeta(true);
  await updater.check();
  assert.deepEqual(channels, ["stable", "beta"]);
  assert.equal(updater.state.release.channel, "stable");
  assert.equal(new AppUpdater(config).state.beta, true);
  beta.latest.build_number++;
  await updater.check();
  assert.equal(updater.state.release.channel, "beta");
  assert.deepEqual(notices.map(item => item.channel), ["stable", "beta"]);
  stable.latest.version = "1.0.10";
  stable.latest.build_number = 1;
  beta.force_update = true;
  await updater.check();
  assert.equal(updater.state.release.channel, "stable");
  assert.equal(updater.state.required, true);
  updater.setBeta(false);
  assert.equal(updater.state.beta, true);
});

test("757: stable only after opting out, even when an older check returns late with a 426", async t => {
  const late = Promise.withResolvers();
  const {updater, config, notices} = setup(t, () => late.promise);
  updater.setBeta(true);
  const old = updater.check();
  const channels = [];
  config.request = async url => {
    channels.push(new URL(url).searchParams.get("channel"));
    return Response.json({ has_update:false, latest:release().latest });
  };
  config.current = build;
  updater.setBeta(false);
  await updater.check(true);
  late.resolve(new Response(null, {status:426}));
  await old;
  assert.deepEqual(channels, ["stable"]);
  assert.equal(updater.state.status, "current");
  assert.equal(updater.state.required, false);
  assert.equal(new AppUpdater(config).state.beta, false);
  assert.deepEqual(notices, []);
});

test("757: partial results reject a mismatched platform or architecture and cannot claim up to date", async t => {
  const beta = release("beta");
  beta.latest.build_number++;
  const {updater, config} = setup(t, async url => Response.json(url.includes("channel=beta") ? beta : release()));
  for (const [platform, arch] of [["windows", "arm64"], ["macos", "x64"]]) {
    Object.assign(beta.latest, {platform, arch});
    updater.setBeta(true);
    await updater.check(true);
    assert.equal(updater.state.release.channel, "stable");
    assert.equal(updater.state.partial, true);
  }
  config.request = async url => url.includes("channel=beta") ? new Response(null, {status:503}) : Response.json({has_update:false});
  await updater.check(true);
  assert.equal(updater.state.error, "check");
  assert.equal(updater.available, undefined);
});

test("757: only trusted matching archives can install, otherwise the website is the sole fallback", async t => {
  const reply = release();
  const {updater, config, notices} = setup(t, async () => Response.json(reply));
  for (const patch of [{kind:"dmg", filename:"PaiCo.dmg"}, {kind:"other"}, {arch:"any"}, {arch:"x64"}, {size_bytes:0},
    {sha256:""}, {id:"0".repeat(32)}, {download_url:gateway + "/download"}, {download_url:path + "?token=1"},
    {download_url:gateway + "/a/.." + path}, {download_url:"https://other.example.org" + path}]) {
    reply.latest.artifacts = [{...artifact, ...patch}];
    await updater.check();
    assert.equal(updater.state.manual.id, "r12");
    assert.equal(updater.state.release, undefined);
  }
  assert.equal(notices.length, 1);
  updater.dismiss("r12");
  assert.equal(updater.available, undefined);
  reply.latest.artifacts = [{...artifact, arch:"universal", download_url:path}];
  await updater.check(true);
  assert.equal(updater.state.release.id, "r12");
  config.platform = "windows";
  config.arch = "x64";
  Object.assign(reply.latest, {platform:"windows", arch:"x64"});
  reply.latest.artifacts = [{...artifact, arch:"x64", kind:"exe", filename:"PaiCo.exe"}];
  await updater.check(true);
  assert.equal(updater.state.manual.id, "r12");
  reply.latest.artifacts = [{...artifact, arch:"x64"}];
  config.canInstall = Promise.resolve(false);
  await updater.check(true);
  assert.equal(updater.state.manual.id, "r12");
  config.request = () => assert.fail("manual downloads cannot install");
  await updater.install("r12");
  assert.equal(updater.state.status, "available");
});

test("757: toggle, recheck and duplicate install cannot retarget or start a second download", async t => {
  const file = Promise.withResolvers();
  let downloads = 0;
  const {updater} = setup(t, async url => {
    if (url !== artifact.download_url) return Response.json(release());
    downloads++;
    return file.promise;
  });
  await updater.check();
  const installing = updater.install("r12");
  updater.setBeta(true);
  await updater.check(true);
  await updater.install("r12");
  assert.equal(updater.state.beta, false);
  assert.equal(updater.state.status, "downloading");
  file.resolve(new Response("", {status:503}));
  await installing;
  assert.equal(downloads, 1);
  assert.equal(updater.state.error, "download");
});

test("streams SHA-256, deletes tampered or truncated files, and never installs an unverified zip", async t => {
  const zip = join(temporary(t), "package.zip");
  const progress = [];
  for (const bad of ["Archive bytes", "archive", "archive bytes!"]) {
    await assert.rejects(download(artifact, gateway, async () => new Response(bad), zip, () => {}), /checksum/);
    assert.ok(!existsSync(zip));
  }
  await download(artifact, gateway, async () => new Response(fixture), zip, n => progress.push(n));
  assert.deepEqual(readFileSync(zip), fixture);
  assert.equal(progress.at(-1), 100);
  const { updater } = setup(t, async url => url === artifact.download_url ? new Response("Archive bytes") : Response.json(release()));
  await updater.check();
  await updater.install("stale");
  assert.equal(updater.state.status, "available");
  await updater.install("r12");
  assert.equal(updater.state.error, "checksum");
});

test("a translocated macOS app only reveals the verified download", { skip: process.platform !== "darwin" }, async t => {
  const { updater, config } = setup(t, async url => url === artifact.download_url ? new Response(fixture) : Response.json(release()));
  config.target = {packaged:true, exe:"/AppTranslocation/PaiCo.app/Contents/MacOS/PaiCo"};
  await updater.check();
  await updater.install("r12");
  assert.equal(updater.state.error, "readonly");
  const zip = updater.verifiedZip;
  t.after(() => rmSync(dirname(zip), {recursive:true, force:true}));
  assert.deepEqual(readFileSync(zip), fixture);
});

const targetRunner={instance:build,draining:false,socket:{writable:true}};

test("checks only notify; only an explicit current-connection trigger starts a remote download", async t => {
  const {NodeUpdate} = require("../dist/node-update");
  const gen = "a".repeat(32), other = "b".repeat(32);
  let downloads = 0;
  const {updater, config, notices} = setup(t, async url => {
    if (url !== artifact.download_url) return Response.json(release("stable", true));
    downloads++;
    return new Response("bad checksum");
  });
  config.target.packaged = true;
  const done = Promise.withResolvers();
  const bridge = new NodeUpdate(line => done.resolve(JSON.parse(line)), () => true);
  bridge.updater = updater;
  bridge.receive("SKIFF_UPDATE registered " + gen,targetRunner,build);
  bridge.receive("SKIFF_UPDATE trigger " + other);
  await updater.check();
  await updater.check();
  assert.equal(updater.state.required, true);
  assert.equal(notices.length, 1);
  assert.equal(downloads, 0);
  bridge.receive("SKIFF_UPDATE trigger " + gen);
  assert.deepEqual(await done.promise, {connection_id:gen, update_status:"failed"});
  assert.equal(downloads, 1);
  assert.equal(updater.state.error, "checksum");
});

test("installation keeps a live generation without waiting for idle; reconnect invalidates the install",()=>{
  const {NodeUpdate}=require("../dist/node-update");
  const sent=[],bridge=new NodeUpdate(line=>sent.push(JSON.parse(line)),()=>true);
  const gen="a".repeat(32),other="b".repeat(32);
  bridge.receive("SKIFF_UPDATE registered "+gen,targetRunner,build);
  bridge.publish({status:"downloading",progress:0});
  assert.equal(bridge.waitForNode(),true);
  assert.equal(sent.some(m=>m.update_status==="draining"),false);
  bridge.receive("SKIFF_UPDATE disconnected "+gen);
  bridge.receive("SKIFF_UPDATE registered "+other,targetRunner,build);
  assert.throws(()=>bridge.waitForNode(),/disconnected/);
});

test("remote check ignores a dismissed banner but cannot install a cached release after a failed check",async t=>{
  const {updater,config}=setup(t,async()=>Response.json(release()));
  config.target.packaged=true;
  await updater.check();
  updater.dismiss("r12");
  assert.equal((await updater.check(true)).id,"r12");
  config.request=async()=>new Response(null,{status:503});
  assert.equal(await updater.remote(()=>true),"failed");
  assert.equal(updater.verifiedZip,undefined);
});

for (const mode of ["success", "move failure", "launch failure", "unhealthy", "timeout", "long drain", "late registration"]) {
  test(`macOS helper: 1.0.2 (8) -> (12), ${mode}`, { skip: process.platform === "win32" }, t => {
    const root = temporary(t), stage = join(root, "stage"), download = join(root, "download");
    const target = join(root, "派派协作.app"), source = join(stage, "new.app");
    for (const dir of [stage, target, download]) mkdirSync(dir);
    writeFileSync(join(target, "version"), JSON.stringify(current));
    if (mode !== "move failure") {
      mkdirSync(source);
      writeFileSync(join(source, "version"), JSON.stringify(build));
    }
    const executable = (dir, script) => {
      mkdirSync(join(dir, "Contents/MacOS"), {recursive:true});
      writeFileSync(join(dir, "Contents/MacOS/test"), "#!/bin/sh\n"+script+"\n", {mode:0o700});
    };
    executable(target, "exit 0");
    const waitForCleanup='i=0; while [ "$i" -lt 100 ]; do i=$((i+1)); test -d "$STAGE" || exit 0; sleep 0.1; done';
    if (mode === "success") executable(source, 'echo "$$" > "$STAGE/healthy"; '+waitForCleanup);
    if (mode === "unhealthy") executable(source, "exit 1");
    if (mode === "timeout") executable(source, "exec sleep 5");
    let helper=mode==="timeout" ? macHelper.replace("-lt 450", "-lt 5") : macHelper;
    if (mode === "long drain" || mode === "late registration") {
      executable(source, waitForCleanup);
      // Advance the real helper loop one 200 ms tick at a time, with no wall-clock wait.
      helper=macHelper.replace("sleep 0.2; i=$((i+1))\n    done", `
        test -f "$backup/version" || exit 2
        i=$((i+1))
        echo "$i" > "$STAGE/../ticks"
        if [ "$i" = 449 ] && [ "${mode}" = "late registration" ]; then echo "$child" > "$stage/healthy"; fi
      done`);
    }
    const result = spawnSync("/bin/sh", ["-c", helper, "update", "99999999", target, source, stage, download, "test"], {
      env: { PATH: "/usr/bin:/bin", STAGE:stage },
    });
    if (mode==="long drain" || mode==="late registration")
      assert.equal(Number(readFileSync(join(root,"ticks"))),mode==="long drain"?450:449);
    const ok = mode === "success" || mode==="late registration";
    assert.equal(result.status === 0, ok, result.stderr.toString());
    assert.deepEqual(JSON.parse(readFileSync(join(target, "version"))), ok ? build : current);
    assert.ok(!existsSync(stage) && !existsSync(download));
  });
}

test("development verifies a real signed zip and its build before refusing to replace the source", { skip: process.platform !== "darwin" }, async t => {
  const root = temporary(t), app = join(root, "fixture.app"), contents = join(app, "Contents"), zip = join(root, "fixture.zip");
  mkdirSync(join(contents, "MacOS"), { recursive:true });
  const target = { packaged:false, exe:join(root, "source", "main"), bundleId:"org.example.fixture" };
  writeFileSync(join(contents, "Info.plist"), JSON.stringify({ CFBundlePackageType:"APPL", CFBundleIdentifier:target.bundleId,
    CFBundleExecutable:"fixture", CFBundleVersion:"12", CFBundleShortVersionString:"1.0.2" }));
  execFileSync("plutil", ["-convert", "xml1", join(contents, "Info.plist")]);
  execFileSync("clang", ["-x", "c", "-", "-o", join(contents, "MacOS/fixture")], { input:"int main(){return 0;}" });
  execFileSync("codesign", ["-f", "-s", "-", app]);
  execFileSync("ditto", ["-c", "-k", "--keepParent", app, zip]);
  await assert.rejects(installArchive(zip, current, target), /identity/);
  await assert.rejects(installArchive(zip, build, { ...target, bundleId:"org.example.other" }), /identity/);
  await assert.rejects(installArchive(zip, build, target), /development/);
  assert.ok(existsSync(app));
});

test("Windows accepts flat or wrapped programs with the correct runner and version; helper rolls back just program entries", async t => {
  for (const wrapped of [true, false]) {
    const stage = temporary(t), source = wrapped ? join(stage, "PaiCo") : stage;
    mkdirSync(join(source, "resources/app"), { recursive:true });
    writeFileSync(join(source, "resources/app/package.json"), JSON.stringify({...build, name:"@paico/desktop"}));
    writeFileSync(join(source, "PaiCo.exe"), "");
    await assert.rejects(windowsSource(stage, build));
    writeFileSync(join(source, "resources/node-runner.exe"), "");
    await assert.rejects(windowsSource(stage, current));
    assert.equal(await windowsSource(stage, build), source);
    writeFileSync(join(source, "personal.txt"), "leave alone");
    await assert.rejects(windowsSource(stage, build), /identity/);
  }
  assert.match(windowsHelper, /Get-Process -Id/);
  assert.match(windowsHelper, /AddSeconds\(90\)/);
  assert.match(windowsHelper, /Update health check failed/);
  assert.match(windowsHelper, /\$_\.Path -eq \$runner/);
  assert.match(windowsHelper, /catch \{[\s\S]*\$backup -Force \| Move-Item -Destination \$target/);
  assert.doesNotMatch(windowsHelper, /APPDATA|Remove-Item -LiteralPath \$target/i);
});

test("only a registered target runner can release the update backup", t => {
  const {NodeUpdate}=require("../dist/node-update");
  const bridge=new NodeUpdate(()=>{},()=>true);
  const gen="a".repeat(32), registered="SKIFF_UPDATE registered "+gen;
  const target=targetRunner;
  for (const runner of [
    {...target,socket:{writable:false}},
    {...target,revoked:true},
    {...target,draining:true},
    {...target,instance:{...build,version:"1.0.1"},draining:true},
    {...target,instance:{...build,version:"1.0.1"},draining:false},
    {...target,instance:current,draining:false},
  ]) assert.ok(!bridge.receive(registered,runner,build));
  assert.ok(!bridge.receive("SKIFF_UPDATE registered ",target,build));
  assert.ok(!bridge.receive("SKIFF_UPDATE disconnected "+gen,target,build));
  assert.equal(bridge.receive(registered,target,build),true);
  bridge.receive("SKIFF_UPDATE disconnected "+gen);
  assert.throws(()=>bridge.waitForNode(),/disconnected/);
  assert.equal(bridge.receive("SKIFF_UPDATE registered "+"b".repeat(32),target,build),true);
});

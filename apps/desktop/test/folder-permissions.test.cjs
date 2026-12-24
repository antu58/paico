const { test } = require("node:test");
const assert = require("node:assert/strict");
const { FolderPermissions, systemPrivacyUrl } = require("../dist/folder-permissions");

const home = "/Users/fixture";
const error = code => Object.assign(Error("private path"), { code });
const dirent = (name, kind = "directory") => ({
  name, isDirectory: () => kind === "directory", isSymbolicLink: () => kind === "symlink",
});
function fixture(overrides = {}) {
  const listed = [], probed = [], opened = [];
  const volumes = [
    dirent("Macintosh HD", "symlink"), dirent("Recovery"), dirent("Archive Disk"),
    dirent("Unmounted"), dirent("file", "file"), dirent("Network share"),
  ];
  let table = [
    "/dev/disk1 on / (apfs, local)",
    "/dev/disk2 on /Volumes/Recovery (apfs, local, nobrowse)",
    "/dev/disk3 on /Volumes/Archive Disk (apfs, local)",
    "//user@host/share on /Volumes/Network share (smbfs, nodev)",
  ].join("\n");
  const manager = new FolderPermissions({
    platform: "darwin",
    home,
    fs: {
      listVolumes: async path => { listed.push(path); return [...volumes]; },
      readDirectory: async path => { probed.push(path); await overrides.read?.(path); return ["never return these filenames"]; },
    },
    mountTable: async () => table,
    openExternal: async url => { opened.push(url); },
    ...overrides.deps,
  });
  return { manager, listed, probed, opened, volumes, setTable: value => { table = value; } };
}
const statuses = result => result.entries.map(({ id, status }) => [id, status]);

test("listing is passive; only reads /Volumes and lists visible actual mounts, not aliases, files or leftover directories", async () => {
  const { manager, listed, probed } = fixture();
  assert.deepEqual(await manager.list(), {
    supported: true,
    entries: [
      { id: "desktop", kind: "desktop", name: "Desktop", status: "unchecked" },
      { id: "documents", kind: "documents", name: "Documents", status: "unchecked" },
      { id: "downloads", kind: "downloads", name: "Downloads", status: "unchecked" },
      { id: "volume:Archive Disk", kind: "volume", name: "Archive Disk", status: "unchecked" },
      { id: "volume:Network share", kind: "volume", name: "Network share", status: "unchecked" },
    ],
  });
  assert.deepEqual(listed, ["/Volumes"]);
  assert.deepEqual(probed, []);
  await manager.list();
  assert.deepEqual(probed, []);
});

test("single checks classify real outcomes, cache only in memory, and recheck after permission changes", async () => {
  const codes = new Map([
    [home + "/Documents", "EPERM"], [home + "/Downloads", "EACCES"],
    ["/Volumes/Archive Disk", "ENOENT"], ["/Volumes/Network share", "EIO"],
  ]);
  const { manager, probed } = fixture({ read: path => { if (codes.has(path)) throw error(codes.get(path)); } });
  assert.equal((await manager.check("desktop")).entries[0].status, "granted");
  assert.deepEqual(probed, [home + "/Desktop"]);
  for (const id of ["documents", "downloads", "volume:Archive Disk", "volume:Network share"]) await manager.check(id);
  const expected = [["desktop", "granted"], ["documents", "denied"], ["downloads", "denied"], ["volume:Archive Disk", "missing"], ["volume:Network share", "error"]];
  assert.deepEqual(statuses(await manager.list()), expected);
  assert.equal(probed.length, 5, "listing does not re-probe cached directories");
  codes.delete(home + "/Documents");
  assert.equal((await manager.check("documents")).entries[1].status, "granted");
  codes.set(home + "/Desktop", "EACCES");
  assert.equal((await manager.check("desktop")).entries[0].status, "denied");
  assert.ok((await fixture().manager.list()).entries.every(entry => entry.status === "unchecked"));
});

test("volume changes and focus coalesce without probing or leaking the watcher", t => {
  const { EventEmitter } = require("node:events");
  const { manager, probed } = fixture();
  const window = new EventEmitter(), watcher = new EventEmitter();
  watcher.close = t.mock.fn();
  t.mock.timers.enable({ apis: ["setTimeout"] });
  t.mock.method(require("node:fs"), "watch", (path, options, notify) => {
    assert.equal(path, "/Volumes");
    assert.equal(options.persistent, false);
    return watcher.on("change", notify);
  });
  const changed = t.mock.fn();
  const stop = manager.observe(window, changed);
  watcher.emit("change");
  t.mock.timers.tick(250);
  watcher.emit("change");
  window.emit("focus");
  t.mock.timers.tick(299);
  assert.equal(changed.mock.callCount(), 0);
  t.mock.timers.tick(1);
  assert.equal(changed.mock.callCount(), 1);
  watcher.emit("change");
  t.mock.timers.tick(300);
  assert.equal(changed.mock.callCount(), 2);
  window.emit("focus");
  stop();
  t.mock.timers.tick(500);
  assert.equal(changed.mock.callCount(), 2);
  assert.equal(window.listenerCount("focus"), 0);
  assert.equal(watcher.close.mock.callCount(), 1);
  assert.deepEqual(probed, []);
});

test("changed or disconnected mounts do not retain stale results", async () => {
  const { manager, setTable } = fixture();
  await manager.check("volume:Archive Disk");
  assert.equal((await manager.list()).entries.find(e => e.kind === "volume").status, "granted");
  setTable("/dev/disk99 on /Volumes/Archive Disk (apfs, local)");
  assert.equal((await manager.list()).entries.find(e => e.kind === "volume").status, "unchecked");
  setTable("");
  assert.equal((await manager.list()).entries.length, 3);
});

test("concurrent single-location checks are serial, even after a denial", async () => {
  let active = 0;
  const { manager, probed } = fixture({
    read: async path => {
      assert.equal(++active, 1, "never overlap OS permission probes");
      await new Promise(resolve => setImmediate(resolve));
      active--;
      if (path.endsWith("/Documents")) throw error("EPERM");
    },
  });
  const [first, second] = await Promise.all([manager.check("documents"), manager.check("downloads")]);
  assert.equal(first.entries[1].status, "denied");
  assert.equal(first.entries[2].status, "unchecked");
  assert.equal(second.entries[2].status, "granted");
  assert.deepEqual(probed, [home + "/Documents", home + "/Downloads"]);
});

test("rejects directory paths, traversal, aliases and unknown ids without reading anything", async () => {
  const { manager, probed } = fixture();
  for (const id of [home + "/Desktop", "/etc", "volume:../private", "volume:Macintosh HD", "volume:Unmounted", "volume:Recovery", "constructor", {}, null]) {
    await assert.rejects(manager.check(id), /Unknown folder permission target/);
  }
  assert.deepEqual(probed, []);
  assert.equal((await manager.check("desktop")).entries[0].status, "granted", "a rejection does not jam the serial queue");
});

test("system privacy settings accept exactly two enum values, never a URL from the renderer", async () => {
  const { manager, opened } = fixture();
  await manager.openSystemPrivacySettings("files_and_folders");
  await manager.openSystemPrivacySettings("full_disk_access");
  assert.deepEqual(opened, [
    "x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders",
    "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles",
  ]);
  for (const invalid of ["https://example.com", opened[0], "toString", "__proto__", null, {}, ["files_and_folders"]]) {
    assert.throws(() => systemPrivacyUrl(invalid), /Invalid/);
    await assert.rejects(manager.openSystemPrivacySettings(invalid), /Invalid/);
  }
  assert.equal(opened.length, 2);
});

test("other platforms are unsupported and never touch the filesystem or open URLs", async () => {
  for (const platform of ["linux", "win32"]) {
    const { manager, listed, probed, opened } = fixture({ deps: { platform, mountTable: async () => { throw Error("must not call"); } } });
    const unsupported = { supported: false, entries: [] };
    assert.deepEqual(await manager.list(), unsupported);
    assert.deepEqual(await manager.check("desktop"), unsupported);
    await assert.rejects(manager.openSystemPrivacySettings("files_and_folders"), /Unsupported/);
    assert.deepEqual([listed, probed, opened], [[], [], []]);
  }
});

test("real Electron exposes the narrow folder permission IPC only on the trusted renderer", async () => {
  const { createServer } = require("node:http");
  const { promisify } = require("node:util");
  const { execFile } = require("node:child_process");
  const { join } = require("node:path");
  const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
  const { userData: profile, cleanup } = resolveDesktopTestUserData();
  const gateway = createServer((_req, res) => {
    res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
    res.end("<!doctype html><title>Folder permissions fixture</title>");
  });
  try {
    await new Promise((resolve, reject) => {
      gateway.once("error", reject);
      gateway.listen(0, "127.0.0.1", resolve);
    });
    const origin = "http://127.0.0.1:" + gateway.address().port;
    const env = {
      ...process.env,
      SKIFF_WEB_URL: origin,
      SKIFF_GATEWAY_URL: origin,
      SKIFF_RUNNER_BINARY: join(profile, "no-runner-in-test"),
    };
    delete env.ELECTRON_RUN_AS_NODE;
    await promisify(execFile)(require("electron"), [
      join(__dirname, "folder-permissions-ipc.fixture.cjs"),
      "--user-data-dir=" + profile,
      "--disable-gpu",
    ], { env, timeout: 30000, killSignal: "SIGKILL" });
  } finally {
    await new Promise(resolve => gateway.close(resolve));
    cleanup();
  }
});

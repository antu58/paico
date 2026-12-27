// Exercise the actual main process and sandboxed preload with synthetic
// permission outcomes. Never open a real TCC prompt or System Settings.
const { app } = require("electron");
const assert = require("node:assert/strict");
const { assertIsolatedDesktopUserData, assertDesktopUserData } = require("./auth-session-harness.cjs");
const permissions = require("../dist/folder-permissions");
const FolderPermissions = permissions.FolderPermissions;
const profile = process.argv.find(arg => arg.startsWith("--user-data-dir="))?.slice("--user-data-dir=".length);
assertIsolatedDesktopUserData(profile);
const owner = require("../dist/runner-profile").runnerProfile(profile, "https://fixture.invalid", "a".repeat(32));
const fs = require("node:fs");
const volumes = require("node:path").join(profile, "volumes");
fs.mkdirSync(volumes, { recursive: true });
const watch = fs.watch;
fs.watch = (path, ...args) => watch(path === "/Volumes" ? volumes : path, ...args);
const listed = [], probed = [], opened = [];
permissions.FolderPermissions = class extends FolderPermissions {
  constructor() {
    super({
      platform: "darwin",
      profile: async () => owner,
      home: "/fixture",
      fs: {
        listVolumes: async path => { listed.push(path); return []; },
        readDirectory: async path => {
          probed.push(path);
          if (path.endsWith("/Documents")) throw Object.assign(Error(), { code: "EPERM" });
          return [];
        },
      },
      mountTable: async () => "",
      openExternal: async url => { opened.push(url); },
    });
  }
};

async function check(window) {
  await assertDesktopUserData({ evaluate: fn => fn({ app }) }, profile);
  const call = (method, ...args) => window.webContents.executeJavaScript(`window.skiffDesktop.${method}(${args.map(arg => JSON.stringify(arg)).join(",")})`);
  const initial = await call("folderPermissionsList");
  assert.deepEqual(listed, ["/Volumes"]);
  assert.deepEqual(probed, []);
  assert.equal(initial.supported, true);
  if (process.argv.includes("--fixture-phase=restart")) {
    assert.deepEqual(initial.entries.map(row => row.status), ["granted", "unchecked", "unchecked"]);
    return;
  }
  assert.deepEqual(initial.entries.map(row => row.status), ["unchecked", "unchecked", "unchecked"]);
  assert.equal((await call("folderPermissionCheck", "desktop")).entries[0].status, "granted");
  assert.deepEqual(probed, ["/fixture/Desktop"]);
  await window.webContents.executeJavaScript(`
    window.changes = 0;
    window.unsubscribe = window.skiffDesktop.onFolderPermissionsChanged(() => window.changes++);
    void 0;
  `);
  window.emit("focus");
  await new Promise(resolve => setTimeout(resolve, 450));
  assert.equal(await window.webContents.executeJavaScript("window.unsubscribe(); window.changes"), 1);
  assert.deepEqual(probed, ["/fixture/Desktop"]);
  assert.deepEqual((await call("folderPermissionsList")).entries.map(row => row.status), ["granted", "unchecked", "unchecked"]);
  assert.deepEqual(probed, ["/fixture/Desktop"]);
  await assert.rejects(call("folderPermissionCheck", "/etc"), /Unknown folder permission target/);
  await assert.rejects(call("openSystemPrivacySettings", "https://example.com"), /Invalid system privacy settings target/);
  await call("openSystemPrivacySettings", "files_and_folders");
  await call("openSystemPrivacySettings", "full_disk_access");
  assert.deepEqual(opened, [permissions.systemPrivacyUrl("files_and_folders"), permissions.systemPrivacyUrl("full_disk_access")]);

  // An untrusted document in the same actual window cannot call even list.
  const before = [listed.length, probed.length, opened.length];
  await window.loadURL("data:text/html,<title>Untrusted fixture</title>");
  await assert.rejects(call("folderPermissionsList"), /Untrusted renderer/);
  await assert.rejects(call("folderPermissionCheck", "desktop"), /Untrusted renderer/);
  await assert.rejects(call("openSystemPrivacySettings", "files_and_folders"), /Untrusted renderer/);
  assert.deepEqual([listed.length, probed.length, opened.length], before);
}

app.once("browser-window-created", (_event, window) => {
  window.webContents.once("did-finish-load", () => {
    check(window).then(() => app.quit(), error => { console.error(error); app.exit(1); });
  });
});
require("../dist/main");

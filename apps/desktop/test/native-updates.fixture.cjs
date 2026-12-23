const { app, dialog, Menu, Notification, session, shell, Tray } = require("electron");
const assert = require("node:assert/strict");
const { setTimeout: delay } = require("node:timers/promises");
const { assertIsolatedDesktopUserData } = require("./auth-session-harness.cjs");
const profile = assertIsolatedDesktopUserData(app.commandLine.getSwitchValue("user-data-dir"));
require("../dist/app-install").canInstallArchive = async () => true;
const id = "1".repeat(32);
const mac = process.platform === "darwin";
let tray, notice, checks = 0, available = true;
const channels = [];
const boxes = [], links = [];
const setMenu = Tray.prototype.setContextMenu;
Tray.prototype.setContextMenu = function(menu) { tray = menu; return setMenu.call(this, menu); };
Notification.isSupported = () => true;
Notification.prototype.show = function() { notice = this; };
dialog.showMessageBox = async box => { boxes.push(box); return {response:1}; };
shell.openExternal = async url => links.push(url);
app.whenReady().then(() => {
  assert.equal(app.getPath("userData"), profile);
  const client = mac ? session.fromPartition("skiff-desktop") : session.defaultSession;
  client.fetch = async (url, options) => {
    assert.equal(new URL(url).pathname, "/release/v1/public/apps/paico/check");
    assert.equal(options.credentials, "omit");
    checks++;
    const channel = new URL(url).searchParams.get("channel");
    channels.push(channel);
    return Response.json({has_update:available, latest:{ version:"99.1.0", platform:mac ? "macos" : "windows", arch:process.arch,
      build_number:channel === "stable" ? 2 : 3, release_id:channel === "stable" ? "r2" : "r3", channel,
      artifacts:[{ id, kind:"zip", filename:"PaiCo.zip", arch:process.arch, download_url:`/release/v1/public/apps/paico/artifacts/${id}/download`, size_bytes:1, sha256:"0".repeat(64) }] }});
  };
});

function menus(label) {
  const item = tray.items.find(entry => entry.label === label);
  assert.ok(item, label);
  const menu = Menu.getApplicationMenu();
  if (!mac) { assert.equal(menu, null); return item; }
  const appMenu = menu.items[0].submenu.items;
  assert.equal(appMenu[0].role, "about");
  assert.equal(appMenu[1].label, item.label);
  return appMenu[1];
}

async function check(window) {
  const language = lang => window.webContents.executeJavaScript(`skiffDesktop.updateUI('${lang}', 'r2')`);
  await language("zh");
  menus("更新至 99.1.0 (2)…");
  notice.emit("click");
  await delay(10);
  assert.equal(checks, 1);
  assert.equal(boxes[0].buttons[0], "立即更新");
  await language("en");
  const item = menus("Update to 99.1.0 (2)…");
  await window.webContents.executeJavaScript("skiffDesktop.setBetaUpdates(true)");
  const read = () => window.webContents.executeJavaScript("skiffDesktop.updateState()");
  assert.equal((await read()).release.channel, "beta");
  assert.match(notice.title, /Beta/);
  const oldNotice = notice;
  await window.webContents.executeJavaScript("skiffDesktop.setBetaUpdates(false)");
  assert.equal((await read()).release.channel, "stable");
  oldNotice.emit("click");
  assert.equal(boxes.length, 1);
  await window.webContents.executeJavaScript("skiffDesktop.checkUpdate()");
  assert.equal((await read()).release.label, "99.1.0 (2)");
  assert.deepEqual(channels, ["stable", "stable", "beta", "stable", "stable"]);
  window.emit("unresponsive");
  item.click();
  item.click();
  await delay(10);
  assert.equal(checks, 6);
  assert.equal(boxes[1].buttons[0], "Update Now");
  // Simulate loss of the main frame without creating OS crash reports.
  window.webContents.emit("render-process-gone", {}, { reason:"crashed" });
  window.webContents.isCrashed = () => true;
  available = false;
  tray.items.find(i => i.label.startsWith("Update to")).click();
  await delay(10);
  assert.match(boxes[2].message, /up to date/);
  window.destroy();
  available = true;
  menus("Check for Updates…").click();
  await delay(10);
  assert.equal(checks, 8);
  assert.equal(boxes.length, 4);
  assert.deepEqual(links, Array(3).fill(process.env.SKIFF_GATEWAY_URL + "/download"));
}

app.once("browser-window-created", (_, window) => {
  window.webContents.once("did-finish-load", () => check(window).then(() => app.quit(), error => {
    console.error(error);
    app.exit(1);
  }));
});
require("../dist/main");

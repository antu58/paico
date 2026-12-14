// Real Headless Chrome with a mock macOS Desktop bridge; never touches TCC.
// npm --prefix apps/web run build:preview
// npm --prefix apps/web run preview -- --port 41879 --strictPort
// SKIFF_QA_DIR=<temporary screenshot directory> NODE_PATH=<Playwright node_modules> node apps/web/test/folder-permissions-browser.audit.cjs
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");
const { chromium } = require("playwright");

const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:41879/";
const out = process.env.SKIFF_QA_DIR;
if (!out) throw Error("Set SKIFF_QA_DIR to a temporary screenshot directory");
mkdirSync(out, { recursive: true });

async function audit(browser, { theme, lang, width, height }) {
  const page = await browser.newPage({ viewport: { width, height } });
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  const t = (zh, en) => lang === "zh" ? zh : en;
  const name = `${theme}-${lang}-${width}`;
  try {
    await page.addInitScript(({ theme, lang }) => {
      localStorage.setItem("skiff.theme", theme);
      localStorage.setItem("skiff.language", lang);
      const entries = [
        { id: "desktop", kind: "desktop", name: "Desktop", status: "unchecked" },
        { id: "documents", kind: "documents", name: "Documents", status: "unchecked" },
        { id: "downloads", kind: "downloads", name: "Downloads", status: "unchecked" },
        { id: "volume:Archive", kind: "volume", name: "Archive Backup SSD with a long volume name", status: "unchecked" },
      ];
      const snapshot = () => ({ supported: true, entries });
      const calls = window.auditFolderCalls = { list: 0, check: [], all: 0, settings: [] };
      window.skiffDesktop = {
        isDesktop: true,
        appVersion: "0.1.0",
        hostname: "Fixture Mac",
        windowChrome: { platform: "darwin", immersive: true, titleBarHeight: 42, controlsSide: "left", insetLeft: 80, insetRight: 0 },
        serverSettings: async () => ({ baseUrl: location.origin, clientId: "fixture", proxyMode: "system", proxyUrl: "" }),
        runnerStatus: async () => ({ running: true, configured: true, node_id: "fixture-mac" }),
        powerSettings: async () => ({ preventSleep: false }),
        setPreventSleep: async value => ({ preventSleep: value }),
        receiveDir: async () => "/Users/demo/Downloads",
        readAvatarCache: async () => null,
        writeAvatarCache: async () => true,
        folderPermissionsList: async () => { calls.list++; return snapshot(); },
        folderPermissionCheck: async id => {
          calls.check.push(id);
          entries.find(entry => entry.id === id).status = "granted";
          return snapshot();
        },
        folderPermissionsAuthorizeAll: async () => {
          calls.all++;
          entries.forEach((entry, index) => { entry.status = ["granted", "denied", "granted", "denied"][index]; });
          return snapshot();
        },
        openSystemPrivacySettings: async target => { calls.settings.push(target); },
      };
    }, { theme, lang });
    await page.goto(url);
    await page.locator('[data-auth-state="signed-in"]').waitFor();
    assert.equal(await page.locator("html").getAttribute("data-theme"), theme);
    await page.keyboard.press("Control+,");
    const dialog = page.getByRole("dialog", { name: t("设置", "Settings"), exact: true });
    await dialog.getByRole("button", { name: t("本机设备", "Local Device"), exact: true }).click();
    const panel = dialog.locator(".folder-permissions-setting");
    const directory = dialog.locator(".receive-directory");
    await directory.locator(".transfer-path").waitFor();
    assert.equal(await panel.locator("details[open]").count(),0);
    const gap = await directory.evaluate(el => el.closest(".settings-content").getBoundingClientRect().bottom - el.getBoundingClientRect().bottom);
    assert.ok(gap >= 0, "Receiving directory clipped");
    console.log("directory", name, gap);
    await page.screenshot({path:join(out,"desktop-"+name+"-directory.png"),animations:"disabled"});
    const rows = panel.locator("li");
    await rows.last().waitFor();
    assert.equal(await rows.count(), 4);
    assert.deepEqual(await page.evaluate(() => window.auditFolderCalls), { list: 1, check: [], all: 0, settings: [] });

    async function capture(stage) {
      // Use the entire window, rather than a component bitmap, to inspect the
      // settings dialog's actual edges, scroll behavior and neighboring rows.
      await panel.scrollIntoViewIfNeeded();
      await page.mouse.move(1, 1);
      const box = await dialog.boundingBox();
      assert.ok(box && box.x >= 0 && box.y >= 0 && box.x + box.width <= width + 1 && box.y + box.height <= height + 1);
      const overflow = await panel.evaluate(el => {
        const nodes = [el, ...el.querySelectorAll(".folder-permissions-row, .folder-permissions-row-actions, button")];
        return nodes.some(node => node.scrollWidth > node.clientWidth + 1);
      });
      assert.equal(overflow, false, "no horizontal overflow");
      await page.screenshot({ path: join(out, `${name}-${stage}.png`) });
    }
    assert.equal(await panel.locator(".folder-permissions-status.unchecked").count(), 4);
    await capture("unchecked");
    await panel.getByRole("button", { name: t("检查 / 授权: 桌面", "Check / Allow: Desktop") }).click();
    await rows.first().locator(".folder-permissions-status.granted").waitFor();
    await panel.getByRole("button", { name: t("一键预授权", "Authorize all"), exact: true }).click();
    await rows.nth(1).locator(".folder-permissions-status.denied").waitFor();
    assert.equal(await panel.locator(".folder-permissions-status.granted").count(), 2);
    assert.equal(await panel.locator(".folder-permissions-status.denied").count(), 2);
    await capture("mixed");
    await panel.getByRole("button", { name: t("打开文件与文件夹：文稿", "Open Files and Folders: Documents") }).click();
    await panel.getByRole("button", { name: t("打开完全磁盘访问权限", "Open Full Disk Access") }).click();
    assert.deepEqual(await page.evaluate(() => window.auditFolderCalls), {
      list: 1, check: ["desktop"], all: 1, settings: ["files_and_folders", "full_disk_access"],
    });
    assert.deepEqual(errors, []);
    console.log(name + ": passive load, check, batch, both shortcuts, layout OK");
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch({ channel: "chrome", headless: true });
  try {
    for (const [width, height] of [[1440, 900], [1280, 800], [780, 560]]) {
      for (const theme of ["dark", "light"]) {
        for (const lang of ["zh", "en"]) await audit(browser, { theme, lang, width, height });
      }
    }
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });

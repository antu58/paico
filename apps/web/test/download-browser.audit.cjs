// Isolated, real Chrome, no authentication state. Set SKIFF_QA_FIXTURE=1 only
// on loopback to simulate a newly published artifact without touching dev data.
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");
const { chromium } = require("playwright");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:54682/skiff/download/";
const shots = process.env.SKIFF_QA_DIR || "/tmp/paico-download-qa/local";
const fixture = ["1", "empty"].includes(process.env.SKIFF_QA_FIXTURE);
const publishedFixture = process.env.SKIFF_QA_FIXTURE === "1";
if (fixture) assert.equal(new URL(url).hostname, "127.0.0.1");
mkdirSync(shots, { recursive: true });
const publicApi = "/release/v1/public/apps/skiff/check";

async function check(page, address, label, theme, device) {
  const failure = [], requests = [], responses = [];
  page.on("pageerror", error => failure.push(error.message));
  page.on("console", message => { if (message.type() === "error") failure.push(message.text()); });
  page.on("requestfailed", request => failure.push(request.url() + " " + request.failure()?.errorText));
  page.on("response", response => {
    responses.push([response.url(), response.status()]);
    if (response.status() >= 400) failure.push(response.status() + " " + response.url());
  });
  page.on("request", request => requests.push(request.url()));

  if (fixture) await page.route("**" + publicApi + "?*", route => {
    const query = new URL(route.request().url()).searchParams;
    const platform = query.get("platform"), arch = query.get("arch"), channel = query.get("channel");
    const published = publishedFixture && (platform === "macos" && arch === "arm64" || platform === "android");
    const kind = platform === "android" ? "apk" : "dmg";
    const latest = published ? {
      platform, arch, channel, version: "1.2.3",
      artifacts: [{
        filename: "PaiCo." + kind, kind, arch, size_bytes: 25_000_000, sha256: "a".repeat(64),
        download_url: "/release/v1/public/apps/skiff/artifacts/fixture-" + kind + "/download",
      }],
    } : null;
    return route.fulfill({ json: { latest } });
  });
  const response = await page.goto(address, { waitUntil: "networkidle" });
  assert.equal(response.status(), 200);
  assert.equal(new URL(page.url()).pathname, new URL(address).pathname);
  await page.locator('html[data-releases="ready"]').waitFor();
  await page.evaluate(() => Promise.all([...document.images].map(img => img.decode())));
  assert.equal(await page.locator(".avatar-strip img").count(), 24);
  assert.equal(await page.evaluate(() => getComputedStyle(document.body).backgroundColor), theme === "dark" ? "rgb(8, 9, 10)" : "rgb(255, 255, 255)");
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
  if (device === "android") assert.equal(await page.locator(".win-rail").isVisible(), false);
  assert.equal(await page.locator(".dl-card.featured").getAttribute("data-platform"), device);
  assert.equal(await page.locator('button[title*="主题"],button[aria-label*="主题"],button[title*="外观"]').count(), 0);
  for (const id of ["navWebBtn", "webLaunchBtn", "webLaunchBtn2"])
    assert.equal(new URL(await page.locator("#" + id).getAttribute("href"), address).pathname, "/skiff/");
  assert.equal(await page.locator(".pai-r .ring, .pai-r .chev-s, .pai-r .p-d").count(), 0);
  assert.equal(await page.locator('[data-preview="dev"] .fold-cnt').textContent(), "1");
  assert.equal(await page.locator('[data-preview="ella"] .fold-cnt').count(), 0);
  const sidebarMetrics = await page.locator("#heroSidebar").evaluate(el => {
    const av = el.querySelector(".pai-r .av-s").getBoundingClientRect();
    const title = el.querySelector(".sb-title-row > span").getBoundingClientRect();
    const guide = el.querySelector(".th-list");
    const row = guide.querySelector(".th-r").getBoundingClientRect();
    return { avatarSize: av.width, aligned: av.x === title.x, guideDelta: guide.getBoundingClientRect().x - av.x - av.width / 2,
      guideWidth: getComputedStyle(guide).borderLeftWidth, gap: row.x - guide.getBoundingClientRect().x - 1,
      nameSize: getComputedStyle(el.querySelector(".p-n")).fontSize };
  });
  assert.deepEqual(sidebarMetrics, {avatarSize: device === "android" ? 36 : 32, aligned: true, guideDelta: 0, guideWidth: "1px", gap: 12, nameSize: device === "android" ? "14.5px" : "14px"});
  assert.equal(await page.locator(".th-r .ring.run").count(), 1);
  assert.equal(await page.locator(".th-r .ring.att").count(), 1);
  assert.equal(await page.locator(".th-r .ring.done").count(), 1);
  await page.screenshot({ path: join(shots, label + ".png"), fullPage: true, animations: "disabled" });
  await page.locator('[data-preview="t2"]').click();
  assert.match(await page.locator("#heroMain").innerText(), /等待你确认/);
  await page.locator('[data-preview="approve"]').click();
  assert.match(await page.locator("#heroMain").innerText(), /已确认，节点已唤醒续跑/);
  assert.equal(await page.locator('[data-preview="t2"] .ring.run').count(), 1);
  assert.match(await page.locator("#mobileFloat").textContent(), /已确认续跑/);
  await page.locator('[data-preview="t3"]').click();
  assert.match(await page.locator("#heroMain").innerText(), /已自动回复至原飞书群/);
  await page.locator('[data-preview="dev"]').click();
  await page.locator('[data-preview="t4"]').click();
  assert.equal(await page.locator('[data-preview="t4"] .ring.read').count(), 0);
  assert.equal(await page.locator("#heroMain .status-chip .ring.read").count(), 1);
  assert.equal(await page.locator('[data-preview="dev"] .fold-cnt').count(), 0);
  await page.locator('[data-preview="ella"]').click();
  assert.equal(await page.locator('[data-preview="t1"]').count(), 0);
  assert.equal(await page.locator(".pai-r .ring").count(), 0);
  if (publishedFixture) {
    const link = page.locator('[data-target="mac-arm"] a');
    assert.match(await link.getAttribute("href"), /fixture-dmg\/download$/);
    assert.match(await page.locator('[data-target="mac-arm"]').innerText(), /v1\.2\.3.*MB/s);
    await page.locator('[data-target="mac-arm"] .qr-action').click();
    assert.equal(await page.locator("#releaseDialog[open] #modalQr svg").count(), 1);
    assert.equal(await page.locator("#modalDownload").getAttribute("href"), await link.getAttribute("href"));
    assert.match(await page.locator("#modalChecksum").innerText(), /SHA-256：a{64}/);
    await page.locator("#modalQr").screenshot({ path: join(shots, label + "-qr.png") });
    await page.keyboard.press("Escape");
    assert.equal(await page.locator("#releaseDialog[open]").count(), 0);
    await page.getByRole("button", { name: "扫码下载 APK" }).click();
    assert.match(await page.locator("#modalDownload").getAttribute("href"), /fixture-apk\/download$/);
    await page.locator("#modalClose").click();
  } else {
    // Verify what the live API actually returned, not hardcoded version text.
    const statusRows = await page.locator(".release-row").evaluateAll(rows => rows.map(row => [row.dataset.target, row.dataset.state]));
    assert.ok(statusRows.length >= 7);
    if (fixture) assert.ok(statusRows.every(([_target, state]) => state === "unpublished"));
    console.log(label, JSON.stringify(statusRows));
  }
  assert.equal(requests.some(raw => /^\/(?:oauth2|login|api|identity-api|notifications|ws)(?:\/|$)/.test(new URL(raw).pathname)), false, requests.join("\n"));
  assert.equal(requests.filter(raw => new URL(raw).pathname === publicApi).length, 9);
  assert.equal(await page.evaluate(() => localStorage.length + sessionStorage.length), 0);
  assert.deepEqual(failure, []);
  console.log(label, "PASS", responses.length, "responses; no auth, error, failed request or clipping");
}

(async () => {
  const browser = await chromium.launch({ channel: "chrome", headless: true });
  try {
    for (const theme of ["dark", "light"]) {
      for (const mobile of [false, true]) {
        const device = mobile ? "android" : "macos";
        const context = await browser.newContext({
          colorScheme: theme, reducedMotion: "reduce", locale: "zh-CN",
          viewport: mobile ? { width: 390, height: 844 } : { width: 1440, height: 1000 },
          isMobile: mobile, hasTouch: mobile,
          ...(mobile ? { userAgent: "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Mobile Safari/537.36" } : {}),
        });
        try {
          assert.equal((await context.cookies()).length, 0);
          const page = await context.newPage();
          await check(page, url, theme + "-" + (mobile ? "mobile" : "desktop"), theme, device);
          assert.equal((await context.cookies()).length, 0);
        } finally { await context.close(); }
      }
    }
    // Existing workbench PWA visitors must also reach the independent page.
    // Install its actual SW only in this disposable context, then navigate the
    // URL without a trailing slash and exercise the exact-path rule.
    if (!fixture) {
      const context = await browser.newContext({ colorScheme: "dark" });
      try {
        const page = await context.newPage();
        await page.goto(url);
        await page.evaluate(async () => {
          await navigator.serviceWorker.register("/skiff/sw.js", { scope: "/skiff/" });
          await navigator.serviceWorker.ready;
        });
        await page.waitForFunction(() => !!navigator.serviceWorker.controller);
        await check(page, url.replace(/\/$/, ""), "existing-pwa", "dark", "macos");
      } finally { await context.close(); }
    }
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });

// Run against the loopback build:preview with an in-memory clipboard.
const assert = require("node:assert/strict");
const { join } = require("node:path");
const { chromium, webkit } = require("playwright");
const { selectMatrix } = require("../../../../tests/shared/browser.cjs");
const base = new URL(process.env.SKIFF_QA_URL);
assert.equal(base.hostname, "127.0.0.1");

async function check(engine, theme) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({channel:"chrome"}));
  try {
    const page = await browser.newPage({viewport:{width:1280,height:840}});
    page.setDefaultTimeout(8000);
    await page.route("**/*", route => {
      const url = new URL(route.request().url());
      return url.origin === base.origin && !/^\/(identity-api|api)\//.test(url.pathname) ? route.continue() : route.abort();
    });
    await page.addInitScript(theme => {
      localStorage.setItem("skiff.language", "en");
      localStorage.setItem("skiff.theme", theme);
      Object.defineProperty(navigator, "clipboard", {value:{async writeText(text) { window.copied = text; }}});
    }, theme);
    await page.goto(base.href);
    const click = name => page.getByRole("button", {name,exact:true}).click();
    await page.locator(".account-button").click();
    await click("Account");
    await click("+ Create");
    const dialog = page.locator("dialog[open]").last();
    await dialog.locator("input").fill("Browser preview");
    await click("Create");
    await dialog.getByText("Verify your identity", {exact:true}).waitFor();
    await dialog.locator("input").fill("123456");
    await click("Verify and continue");
    const token = dialog.locator(".account-secret code");
    await token.waitFor();
    const started = Date.now();
    await click("Copy");
    const toast = dialog.locator(".toast[data-passive]");
    assert.equal(await toast.innerText(), "Copied");
    assert(await token.evaluate(el => el.textContent.startsWith("preview-only-") && el.textContent === window.copied));
    await toast.evaluate(el => Promise.all(el.getAnimations().map(a => a.finished)));
    await page.screenshot({path:join(process.env.SKIFF_QA_DIR, `${engine}-${theme}.png`)});
    const box = await toast.boundingBox(), modal = await dialog.boundingBox();
    const stack = await dialog.locator(".toast-stack").boundingBox();
    await toast.waitFor({state:"detached", timeout:4500});
    console.log(engine, browser.version(), theme, box, {stackHeight:stack.height, modalTop:modal.y, elapsedMs:Date.now()-started});
    assert(await token.isVisible());
    assert.equal(stack.height, box.height);
    assert.equal(box.y, 64);
    assert(Math.abs(box.x + box.width/2 - page.viewportSize().width/2) < 1);
    assert(box.height <= 48 && box.y + box.height < modal.y, "Copied covers the dialog or stretches vertically");
  } finally { await browser.close(); }
}

(async () => {
  for (const args of selectMatrix(["webkit","chrome"], ["light","dark"])) await check(...args);
})().catch(error => { console.error(error); process.exitCode = 1; });

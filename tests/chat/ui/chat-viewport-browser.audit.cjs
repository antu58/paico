// Run with SKIFF_QA_URL pointing to a VITE_MODE=preview dev server.
// Disposable Chrome contexts only. Reduced heights model a docked keyboard.
const {openTasks} = require("../../shared/task-navigation.cjs");
const assert = require("node:assert/strict");
const {chromium} = require("playwright");
const {join} = require("node:path");

async function verify(browser, lang, theme) {
  const page = await browser.newPage({
    viewport: {width:390,height:844}, hasTouch:true, isMobile:true,
    colorScheme:theme, locale:lang==="zh"?"zh-CN":"en-US", serviceWorkers:"block"
  });
  try {
    page.setDefaultTimeout(6000);
    await page.goto(process.env.SKIFF_QA_URL || "http://127.0.0.1:49385/");
    const signedIn = page.locator('[data-auth-state="signed-in"]');
    await signedIn.waitFor();
    await page.evaluate(async ({lang,theme}) => {
      localStorage.setItem("skiff.theme",theme);
      localStorage.setItem("skiff.language",lang);
      const {previewSeed} = await import("/src/api/seed.ts");
      const state = previewSeed(lang);
      const chat = state.sessions.find(s => s.session_id === "session-search-recent");
      chat.bot_id = state.bots.find(b => b.kind === "secretary").bot_id;
      chat.title = "Release · 版本发布验收记录 / Cross-platform acceptance and accessibility";
      state.sessions = [chat];
      state.workers = [];
      localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
    }, {lang,theme});
    await page.reload();
    await page.locator(".sidebar-session-row").filter({hasText:"Release"}).tap();
    const composer = page.locator(".composer textarea");
    await composer.waitFor();
    const draft = "确认上线前的设备与各平台负责人。\nPlease verify the full release checklist before publishing.";
    const frame = () => page.locator(".composer").evaluate(el => {
      const style = getComputedStyle(el);
      return [style.borderColor, style.boxShadow];
    });
    await composer.blur();
    const idle = await frame();
    assert.equal(idle[1], "none");
    const measure = async text => {
      await composer.fill(text);
      await composer.press("End");
      assert.equal(await composer.inputValue(), text);
      return composer.evaluate(el => [el.clientHeight, el.scrollHeight, el.scrollTop, el.selectionEnd]);
    };
    const [one] = await measure("One");
    const lines = "One\nTwo\nThree\nFour";
    const [four, content] = await measure(lines);
    assert.ok(four > one && four === content);
    for (const value of [lines + "\nFive", "自动折行 ".repeat(80)]) {
      const [height, scroll, top, caret] = await measure(value);
      assert.equal(caret, value.length);
      // Chrome may leave the last few pixels of the 24px line’s leading outside the viewport.
      assert.ok(height === four && top > 0 && Math.abs(top + height - scroll) <= 4, JSON.stringify({height, four, scroll, top}));
    }
    assert.equal((await measure("One"))[0], one);
    await composer.fill(draft);
    const focused = await frame();
    assert.equal(focused[1], "none");
    assert.notEqual(focused[0], idle[0]);
    const header = page.locator(".compact-chat-heading");
    await header.locator(".chat-heading strong").waitFor();
    assert.equal(await header.locator(".pai-motion").count(), 1);
    assert.equal(await header.locator(".status-dot").count(),0);
    assert.doesNotMatch(await header.locator(".chat-heading").innerText(), /在线|Online/);
    const inside = async locator => {
      const {width,height} = page.viewportSize();
      const box = await locator.boundingBox();
      assert.ok(box && box.width > 0 && box.height > 0 && box.x >= -1 && box.y >= -1 &&
        box.x+box.width <= width+1 && box.y+box.height <= height+1, JSON.stringify({width,height,box}));
    };
    const resize = async (width,height) => {
      await page.setViewportSize({width,height});
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    };
    const scroll = page.locator(".chat-scroll");
    for (const [width,height] of [[390,480],[624,448],[320,320],[768,560],[1024,680],[390,844]]) {
      await resize(width,height);
      await page.waitForFunction(() => {
        const list = document.querySelector(".chat-scroll");
        return list.clientHeight > 0 && Math.abs(list.scrollHeight-list.scrollTop-list.clientHeight) < 2;
      });
      await inside(composer);
      await inside(page.locator(".composer-attach"));
      await inside(page.locator(".send-button"));
      assert.equal(await composer.inputValue(), draft);
      assert.equal(await page.locator(".bot-workspace").getAttribute("data-session-id"),"session-search-recent");
      if (process.env.SKIFF_QA_DIR && (height===320 || height===844))
        await page.screenshot({path:join(process.env.SKIFF_QA_DIR,lang+"-"+width+"-"+height+".png")});
    }
    await scroll.evaluate(el => new Promise(resolve => {
      el.addEventListener("scroll", () => resolve(), {once:true});
      el.scrollTop = 0;
    }));
    await resize(390,500);
    assert.equal(await scroll.evaluate(el=>el.scrollTop),0);
    await resize(320,568);
    await openTasks(page,lang);
    for(const button of await page.locator(".tasks-top button").all()) await inside(button);
    await page.locator(".tasks-top .new-task").click();
    await inside(page.locator("dialog[open]").last());
    console.log("PASS", lang, theme);
  } finally {
    await page.context().close();
  }
}
(async()=>{
  const {selectCases} = require("../../shared/browser.cjs");
  const cases = selectCases([["zh","dark"],["en","light"]]);
  const browser = await chromium.launch({channel:"chrome"});
  try {
    for (const row of cases) await verify(browser,...row);
  } finally { await browser.close(); }
})().catch(error=>{console.error(error);process.exitCode=1});

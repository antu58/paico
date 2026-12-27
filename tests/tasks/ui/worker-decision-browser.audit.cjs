// Local preview fixtures only.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4198/";
mkdirSync(out, {recursive: true});

async function run() {
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases = selectMatrix(["dark","light"], ["zh","en"], [1440,390]);
  const browser = await chromium.launch({
    channel: "chrome",
    executablePath: process.env.CHROME_PATH,
    headless: true,
  });
  const results = [];
  try {
    for (const [theme,lang,width] of cases) {
      const mobile = width === 390;
      const t = (zh,en) => lang === "zh" ? zh : en;
      const prefix = `${theme}-${lang}-${width}`;
      const context = await browser.newContext({viewport:{width,height:mobile ? 844 : 1000}, colorScheme:theme, locale:t("zh-CN","en-US"), hasTouch:mobile, reducedMotion:"reduce"});
      await context.addInitScript(({theme,lang}) => {
        localStorage.setItem("skiff.theme", theme);
        localStorage.setItem("skiff.language", lang);
      },{theme,lang});
      const page = await context.newPage();
      page.setDefaultTimeout(7000);
      const errors = [];
      page.on("pageerror", error => errors.push(error.message));
      const screenshot = name => page.screenshot({path:join(out,`${prefix}-${name}.png`),animations:"disabled"});
      const checkBounds = async locator => {
        const bounds = await locator.evaluate(el => {
          const r=el.getBoundingClientRect();
          return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,width:el.clientWidth,scroll:el.scrollWidth,height:innerHeight};
        });
        assert.ok(bounds.left>=-1&&bounds.right<=width+1&&bounds.scroll<=bounds.width+1, JSON.stringify(bounds));
        return bounds;
      };
      await page.goto(url);
      await page.locator('[data-auth-state="signed-in"]').waitFor();
      await page.locator(".context-sidebar:visible .sidebar-pai-main").filter({hasText:t("开发派派","Dev Pai")}).click();
      const select = async title => {
        const details=page.locator(".bot-panel:visible");
        if (!await details.count())
          await page.getByRole("button",{name:/展开\s*派派详情|Expand Pai Details/}).click();
        await details.getByRole("button",{name:t("话题","Topics"),exact:true}).click();
        await details.locator(".session-row").filter({hasText:title}).click();
      };
      const card = page.locator(".worker-decision-card");
      await select(t("文档访问权限","Document access"));
      await card.waitFor();
      assert.equal(await card.locator("code").textContent(),"/Users/demo/Documents/Skiff/Project Notes");
      assert.ok((await card.innerText()).includes(t("派派协作","PaiCo")));
      assert.equal(await card.getByText(t("系统权限受阻","Permission needed"),{exact:true}).count(),1);
      assert.equal(await card.locator(".decision-option").count(),1);
      await card.scrollIntoViewIfNeeded();
      await checkBounds(card);
      assert.equal(await card.locator(".worker-decision-guide").evaluate(el => getComputedStyle(el).borderTopWidth), "0px");
      await screenshot("permission");
      assert.ok(await card.locator("button.primary").isDisabled());
      await card.locator(".decision-option").click();
      await card.locator("button.primary").click();
      await card.getByText(t("已完成决策","Decision submitted"),{exact:true}).waitFor();
      assert.equal(await card.locator("button").count(),0);
      await page.locator(".chat-scroll").getByText(t("已收到你的确认，任务已恢复并模拟完成。","Decision received. The task resumed and completed (preview)."),{exact:true}).waitFor();
      await select(t("文档整理方案","Document organization"));
      await card.waitFor();
      assert.equal(await card.getByText(t("需要决策","Decision needed"),{exact:true}).count(),1);
      assert.equal(await card.locator(".decision-option").count(),2);
      await card.scrollIntoViewIfNeeded();
      await checkBounds(card);
      for (const action of await card.locator("button").all()) {
        await checkBounds(action);
        assert.ok((await action.boundingBox()).height >= (mobile ? 44 : 34));
      }
      await page.mouse.move(1,1);
      const first = card.locator(".decision-option").first();
      assert.ok((await first.boundingBox()).height >= 44);
      await first.click();
      assert.equal(await first.getAttribute("aria-pressed"), "true");
      await first.click();
      assert.ok(await card.locator("button.primary").isDisabled());
      assert.equal(await card.locator(".worker-decision-cancel").evaluate(el => getComputedStyle(el).borderTopWidth), "0px");
      await screenshot("decision");
      await card.locator("input").fill(t("保留文档日期","Keep document dates"));
      assert.ok(await card.locator("button.primary").isEnabled());
      await card.locator(".worker-decision-cancel").click();
      await card.getByText(t("已取消","Canceled"),{exact:true}).waitFor();
      assert.deepEqual(errors,[],prefix);
      results.push({prefix,passed:true});
      console.log(prefix,"passed");
      await context.close();
    }
    writeFileSync(join(out,"results.json"),JSON.stringify(results,null,2));
  } finally {
    await browser.close();
  }
}
run().catch(error=>{ console.error(error); process.exitCode=1; });

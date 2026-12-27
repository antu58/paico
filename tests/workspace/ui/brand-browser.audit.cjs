// Run against an isolated preview build with NODE_PATH resolving Playwright.
// Verifies the localized brand, Pai terminology, and the unchanged deletion phrase.
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");
const { chromium } = require("playwright");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:54682/";
const shots = process.env.SKIFF_QA_DIR;
assert.equal(new URL(url).hostname, "127.0.0.1");
mkdirSync(shots, { recursive:true });

(async () => {
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases = selectMatrix(["zh","en"], ["light","dark"], [1440,390]);
  const browser = await chromium.launch({channel:"chrome", headless:true});
  try {
    for (const [lang,theme,width] of cases) {
      const zh = lang === "zh", mobile = width < 768;
      const t = (a,b) => zh ? a : b;
      const context = await browser.newContext({viewport:{width,height:900}, locale:zh?"zh-CN":"en-US", colorScheme:theme, reducedMotion:"reduce", serviceWorkers:"block"});
      try {
        await context.addInitScript(({lang,theme}) => {
          localStorage.setItem("skiff.language",lang);
          localStorage.setItem("skiff.theme",theme);
        }, {lang,theme});
        const page = await context.newPage();
        await page.route("**/*", route => new URL(route.request().url()).hostname === "127.0.0.1" ? route.continue() : route.abort());
        page.setDefaultTimeout(10000);
        const errors = [];
        page.on("pageerror", error => errors.push(error.message));
        const button = (scope,name) => scope.getByRole("button",{name,exact:true});
        const capture = async (name, target) => {
          await page.evaluate(() => document.fonts.ready);
          assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1));
          if (target) {
            const b = await target.boundingBox();
            assert.ok(b && b.x >= -1 && b.y >= -1 && b.x+b.width <= width+1 && b.y+b.height <= 901, JSON.stringify(b));
          }
          await page.screenshot({path:join(shots,`${lang}-${theme}-${width}-${name}.png`), animations:"disabled"});
        };
        await page.goto(url);
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        assert.equal(await page.title(),t("派派协作","PaiCo"));
        const manifest = await page.evaluate(async () => (await fetch(document.querySelector('link[rel="manifest"]').href)).json());
        assert.equal(manifest.name,"派派协作 · PaiCo");
        assert.equal(manifest.short_name,"派派协作");
        // The Operations overlay ships the same stand-alone SVG; check actual rendered pixels.
        assert.ok(await page.evaluate(async theme=>{
          const pixels=async src=>{
            const img=new Image();img.src=src;await img.decode();
            const canvas=document.createElement("canvas");canvas.width=canvas.height=64;
            canvas.getContext("2d").drawImage(img,0,0,64,64);
            return canvas.toDataURL();
          };
          const link=document.querySelector('link[data-app-favicon]');
          return matchMedia('(prefers-color-scheme: dark)').matches===(theme==="dark") &&
            link.href.endsWith(`/icon-${theme}.svg`) &&
            await pixels("favicon.svg")===await pixels(`icon-${theme}.svg`);
        },theme),"favicon must render the official system appearance");
        const sidebar = page.locator(".context-sidebar:visible");
        if (mobile && !await sidebar.count()) await page.locator(".mobile-list-button").click();
        await sidebar.waitFor();
        await button(page,t("新建派派","New Pai")).click();
        const create = page.getByRole("dialog",{name:t("新建派派","New Pai")});
        await create.waitFor();
        await create.getByLabel(t("派派名称","Pai name")).waitFor();
        await create.getByLabel(t("你需要它做什么","What do you need it to do?")).waitFor();
        await capture("create",create);
        await button(create,t("关闭","Close")).click();
        const owner = sidebar.locator(".sidebar-pai-main").filter({hasText:t("开发派派","Dev Pai")});
        assert.equal(await owner.evaluate(el=>el.tagName),"BUTTON");
        await owner.click();
        const panel = page.locator(".bot-panel:visible");
        if (!await panel.count()) await button(page,mobile?t("展开 派派详情","Expand Pai Details"):t("展开派派详情","Expand Pai Details")).click();
        await panel.waitFor();
        assert.equal(await panel.getAttribute("aria-label"),t("派派详情","Pai Details"));
        await button(panel,t("信息","Info")).click();
        await button(panel,t("派派更多操作","More Pai actions")).click();
        await button(page.locator(".agent-menu:visible"),t("删除","Delete")).click();
        const deletion = page.locator("dialog.member-delete-modal[open]");
        await deletion.waitFor();
        assert.equal(await deletion.locator("h2").innerText(),t("删除派派「开发派派」",'Delete Pai "Dev Pai"'));
        const phrase=t("我确认删除开发派派","I confirm deleting Dev Pai");
        assert.ok((await deletion.innerText()).includes(phrase));
        const input=deletion.getByLabel(t("删除确认口令","Deletion confirmation phrase"));
        const confirm=button(deletion,t("删除","Delete"));
        await input.fill(phrase+"!");
        assert.ok(await confirm.isDisabled());
        await input.fill(phrase);
        assert.ok(await confirm.isEnabled());
        await capture("delete",deletion);
        await button(deletion,t("取消","Cancel")).click();
        await deletion.waitFor({state:"detached"});
        if (!mobile) {
          // Preview-only remote desktop has its own visible About label.
          await page.keyboard.press("Escape");
          await require("../../shared/browser.cjs").previewDevices(page);
          await button(page.locator(".rail"),t("设备","Devices")).click();
          await page.locator(".device-node-card").filter({hasText:t("研发 Mac","Dev Mac")}).click();
          await button(page,t("设备更多操作","More device actions")).click();
          await button(page,t("远程桌面","Remote desktop")).click();
          const demo = page.locator(".desktop-preview");
          await demo.waitFor();
          assert.equal(await demo.locator(".desktop-preview-bar").innerText(),t("派派协作桌面端 · 演示画面","PaiCo Desktop · Preview"));
          await button(demo,t("关于派派协作","About PaiCo")).click();
          const about = demo.locator(".desktop-preview-window");
          await about.waitFor();
          assert.ok((await about.innerText()).includes(t("关于派派协作","About PaiCo")));
        }
        assert.deepEqual(errors,[]);
        console.log(`PASS ${lang} ${theme} ${width}`);
      } finally { await context.close(); }
    }
  } finally { await browser.close(); }
  console.log("PASS: PaiCo / 派派协作, localized Pai creation and details, exact deletion confirmation");
})().catch(error=>{console.error(error);process.exitCode=1;});

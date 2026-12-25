// VITE_MODE=preview; run with NODE_PATH resolving Playwright. Every browser
// context and the optional Electron bridge use isolated synthetic state.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4198/";
mkdirSync(out, {recursive: true});

async function run() {
  const browser = await chromium.launch({
    channel: "chrome",
    executablePath: process.env.CHROME_PATH,
    headless: true,
  });
  const results = [];
  try {
    for (const theme of ["dark", "light"]) for (const lang of ["zh", "en"]) for (const width of [1440, 390]) {
      const mobile = width === 390;
      const t = (zh,en) => lang === "zh" ? zh : en;
      const prefix = `${theme}-${lang}-${width}`;
      const context = await browser.newContext({viewport:{width,height:mobile ? 844 : 1000}, colorScheme:theme, locale:t("zh-CN","en-US"), hasTouch:mobile, reducedMotion:"reduce"});
      await context.addInitScript(({theme,lang,mobile}) => {
        localStorage.setItem("skiff.theme", theme);
        localStorage.setItem("skiff.language", lang);
        if (!mobile) {
          let preventSleep = true;
          window.skiffDesktop = {
            isDesktop:true, appVersion:"0.1.0", hostname:"MacBook Pro",
            windowChrome:{platform:"darwin",immersive:true,titleBarHeight:42,controlsSide:"left",insetLeft:75,insetRight:0},
            runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac",os_version:"macOS 15.4",allowed_repos:["/Users/demo/Legacy"]}),
            powerSettings:async()=>({preventSleep}), setPreventSleep:async value=>({preventSleep:preventSleep=value}),
            onPowerSettingsChanged:()=>()=>{}, receiveDir:async()=>"/Users/demo/Downloads",
            selectReceiveDir:async()=>"/Users/demo/Documents",resetReceiveDir:async()=>"/Users/demo/Downloads",
            serverSettings:async()=>({baseUrl:"http://127.0.0.1:4198",clientId:"fixture",proxyMode:"system",proxyUrl:""}),
            readAvatarCache:async()=>null,writeAvatarCache:async()=>true,setTitleBarTheme:async()=>{},
          };
        }
      },{theme,lang,mobile});
      const page = await context.newPage();
      page.setDefaultTimeout(7000);
      const errors = [];
      page.on("pageerror", error => errors.push(error.message));
      const screenshot = name => page.screenshot({path:join(out,`${prefix}-${name}.png`),animations:"disabled"});
      const nav = name => page.locator(mobile ? ".mobile-nav" : ".rail").getByRole("button",{name,exact:true}).click();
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
      if (mobile) {
        await nav(t("我的","Me"));
        await checkBounds(page.locator(".profile-page"));
      } else {
        await page.locator(".account-button").click();
        await page.locator(".account-options:visible").getByRole("button",{name:t("设置","Settings"),exact:true}).click();
        const settings=page.locator(".settings-dialog");
        await settings.getByRole("button",{name:t("本机设备","Local Device"),exact:true}).click();
        await settings.getByText(t("防止电脑休眠","Prevent computer sleep"),{exact:true}).waitFor();
        await settings.getByText(t("文件接收目录","Incoming files directory"),{exact:true}).waitFor();
        assert.equal(await settings.locator(".settings-block").filter({hasText:t("文件接收目录","Incoming files directory")}).count(),1);
        assert.equal(await settings.getByText(/授权工作目录|Authorized working directories|添加目录|Add directory|Legacy/).count(),0);
        await checkBounds(settings);
        await screenshot("settings");
        await page.keyboard.press("Escape");
      }
      await page.evaluate(async()=>{
        const {api}=await import("/src/api/index.ts");
        const {fixtureHosts}=await import("/src/hostFixture.ts");
        api.hosts=fixtureHosts(JSON.parse(localStorage.getItem("skiff.preview.v2")));
      });
      await nav(t("设备","Devices"));
      await page.locator(".context-sidebar:visible .device-node-card").filter({hasText:t("研发 Mac","Dev Mac")}).click();
      const sections=page.locator(".detail-inner .section-heading h3");
      assert.deepEqual(await sections.allTextContents(),[t("设备信息","Device Info"),t("存储空间","Storage"),t("工作文件夹","Working folders"),t("智能体","Agents"),t("第三方工具","Third-Party Tools")]);
      assert.deepEqual(await page.locator(".working-folder strong").allInnerTexts(),["Projects","Research"]);
      assert.equal(await page.getByRole("button",{name:t("在设置中管理","Manage in Settings")}).count(),0);
      await checkBounds(page.locator(".detail-inner"));
      await screenshot("node");
      await page.locator(".node-title-row .node-more").click();
      await page.locator(".node-menu .device-delete").waitFor();
      await screenshot("node-menu");
      await page.keyboard.press("Escape");
      await nav(t("对话","Chats"));
      const select = async (title) => {
        if (mobile && !(await page.locator(".context-sidebar:visible").count())) await page.locator(".mobile-list-button:visible").click();
        const target=page.locator(".context-sidebar:visible .session-row").filter({hasText:title});
        if (!(await target.count())) {
          await page.locator(".context-sidebar:visible .sidebar-pai-main").filter({hasText:t("开发派派","Dev Pai")}).click();
          if (mobile && !(await target.isVisible())) await page.locator(".mobile-list-button:visible").click();
        }
        await target.click();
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
      await screenshot("permission-handled");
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
      await screenshot("decision-handled");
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

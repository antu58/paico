// npm --prefix apps/web run build:preview
// npm --prefix apps/web run preview -- --host 127.0.0.1 --port 46371 --strictPort
// Run in a Node environment resolving Playwright. Never uses the normal Chrome profile.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");
const base = new URL(process.env.SKIFF_QA_URL || "http://127.0.0.1:46371/");
const out = process.env.SKIFF_QA_DIR;
const chromePath = process.env.CHROME_PATH || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
assert(["127.0.0.1", "localhost"].includes(base.hostname), "Use an isolated local preview");
assert(out, "Set SKIFF_QA_DIR to a temporary screenshot directory");
mkdirSync(out,{recursive:true});

async function run() {
  const browser = await chromium.launch({ executablePath:chromePath,headless:true });
  const cases = [1280,1380,390].flatMap(width=>["light","dark"].flatMap(theme=>["en","zh"].map(lang=>({width,theme,lang}))));
  cases.push({width:1380,theme:"dark",lang:"zh",shell:"darwin"},{width:1280,theme:"light",lang:"en",shell:"win32"});
  try {
    for (const {width,theme,lang,shell} of cases) {
      const mobile = width === 390;
      const t = (zh,en) => lang === "zh" ? zh : en;
      const name = [shell || "web",width,theme,lang].join("-");
      const context = await browser.newContext({viewport:{width,height:mobile?844:862},hasTouch:mobile,colorScheme:theme,reducedMotion:"reduce",locale:t("zh-CN","en-US"),serviceWorkers:"block"});
      const page = await context.newPage();
      try {
        const blocked = [], errors = [];
        await context.route("**/*", route => {
          const target = new URL(route.request().url());
          if (target.origin === base.origin) {
            if (target.pathname.includes("/api/v1/cloud/")) blocked.push(target.pathname);
            return route.continue();
          }
          if (target.hostname === "example.invalid") return route.fulfill({body:"Offline authorization fixture",contentType:"text/plain"});
          blocked.push(target.hostname);
          return route.abort();
        });
        await context.addInitScript(({lang,theme,shell})=>{
          localStorage.setItem("skiff.language",lang);localStorage.setItem("skiff.theme",theme);
          if (shell) window.skiffDesktop={isDesktop:true,hostname:"QA desktop",windowChrome:{platform:shell,immersive:true,titleBarHeight:42,
            controlsSide:shell==="win32"?"right":"left",customWindowControls:shell==="win32",insetLeft:shell==="win32"?0:75,insetRight:0},
            serverSettings:async()=>({baseUrl:location.origin,clientId:"preview",proxyMode:"system",proxyUrl:""}),
            setTitleBarTheme:async()=>{},runnerStatus:async()=>({running:false,configured:false}),
            readAvatarCache:async()=>null,writeAvatarCache:async()=>false};
        },{lang,theme,shell});
        await context.grantPermissions(["clipboard-read","clipboard-write"],{origin:base.origin});
        page.on("pageerror",error=>errors.push(error.message));
        const go = scenario => page.goto(new URL(`?previewCloud=${scenario}`,base).href);
        const button = (zh,en,scope=page) => scope.getByRole("button",{name:t(zh,en),exact:true});
        const snap = async (step,selector) => {
          const anchor=page.locator(selector);
          await anchor.waitFor();
          const box=await anchor.boundingBox();
          assert(box && box.x >= -1 && box.x + box.width <= width + 1, `${name}/${step}: horizontal overflow`);
          const overflow = await page.evaluate(()=>document.documentElement.scrollWidth > innerWidth);
          assert(!overflow, `${name}/${step}: viewport overflow`);
          await page.screenshot({path:join(out,`${name}-${step}.png`),animations:"disabled"});
        };
        await go("onboarding");
        page.setDefaultTimeout(6000);
        const modal=page.locator("dialog.cloud-modal");
        await snap("accounts",".cloud-wizard .cloud-accounts");
        assert.equal(await page.locator(".cloud-account-row").count(),7);
        assert(!/Codex|CLI|Agy|Cursor/.test(await page.locator(".cloud-wizard").innerText()));
        await button("登录 ChatGPT 账号","Sign in to ChatGPT").click();
        await button("使用设备码","Use device code").click();
        await snap("device",".cloud-device-code");
        await button("取消","Cancel",modal).click();
        await button("登录 Claude 账号","Sign in to Claude").click();
        await button("复制授权码","Copy authorization code").click();
        await snap("callback",".cloud-callback-input");
        await modal.locator(".cloud-callback-input").fill("preview-code#state");
        await button("提交","Submit",modal).click();
        await modal.waitFor({state:"hidden"});
        await button("添加 API Key","Add API key").click();
        const fields=modal.locator("input");
        await modal.locator("select").selectOption("openai-completions");
        await snap("custom","dialog.cloud-modal");
        await fields.nth(0).fill("Fixture");
        await fields.nth(1).fill("https://models.example.invalid/v1");
        await fields.nth(2).fill("single-model");
        await fields.nth(3).fill("preview-key-material");
        await button("保存","Save",modal).click();
        await page.locator(".cloud-key-edit").waitFor();
        await page.locator(".cloud-choice").first().click();
        await modal.locator("select").first().selectOption("oauth_anthropic");
        await modal.locator("select").nth(1).selectOption("anthropic-pro");
        await modal.locator("select").nth(2).selectOption("low");
        await snap("thinking","dialog.cloud-modal");
        await modal.locator("select").nth(1).selectOption("anthropic-fast");
        assert.equal(await modal.locator("select").count(),3);
        assert(await modal.locator("select").nth(2).isDisabled());
        await button("保存","Save",modal).click();
        await page.locator('[data-session-id="session-preview-welcome"]').first().waitFor();
        async function cloudDevice() {
          if(mobile) await page.locator(".mobile-nav").getByRole("button",{name:t("我的","Me"),exact:true}).click();
          else await page.locator(".account-button").click();
          await page.locator(".pai-engine-entry:visible").click();
        }
        await cloudDevice();
        await snap("settings",".cloud-accounts");
        await page.locator(".cloud-key-edit").click();
        assert.equal(await modal.locator('input[type="password"]').inputValue(),"");
        await button("取消","Cancel",modal).click();
        await button("测试","Test").click();
        await button("测试连接","Test connection",modal).click();
        await button("停用","Disable").click();
        await button("启用","Enable").click();
        await button("移除 Claude","Remove Claude").click();
        await snap("confirm","dialog.cloud-modal");
        await button("取消","Cancel",modal).click();
        const persisted=await page.evaluate(()=>JSON.stringify([...Object.entries(localStorage),...Object.entries(sessionStorage)]));
        assert(!/DEMO-CODE|preview-key-material|preview-code|example\.invalid|auth_url|available_engines/.test(persisted),"Authorization data was persisted");
        await go("platform");
        await cloudDevice();
        await snap("platform",".cloud-accounts");
        assert.equal(await page.locator(".cloud-account-row,.cloud-accounts .section-heading button").count(),0);
        assert.deepEqual(blocked,[]);assert.deepEqual(errors,[]);
        console.log(`${name}: passed`);
      } finally { await context.close(); }
    }
  } finally { await browser.close(); }
}
run().catch(error=>{console.error(error);process.exitCode=1;});

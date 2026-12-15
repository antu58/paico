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
        const wizard=page.locator(".cloud-wizard");
        await button("登录 Codex","Sign in to Codex",wizard).waitFor();
        assert.equal(await page.locator(".app-shell").count(),0);
        assert(await button("下一步","Next",wizard).isDisabled());
        await snap("1-agents",".cloud-wizard");
        await button("登录 Codex","Sign in to Codex",wizard).click();
        await page.locator(".cloud-device-code code").waitFor();
        assert.equal(await page.locator(".cloud-device-code code").textContent(),"DEMO-CODE");
        assert.equal(await page.locator(".cloud-auth-link").getAttribute("rel"),"noopener noreferrer");
        await button("复制设备码","Copy code").click();
        assert.equal(await page.evaluate(()=>navigator.clipboard.readText()),"DEMO-CODE");
        await snap("2-device-code",".cloud-login-card");
        await button("下一步","Next",wizard).click();
        assert.deepEqual(await wizard.locator("select").evaluateAll(els=>els.map(el=>el.value)),["codex","codex-mini","medium"]);
        await snap("3-chat",".cloud-wizard");
        await button("下一步","Next",wizard).click();
        assert.deepEqual(await wizard.locator("select").evaluateAll(els=>els.map(el=>el.value)),["codex","codex-max","high"]);
        await snap("4-execution",".cloud-wizard");
        await button("开始使用","Get Started",wizard).click();
        await page.locator('.bot-workspace[data-session-id="session-preview-welcome"]').waitFor();
        assert.equal(await page.getByText(t("你好，我是艾拉。今天想一起做点什么？","Hi, I’m Ella. What would you like to work on today?"),{exact:true}).count(),1);
        await snap("5-welcome",".bot-workspace");
        async function cloudDevice() {
          if(mobile) await page.locator(".mobile-nav").getByRole("button",{name:t("我的","Me"),exact:true}).click();
          else await page.locator(".account-button").click();
          await page.locator(".pai-engine-entry:visible").click();
        }
        await cloudDevice();
        const cards = page.locator(".cloud-model-card");
        await cards.nth(1).waitFor();
        await cards.first().locator("select").nth(1).selectOption("codex-fast");
        assert.deepEqual(await cards.first().locator("select").evaluateAll(els=>els.map(el=>el.value)),["codex","codex-fast",t("不可调节","Not adjustable")]);
        await cards.nth(1).locator("select").nth(2).selectOption("medium");
        assert.equal(await cards.nth(1).locator("select").nth(2).inputValue(),"medium");
        await snap("6-cloud-models",".cloud-model-cards");
        await button("添加智能体","Add agent").click();
        const dialog=page.locator("dialog.cloud-modal");
        await snap("7-add-agents","dialog.cloud-modal");
        await button("登录 Claude Code","Sign in to Claude Code",dialog).click();
        await dialog.locator('.cloud-callback-input').waitFor();
        if (name === "web-1280-light-en") {
          const opened = context.waitForEvent("page");
          await dialog.locator(".cloud-auth-link").click();
          const authorization = await opened;
          await authorization.getByText("Offline authorization fixture").waitFor();
          assert.equal(await authorization.evaluate(()=>window.opener), null);
          await authorization.close();
        }
        await snap("7-callback","dialog.cloud-modal");
        await button("取消登录","Cancel sign-in",dialog).click();
        assert.equal(await dialog.locator('.cloud-callback-input').count(),0);
        await button("登录 Claude Code","Sign in to Claude Code",dialog).click();
        await dialog.locator('.cloud-callback-input').fill("preview-code");
        await button("提交","Submit",dialog).click();
        await dialog.waitFor({state:"hidden"});
        await button("移除 Claude Code","Remove Claude Code").click();
        await button("确认移除","Remove agent",dialog).click();
        await dialog.waitFor({state:"hidden"});
        await button("移除 Codex","Remove Codex").click();
        const confirm=button("确认移除","Remove agent",dialog);
        assert(await confirm.isDisabled());
        await snap("8-last-agent","dialog.cloud-modal");
        await dialog.locator("input").fill(t("移除 Codex","Remove Codex"));
        await confirm.click();
        await button("立即配置","Set up now").waitFor();
        await snap("9-unavailable",".cloud-unavailable");
        await button("立即配置","Set up now").click();
        await button("登录 Codex","Sign in to Codex",wizard).waitFor();
        const persisted=await page.evaluate(()=>JSON.stringify([...Object.entries(localStorage),...Object.entries(sessionStorage)]));
        assert(!/DEMO-CODE|preview-code|example\.invalid|auth_url|available_engines/.test(persisted),"Authorization data was persisted");
        await go("platform");
        await cloudDevice();
        await snap("10-platform",".cloud-readonly");
        assert.equal(await page.locator(".cloud-add,.cloud-model-fields,.cloud-signed-in-list").count(),0);
        assert.deepEqual(blocked,[]);assert.deepEqual(errors,[]);
        console.log(`${name}: passed`);
      } finally { await context.close(); }
    }
  } finally { await browser.close(); }
}
run().catch(error=>{console.error(error);process.exitCode=1;});

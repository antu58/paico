// npm --prefix apps/web run build:preview
// npm --prefix apps/web run preview -- --host 127.0.0.1 --port 46371 --strictPort
// Run in a Node environment resolving Playwright. Never uses the normal Chrome profile.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");
const base = new URL(process.env.SKIFF_QA_URL || "http://127.0.0.1:46371/");
const out = process.env.SKIFF_QA_DIR;
const chromePath = process.env.CHROME_PATH;
assert(["127.0.0.1", "localhost"].includes(base.hostname), "Use an isolated local preview");
assert(out, "Set SKIFF_QA_DIR to a temporary screenshot directory");
mkdirSync(out,{recursive:true});

async function run() {
  const browser = await chromium.launch({channel:"chrome", executablePath:chromePath,headless:true });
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
            if (target.pathname.startsWith("/api/")) { blocked.push(target.pathname);return route.abort(); }
            return route.continue();
          }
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
        page.setDefaultTimeout(6000);
        const panel=page.locator(".cloud-computer");
        const modal=page.locator("dialog.user-model");
        const current=panel.locator(".cloud-choice");
        const source=async name=>{
          await modal.locator(".user-source").click();
          await page.getByRole("menuitemradio",{name,exact:true}).click();
          await page.locator(".user-sources").waitFor({state:"hidden"});
        };
        const open=()=>button("执行模型","Execution model",panel).click();
        const save=async()=>{
          await button("保存","Save",modal).click();
          await modal.waitFor({state:"hidden"});
        };
        async function cloudDevice(scenario) {
          await go(scenario);
          await page.locator("[data-auth-state=signed-in]").waitFor();
          await button("设备","Devices",page.locator(mobile?".mobile-nav":".rail")).click();
          const first=page.locator(".device-node-card").first();
          assert.match(await first.innerText(),/云电脑|Cloud Computer/);
          await first.click();
          await panel.waitFor();
          assert.equal(await panel.locator(".agent-compact-row,.managed-cli,.quota-percent,.working-folders,.cloud-default").count(),0);
          assert.doesNotMatch(await panel.innerText(),/默认对话|Default chat|添加账号|Add account|API key/i);
        }
        await cloudDevice("pool");
        await current.filter({hasText:"gemini-fast"}).waitFor();
        assert.match(await current.innerText(),/Google/);
        await snap("settings",".cloud-computer .effective-model");
        await open();
        await modal.getByText("gemini-pro",{exact:true}).waitFor();
        await modal.getByRole("searchbox").waitFor();
        await snap("models","dialog.user-model");
        const twin=modal.locator(".user-model-list button").filter({hasText:"preview-fast"});
        await source("Studio");
        await twin.click();
        await modal.getByText(t("不可调节","Not adjustable"),{exact:true}).waitFor();
        await button("取消","Cancel",modal).click();
        await current.filter({hasText:"gemini-fast"}).waitFor();
        await open();
        await source("East");
        await twin.click();
        await save();
        await current.filter({hasText:"preview-fast"}).filter({hasText:"East"}).waitFor();
        await open();
        await source("Google");
        await button("gemini-pro","gemini-pro",modal).click();
        await button("高","High",modal).click();
        await snap("thinking",".user-model-levels");
        await save();
        await current.filter({hasText:"gemini-pro"}).waitFor();
        await open();
        await modal.locator('.user-model-levels button[aria-pressed=true]').filter({hasText:t("高","High")}).waitFor();
        await button("取消","Cancel",modal).click();
        await cloudDevice("empty");
        await open();
        await modal.locator(".cloud-error").filter({hasText:t("暂无可用模型","No models available")}).waitFor();
        assert(await button("保存","Save",modal).isDisabled());
        await snap("empty",".user-model .cloud-error");
        const persisted=await page.evaluate(()=>JSON.stringify([...Object.entries(localStorage),...Object.entries(sessionStorage)]));
        assert(!/preview-key-material|preview-code|example\.invalid|auth_url|available_engines/.test(persisted),"Authorization data was persisted");
        assert.deepEqual(blocked,[]);assert.deepEqual(errors,[]);
        console.log(`${name}: passed`);
      } finally { await context.close(); }
    }
  } finally { await browser.close(); }
}
run().catch(error=>{console.error(error);process.exitCode=1;});

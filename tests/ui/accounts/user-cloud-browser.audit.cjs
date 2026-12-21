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
            if (target.pathname.includes("/api/v1/cloud/")) blocked.push(target.pathname);
            return route.continue();
          }
          if (target.hostname === "example.invalid") return route.fulfill({body:"Offline authorization fixture",contentType:"text/plain"});
          blocked.push(target.hostname);
          return route.abort();
        });
        await context.addInitScript(({lang,theme,shell})=>{
          Object.defineProperty(navigator,"clipboard",{value:{async writeText(value){window.testCopy=value;}}});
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
        await go("onboarding");
        page.setDefaultTimeout(6000);
        const modal=page.locator("dialog.cloud-modal");
        await snap("accounts",".cloud-wizard .cloud-accounts");
        assert.equal(await page.locator(".cloud-account-row").count(),0);
        assert(!/Codex|CLI|Agy|Cursor|ChatGPT/.test(await page.locator(".cloud-wizard").innerText()));
        const add=()=>button("添加账号","Add account").click();
        await add();
        assert.equal(await page.locator(".cloud-services .cloud-choice").count(),7);
        await snap("services",".cloud-services");
        await button("ChatGPT","ChatGPT",modal).click();
        await snap("device",".chatgpt-code");
        const switchBrowser=async()=>{
          await button("登录遇到问题？","Trouble signing in?",modal).click();
          await modal.getByRole("button",{name:t(/^无法使用设备码/,/^Can’t use the device code/)}).click();
        };
        await switchBrowser();
        const [tab]=await Promise.all([context.waitForEvent("page"),button("前往 ChatGPT","Open ChatGPT",modal).click()]);
        await tab.getByText("Offline authorization fixture").waitFor();
        await tab.close();
        await snap("chatgpt-browser",".cloud-callback-input");
        await modal.getByLabel(t("完整返回链接","Full redirect URL"),{exact:true}).waitFor();
        await button("关闭","Close",modal).click();
        await add();
        await button("Claude","Claude",modal).click();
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
        await fields.nth(1).fill("https://denied.example.invalid");
        await fields.nth(2).fill("preview-key-material");
        await button("连接并获取模型","Connect and fetch models",modal).click();
        await snap("directory-denied",".cloud-key-fields .cloud-error");
        await fields.nth(1).fill("https://models.example.invalid/v1");
        assert.equal(await fields.nth(2).inputValue(),"");
        assert.equal(await fields.count(),3);
        await fields.nth(2).fill("preview-key-material");
        assert(await button("保存","Save",modal).isDisabled());
        await button("连接并获取模型","Connect and fetch models",modal).click();
        await snap("directory",".cloud-directory");
        assert.equal(await modal.locator(".cloud-directory li").count(),2);
        await button("保存","Save",modal).click();
        await page.locator(".cloud-key-edit").waitFor();
        await page.locator(".cloud-choice").first().click();
        const account=modal.locator("select").first();
        const ids=await account.locator("option").evaluateAll(options=>options.map(o=>o.value));
        assert.equal(ids.length,2);
        assert(ids[1].startsWith("key_"));
        assert.equal(await account.inputValue(),"");
        await account.selectOption(ids[1]);
        await modal.locator("select").nth(1).selectOption("preview-fast");
        assert(await modal.locator("select").nth(2).isDisabled());
        await snap("custom-selection","dialog.cloud-modal");
        await account.selectOption("oauth_anthropic");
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
        assert.equal(await button("测试","Test").count(),0);
        await button("停用","Disable").click();
        await button("启用","Enable").waitFor();
        await page.locator(".cloud-key-edit").click();
        await snap("disabled-key",".cloud-key-fields .cloud-hint");
        assert.equal(await modal.locator("select,input").count(),1);
        await button("取消","Cancel",modal).click();
        await button("启用","Enable").click();
        await page.locator(".cloud-account-row .cloud-choice").click();
        await button("移除账号","Remove account",modal).click();
        await snap("confirm","dialog.cloud-modal");
        await button("取消","Cancel",modal).click();
        const persisted=await page.evaluate(()=>JSON.stringify([...Object.entries(localStorage),...Object.entries(sessionStorage)]));
        assert(!/DEMO-CODE|preview-key-material|preview-code|example\.invalid|auth_url|available_engines/.test(persisted),"Authorization data was persisted");
        if(width===390&&lang==="zh"&&theme==="light"){
          for(const [brand,method] of [["ChatGPT","浏览器登录"],["ChatGPT","使用设备码"],["Claude","浏览器登录"],["Claude","复制授权码"],["GitHub Copilot"],["Kimi Code"],["xAI"],["Google"],["OpenRouter"]]){
            await go("onboarding");
            await add();
            await button(brand,brand,modal).click();
            const chatGPT=brand==="ChatGPT";
            if(chatGPT&&method==="浏览器登录")await switchBrowser();
            else if(!chatGPT&&method)await button(method,method,modal).click();
            const link=chatGPT?".primary":".cloud-auth-link";
            await snap(brand+"-"+(method||"single"),link);
            const [auth]=await Promise.all([context.waitForEvent("page"),modal.locator(link).click()]);
            await auth.getByText("Offline authorization fixture").waitFor();
            await auth.close();
            if(!chatGPT)await modal.getByText(/未打开？/).waitFor();
            else if(method==="使用设备码")assert.equal(await page.evaluate(()=>window.testCopy),"DEMO-CODE");
            if(await modal.locator(".cloud-callback-input").count()){
              await modal.locator(".cloud-callback-input").fill(chatGPT?"https://example.invalid/callback?code=preview":"preview-code#state");
              await button(chatGPT?"完成登录":"提交","Submit",modal).click();
            }
            await modal.waitFor({state:"hidden"});
            await page.locator(".cloud-account-row .cloud-connection.ready").waitFor();
            assert((await page.locator(".cloud-account-row").textContent()).includes(brand));
          }
        }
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

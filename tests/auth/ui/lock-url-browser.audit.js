// Use only the caller's loopback production bundle with synthetic identity and settings.
const cases=require("../../shared/browser.cjs").selectCases(
  ["login","web","desktop"].flatMap(scene=>["light","dark"].flatMap(colorScheme=>["zh-CN","en-US"].flatMap(locale=>
    (scene==="desktop"?[1440]:[1440,390]).map(width=>[scene,colorScheme,locale,width])))));
module.exports = async (page) => {
  const url=page.url(), origin=new URL(url).origin;
  const out = process.env.SKIFF_QA_DIR;
  const browser = page.context().browser();
  const assertion = (value, message) => { if (!value) throw Error(message); };
  assertion(new URL(process.env.SKIFF_QA_URL).origin===origin,"preview origin changed");
  const forbidden = /服务器接入|服务器与代理|服务器地址|代理模式|Server connection|Server & proxy|Server address|Proxy mode/;
  const results = [];
  async function screenshot(tab, file) {
    assertion(await tab.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), "horizontal overflow");
    await tab.screenshot({ path: out + "/" + file + ".png" });
  }
  async function checkBounds(locator, tab) {
    const b = await locator.boundingBox(), { width, height } = tab.viewportSize();
    assertion(b && b.x >= -1 && b.y >= -1 && b.x + b.width <= width + 1 && b.y + b.height <= height + 1, "floating surface clipped");
  }
  const errors=[];
  for(const [scene,colorScheme,locale,width] of cases){
    const viewport={width,height:width===390?844:900}, zh=locale==="zh-CN";
    const suffix=[colorScheme,locale,width].join("-");
    const context=await browser.newContext({colorScheme,locale,viewport,serviceWorkers:"block"});
    const tab=await context.newPage();
    tab.setDefaultTimeout(4500);
    tab.on("pageerror",e=>errors.push(e.message));
    tab.on("console",m=>{if(m.type()==="error")errors.push(m.text());});
    try {
      await context.route("**/*",route=>{
        const req=route.request(), target=new URL(req.url()), path=target.pathname;
        if(target.origin!==origin)return route.abort();
        const json=value=>route.fulfill({json:value});
        if(path==="/api/me")return json({subject:"fixture",user_id:"fixture"});
        if(path==="/api/v1/me/profile")return json({user_id:"fixture",...(req.method()==="PATCH"?req.postDataJSON():{})});
        if(path==="/api/v1/workspace")return json({bots:[],skills:[],nodes:[],tasks:[],workers:[],sessions:[],cursor:"1"});
        if(path==="/push/v1/devices/register")return json({});
        if(path==="/oauth2/browser-session")return json({protocol_version:1,active:scene!=="login"});
        if(path==="/notifications/stream")return route.fulfill({contentType:"text/event-stream",body:"event: ready\ndata: {}\n\n"});
        if(path.startsWith("/api/"))return json([]);
        if(path.startsWith("/oauth2/"))return route.fulfill({status:400,json:{error:"login_required"}});
        if(req.method()!=="GET"){errors.push(req.method()+" "+path);return route.abort();}
        return route.continue();
      });
      if(scene==="login"){
        await tab.goto(url);
        await tab.locator(".login-card").waitFor();
        const header = tab.locator(".login-controls");
        const language = zh ? "语言" : "Language";
        const lbtn = header.getByRole("button", { name: language, exact: true });
        assertion(await header.getByRole("button").count() === 1, "login has extra header buttons");
        assertion(!forbidden.test(await tab.locator("body").innerText()), "login exposes configuration");
        assertion(await tab.evaluate(() => document.documentElement.dataset.theme) === "system", "theme not system");
        assertion(await tab.evaluate(() => document.documentElement.lang) === (zh ? "zh-CN" : "en"), "default language not system");
        assertion(await tab.evaluate(() => getComputedStyle(document.documentElement).colorScheme) === colorScheme, "wrong resolved color scheme");
        assertion(await lbtn.isVisible(), "language trigger missing");
        await screenshot(tab, "login-" + suffix);
        await lbtn.click();
        const menu = header.locator(".login-language-menu");
        await checkBounds(menu, tab);
        assertion(await menu.getByRole("button").count() === 3, "missing language choice");
        assertion(await menu.getByRole("button", {name: zh ? "跟随系统" : "System"}).getAttribute("aria-pressed") === "true", "default not system");
        await screenshot(tab, "language-menu-" + suffix);
        await menu.getByRole("button", {name: zh ? "English" : "简体中文"}).click();
        await tab.reload();
        await header.getByRole("button", {name: zh ? "Language" : "语言", exact: true}).click();
        await menu.getByRole("button", {name: zh ? "System" : "跟随系统"}).click();
        await lbtn.waitFor();
        assertion(await tab.evaluate(() => localStorage.getItem("skiff.language")) === "system", "system preference not retained");
        await lbtn.click();
        await tab.keyboard.press("Escape");
        assertion(await menu.count() === 0, "escape did not close menu");
      }else{
        await tab.addInitScript(({scene,gateway})=>{
          const session={token:"fixture",name:"Fixture",email:"fixture@example.test",loginId:"qa",expiresAt:Date.now()+900000,gateway,clientId:"skiff-client"};
          if(scene==="web"){localStorage.setItem("skiff.auth.session",JSON.stringify(session));return;}
          window.skiffDesktop = {
            isDesktop: true, hostname: "Fixture desktop",
            serverSettings: async () => ({baseUrl: gateway, clientId: "skiff-client", proxyMode: "system", proxyUrl: ""}),
            authState: async () => ({status:"authenticated",session}),
            onAuthSession: () => () => {},
            runnerStatus: async () => ({running: false, configured: false}),
            powerSettings: async () => ({preventSleep: false}),
            setPreventSleep: async value => ({preventSleep: value}),
            onPowerSettingsChanged: () => () => {},
            receiveDir: async () => "/Users/fixture/Downloads",
            selectReceiveDir: async () => "/Users/fixture/Desktop",
            resetReceiveDir: async () => "/Users/fixture/Downloads",
          };
        },{scene,gateway:origin});
        await tab.goto(url);
        await tab.locator('[data-auth-state="signed-in"]').waitFor();
        if(width<768)await tab.locator(".mobile-nav button").last().click();
        else await tab.locator(".account-button").click();
        if(scene==="web"){
          const account=tab.locator(width<768?".profile-page":".account-options");
          await account.waitFor();
          assertion(!forbidden.test(await account.innerText()),"Web account exposes configuration");
          await screenshot(tab,"web-account-"+suffix);
        }else{
          const account = tab.locator(".account-options");
          await account.waitFor();
          assertion(!forbidden.test(await account.innerText()), "signed-in settings expose configuration");
          assertion(await account.getByRole("button").count() === 2, "account menu is not compact");
          assertion(await account.getByRole("switch").count() === 0, "power control still in menu");
          await screenshot(tab, "account-" + suffix);
          await account.getByRole("button", {name: /^(设置|Settings)$/}).click();
          const folder = tab.locator(".settings-dialog");
          await checkBounds(folder, tab);
          assertion(await folder.getByRole("switch").isVisible(), "prevent sleep missing");
          await folder.getByRole("button", {name: zh ? "更改目录" : "Change folder"}).click();
          assertion(await folder.locator(".transfer-path").innerText() === "/Users/fixture/Desktop", "receive directory change failed");
          await folder.getByRole("button", {name: zh ? "恢复默认" : "Reset to default"}).click();
          assertion(await folder.locator(".transfer-path").innerText() === "/Users/fixture/Downloads", "receive directory reset failed");
          const dialog = folder;
          await checkBounds(dialog, tab);
          await dialog.getByRole("button", {name:zh?"语言":"Language"}).click();
          const language = dialog.locator(".language-page");
          assertion(await language.locator("[aria-pressed=true]").textContent() === (zh?"跟随系统":"System"), "account default language not system");
          assertion(!forbidden.test(await dialog.innerText()), "language dialog exposes configuration");
          await screenshot(tab, "account-language-" + suffix);
          await language.getByRole("button",{name:zh?"English":"简体中文"}).click();
          await tab.waitForFunction(lang=>document.documentElement.lang===lang,zh?"en":"zh-CN");
          await dialog.getByRole("button", {name:zh?"Back":"返回"}).click();
          await dialog.locator('[data-detail="appearance"]').click();
          await dialog.locator('.theme-options [value="light"]').click();
          assertion(await tab.evaluate(() => document.documentElement.dataset.theme) === "light", "account theme switch failed");
        }
      }
      assertion(!errors.length,errors.join(" | "));
      results.push("PASS "+scene+"-"+suffix);
    }finally{await context.close();}
  }
  return results;
};

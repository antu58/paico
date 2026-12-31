// Run from apps/web with Playwright on NODE_PATH. Synthetic response and desktop bridge only.
const {chromium, _electron} = require("playwright");
const assert = require("node:assert/strict");
const {join} = require("node:path");
const {mkdtempSync, writeFileSync} = require("node:fs");
const {tmpdir} = require("node:os");
const out = process.env.SKIFF_QA_DIR || mkdtempSync(join(tmpdir(),"updates-"));

async function run(electron, origin) {
  const profile = mkdtempSync(join(tmpdir(),"updates-profile-"));
  const entry = join(profile,"window.cjs");
  if (electron) writeFileSync(entry, `
    const {app,BrowserWindow}=require("electron");
    app.setPath("userData",__dirname);
    app.whenReady().then(()=>{
      global.win=new BrowserWindow({width:1050,height:760});
      global.win.loadURL("about:blank");
    });`);
  const app = electron ? await _electron.launch({executablePath:require("../../../desktop/node_modules/electron"),
    args:["--user-data-dir="+profile,entry]}) : await chromium.launchPersistentContext(profile,{channel:"chrome"});
  try {
    const page = electron ? await app.firstWindow() : app.pages()[0];
    const errors=[];
    page.on("pageerror",e=>errors.push(e.message));
    page.setDefaultTimeout(10000);
    await page.route("**/*",r=>new URL(r.request().url()).origin===origin?r.continue():r.abort());
    if (electron) await page.addInitScript(()=>{
      const listeners=new Set();
      let state={beta:false,status:"idle",origin:"https://gateway.invalid"};
      window.publish=next=>{
        state={beta:state.beta,origin:state.origin,...next};
        listeners.forEach(fn=>fn(state));
      };
      window.skiffDesktop={isDesktop:true,appVersion:"1.0.0",appBuild:1,
        updateState:async()=>state,onUpdate:fn=>{listeners.add(fn);return ()=>listeners.delete(fn)},
        setBetaUpdates:async beta=>window.publish({beta,status:"checking"}),
        checkUpdate:async()=>window.publish({status:"current"}),
        installUpdate:async()=>window.publish({...state,status:"downloading",progress:46})};
    });
    const dialog=page.locator(".about-dialog");
    const settings=page.locator(".settings-dialog:not(.about-dialog)");
    const sizes=settings.getByRole("slider");
    const appearance=settings.locator('[data-detail="appearance"]');
    const about=async name=>settings.getByRole("button",{name,exact:true}).click();
    const shot=async name=>{
      assert.deepEqual(errors,[]);
      await page.mouse.move(0,0);
      assert(await dialog.evaluate(el=>[el,...el.querySelectorAll(".profile-card,.settings-content")].every(n=>n.scrollWidth<=n.clientWidth+1)));
      await page.screenshot({path:join(out,(electron?"desktop-":"chrome-")+name+".png"),animations:"disabled",scale:"css"});
    };
    const click=name=>dialog.getByRole("button",{name,exact:true}).click();
    await page.goto(origin);
    const values=[];
    await appearance.click();
    await sizes.press("Home");
    for (const value of ["0.9","1","1.15","1.3"]) {
      if (values.length) await sizes.press("ArrowRight");
      await page.waitForFunction(v=>document.documentElement.style.getPropertyValue("--message-scale")===v,value);
      const fonts=await settings.locator(".message-sample p").evaluateAll(nodes=>nodes.map(e=>parseFloat(getComputedStyle(e).fontSize)));
      assert.equal(fonts.length,4);
      assert.ok(fonts.every(size=>Math.abs(size-15*Number(value))<0.01));
      values.push(fonts[0]);
    }
    assert.ok(values.every((n,i)=>!i||n>values[i-1]));
    await page.reload();
    await appearance.click();
    assert.equal(await sizes.inputValue(),"3");
    await page.screenshot({path:join(out,(electron?"desktop-":"chrome-")+"size.png"),animations:"disabled",scale:"css"});
    await settings.getByRole("button",{name:"返回"}).click();
    await about("派派协作");
    await dialog.waitFor();
    const toggle=dialog.locator(".updates").getByRole("switch");
    assert.equal(await toggle.getAttribute("aria-checked"),"false");
    await shot("off");
    if (electron) {
      await click("检查更新");
      await dialog.getByText("已是最新版本").waitFor();
      await shot("current");
      await toggle.click();
      await page.evaluate(()=>window.publish({status:"available",release:{id:"fixture",channel:"stable",
        label:"1.0.0 (2)",notes:"测试数据 · 同版本构建号更高",forced:false}}));
      await dialog.getByText(/正式版/).waitFor();
      await shot("on-stable");
      await click("更新并重启");
      await dialog.getByText("46%").waitFor();
      assert(await toggle.isDisabled());
      await shot("progress");
      await page.evaluate(()=>window.publish({status:"error",error:"identity",release:{id:"fixture",channel:"stable",
        label:"1.0.0 (2)",notes:"测试数据 · 签名不匹配",forced:false}}));
      await dialog.getByText("打开官网下载页").waitFor();
      await shot("failed");
      await page.goto(origin+"/?en");
      await about("PaiCo");
      await toggle.click();
      await page.evaluate(()=>window.publish({status:"available",manual:{id:"portable",forced:false,channel:"beta",label:"1.0.0 (3)",notes:"Test fixture · Portable ZIP"}}));
      await dialog.getByText("Open download page").waitFor();
      await shot("manual");
      await page.setViewportSize({width:390,height:720});
      await page.evaluate(()=>window.publish({status:"available",release:{id:"preview",channel:"beta",
        label:"1.0.0 (3)",notes:"Test fixture · Long release notes ".repeat(30),forced:false}}));
      await shot("beta-long");
      return;
    }
    let mode="empty", downloads=0;
    const id="d".repeat(32);
    await page.route("**/release/**",async r=>{
      const url=new URL(r.request().url());
      if(url.pathname.endsWith("/download")){
        downloads++;
        return r.fulfill({body:"bad"});
      }
      const channel=url.searchParams.get("channel");
      if(mode==="fail" && channel==="beta") return r.fulfill({status:503});
      const release={release_id:channel,channel,version:"1.0.0",build_number:channel==="beta"?3:2,
        platform:"macos",arch:"arm64",release_notes:"UI 测试数据 · Test fixture",artifacts:[
          {id,kind:"dmg",filename:"PaiCo.dmg",arch:"arm64",size_bytes:3,sha256:"0".repeat(64),
            download_url:"/release/v1/public/apps/paico/artifacts/"+id+"/download"}]};
      const zip={...release,platform:"windows",arch:"x64",artifacts:[{...release.artifacts[0],
        arch:"x64",kind:"zip",filename:"PaiCo.zip",sha256:"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}]};
      return r.fulfill({json:{releases:mode==="empty"?[]:[release,zip]}});
    });
    await click("检查更新");
    await dialog.getByText("暂无可用安装包").waitFor();
    await shot("empty");
    mode="ready";
    await click("检查更新");
    await dialog.locator("select").selectOption({label:"macOS · arm64"});
    await dialog.getByText(/正式版/).waitFor();
    await shot("stable");
    await toggle.click();
    await dialog.getByText(/1.0.0 .* · Beta/).waitFor();
    await shot("beta");
    assert.equal(downloads,0);
    await click("下载安装包 · DMG");
    await dialog.getByRole("alert").waitFor();
    assert.equal(downloads,1);
    await shot("failed");
    // Hold a tiny synthetic byte stream halfway through. Intercept the final save before it reaches disk.
    await page.evaluate(()=>{
      const fetch=window.fetch;
      window.fetch=(url,options)=>String(url).endsWith("/download") ? Promise.resolve(new Response(new ReadableStream({
        start(controller) {
          controller.enqueue(new TextEncoder().encode("a"));
          window.finish=()=>{controller.enqueue(new TextEncoder().encode("bc"));controller.close()};
        }
      }))) : fetch(url,options);
      HTMLAnchorElement.prototype.click=function(){window.saved=this.download};
    });
    await dialog.locator("select").selectOption({label:"Windows · x64"});
    await click("下载安装包 · ZIP");
    await dialog.getByText("33%").waitFor();
    assert(await toggle.isDisabled());
    assert(await dialog.locator("select").isDisabled());
    await shot("progress");
    await page.evaluate(()=>window.finish());
    await page.waitForFunction(()=>window.saved==="PaiCo.zip");
    await page.setViewportSize({width:360,height:720});
    await page.goto(origin+"/?en");
    await about("PaiCo");
    assert.equal(await toggle.getAttribute("aria-checked"),"true");
    mode="fail";
    await click("Check for updates");
    await dialog.locator("select").selectOption({label:"macOS · arm64"});
    await dialog.getByText(/Stable/).waitFor();
    await dialog.getByRole("alert").waitFor();
    await shot("partial");
    await toggle.click();
    await dialog.getByText(/Stable/).waitFor();
    assert.equal(await dialog.getByRole("alert").count(),0);
    await shot("narrow");
  } finally {await app.close()}
}

(async()=>{
  const {createServer}=await import("vite");
  const server=await createServer({mode:"preview",server:{host:"127.0.0.1",port:0},plugins:[{
    name:"updates-test",transformIndexHtml:{order:"pre",handler:html=>html.replace("/src/main.tsx","/src/components/Updates.audit.tsx")}
  }]});
  try {
    await server.listen();
    const origin="http://127.0.0.1:"+server.httpServer.address().port;
    console.log(origin,out);
    for (const desktop of [false,true]) await run(desktop,origin);
  } finally { await server.close() }
})().catch(e=>{console.error(e);process.exitCode=1});

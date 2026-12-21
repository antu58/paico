// Run against VITE_MODE=preview dev server after building desktop. No real account, CLI or folder grants.
const {chromium, _electron} = require("playwright");
const assert = require("node:assert/strict");
const {join,resolve} = require("node:path");
const {mkdirSync,mkdtempSync} = require("node:fs");
const {createHash} = require("node:crypto");
const out=resolve(process.env.SKIFF_QA_DIR), url=new URL(process.env.SKIFF_QA_URL);
assert.equal(url.hostname,"127.0.0.1");
mkdirSync(out,{recursive:true});
const profile=mkdtempSync(join(out,"profile-"));
const errors=[];
async function run(platform,restart=false) {
  const electron=platform==="electron";
  const app=electron ? await _electron.launch({executablePath:process.env.ELECTRON_PATH,
    args:[join(__dirname,"local-setup-electron.cjs"),"--user-data-dir="+profile,"--use-mock-keychain","--disable-background-networking"]})
    : await chromium.launch({channel:"chrome"});
  try {
    const page=electron ? await app.firstWindow() : await app.newPage();
    page.setDefaultTimeout(7000);
    page.on("pageerror", e=>errors.push(e.message));
    const origin=restart ? process.env.SKIFF_QA_RESTART_URL : url.origin;
    assert.equal(new URL(origin).hostname,"127.0.0.1");
    let scenario;
    await page.route("**/*",async route=>{
      const u=new URL(route.request().url());
      if(u.origin!==origin || /^\/(api|identity-api|oauth2|notifications|push)\//.test(u.pathname))return route.abort();
      if(u.pathname!=="/src/main.tsx")return route.continue();
      const response=await route.fetch();
      const source=await response.text();
      assert.match(source,/"VITE_MODE": "preview"/);
      const seed=`
        import {previewSeed} from "/src/api/seed.ts";
        import {emptySession} from "/src/api/sessions.ts";
        const {user,lang,theme,mode,welcome}= ${JSON.stringify(scenario)};
        localStorage.setItem("skiff.language",lang);
        localStorage.setItem("skiff.theme",theme);
        const s=previewSeed(lang);
        s.account.user_id=user;
        s.bots=s.bots.filter(b=>b.kind==="secretary");
        const chat=emptySession("667",s.bots[0].bot_id);
        if(["welcome","history","read"].includes(mode)) {
          chat.messages.push({message_id:welcome,role:"assistant",content:"Ella",created_at:chat.updated_at});
          chat.unread_count=1;
          if(mode==="history")chat.messages[0].message_id="different";
          if(mode==="read")chat.last_read_at=chat.updated_at;
        }
        Object.assign(s,{sessions:[chat],projects:[],groups:[],tasks:[],workers:[],collaborations:[],schedules:[]});
        const mac=s.nodes.find(n=>n.node_id==="node-mac");
        Object.assign(mac,{local:!!window.skiffDesktop,owned:true,agents:[],device_type:"desktop",online:mode!=="offline",
          supports_agents:true,supports_terminal:true,agent_probes:["codex","agy","claude","gemini"].map((engine,i)=>({
          engine,managed:true,status:["not_installed","needs_login","ready","update_available"][i],
          found:i>0,runnable:i>1,available:i>1}))});
        s.nodes=s.nodes.filter(n=>n.type==="cloud"||n===mac);
        if(mode==="unbound")Object.assign(mac,{local:true,owned:false});
        localStorage.setItem("skiff.preview.v2.pool",JSON.stringify(s));
        const workFolders=()=>({ready:false,section:jsxDEV("section",{className:"section",children:lang==="zh"?"工作文件夹授权":"Work folder access"})});
        root.render(jsxDEV(App,mode==="baseline"?{}:{workFolders}));
      `;
      await route.fulfill({response,body:source.split("async function start()")[0]+seed});
    });
    const hint=page.locator(".setup-hint"), panel=page.locator(".local-setup"), field=page.locator(".composer textarea");
    const shot=name=>page.screenshot({path:join(out,platform+"-"+name+".png"),animations:"disabled"});
    async function open(user,mode="welcome",lang="zh",width=1280) {
      const theme=lang==="zh"?"light":"dark";
      scenario={user,mode,lang,theme,welcome:createHash("sha256").update(user+":initial-welcome").digest("hex").slice(0,32)};
      await page.setViewportSize({width,height:width<800?710:840});
      await page.goto(origin+"/?previewCloud=pool");
      await field.waitFor();
      if(electron) await page.evaluate(async()=>{
        await window.skiffDesktop.runnerStatus();
        await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
      });
      assert.equal(await page.locator("dialog").count(),0);
      assert.doesNotMatch(await page.locator("body").innerText(),/API Key|登录云端|Add account/);
    }
    async function help(local,name) {
      const trigger=page.locator(".agent-help");
      await trigger.press("Enter");
      const pop=page.locator(".agent-help-popup");
      await pop.waitFor();
      assert.match(await pop.innerText(),local?/本机文件|local files/:/在这台电脑上|on that computer/);
      const box=await pop.boundingBox(),size=page.viewportSize();
      assert.ok(box.x>=0 && box.y>=0 && box.x+box.width<=size.width && box.y+box.height<=size.height);
      await pop.locator("button").click({trial:true});
      assert.ok(await pop.evaluate(el=>{
        const r=el.getBoundingClientRect();
        return [r.x+12,r.right-12].every(x=>[r.y+12,r.bottom-12].every(y=>el.contains(document.elementFromPoint(x,y))));
      }));
      await shot(name);
      await page.keyboard.press("Escape");
      await pop.waitFor({state:"hidden"});
      assert.ok(await trigger.evaluate(el=>el===document.activeElement));
    }
    async function devices(name) {
      await page.locator(".rail:visible,.mobile-nav:visible").getByRole("button",{name:/^(设备|Devices)$/}).click();
      await page.locator(".device-node-card:visible").first().click();
      await page.locator(".managed-cli").first().waitFor();
      await shot(name);
      await help(electron,name+"-help");
      assert.ok(await page.locator(".node-add-agent").isVisible());
    }
    console.log(platform,restart?"restart":"initial", app.version ? app.version() : await app.evaluate(()=>process.versions.electron));
    await open("new");
    if(!electron || restart) {
      await page.locator(".assistant-message").first().waitFor();
      assert.equal(await hint.count(),0);
      await shot(restart?"restart":"web");
      if(!restart) {
        await devices("wide");
        await open("web","blank","en",390);
        assert.equal(await hint.count(),0);
        await devices("narrow");
      }
      return;
    }
    await hint.waitFor();
    await shot("first");
    await field.fill("草稿");
    await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
    await hint.locator(".primary").click();
    await panel.waitFor();
    await shot("panel");
    await help(true,"panel-help");
    async function probe(change) {
      await page.evaluate(change=>{
        const key="skiff.preview.v2.pool",state=JSON.parse(localStorage.getItem(key));
        Object.assign(state.nodes.find(n=>n.node_id==="node-mac").agent_probes[0],change);
        localStorage.setItem(key,JSON.stringify(state));
        dispatchEvent(new StorageEvent("storage",{key}));
      },change);
    }
    await probe({progress:{action:"install",bytes:31,total:100}});
    await panel.getByText(/31%/).waitFor();
    await shot("progress");
    await probe({progress:{action:"install",error:"network"}});
    await panel.getByText(/下载失败/).waitFor();
    await shot("download-error");
    await probe({progress:null});
    await panel.getByText(/下载失败/).waitFor({state:"hidden"});
    await panel.getByText("安装",{exact:true}).click();
    await panel.locator(".managed-cli").first().getByText("登录",{exact:true}).waitFor();
    assert.equal(await panel.getByRole("switch",{checked:true}).count(),0);
    await probe({status:"ready",found:true,runnable:true,available:true});
    await panel.getByRole("switch",{name:"Codex",checked:false}).click();
    await panel.getByRole("switch",{name:"Codex",checked:true}).waitFor();
    assert.equal(await panel.getByText("完成").count(),0);
    await shot("after-install");
    await panel.locator(".agent-more").first().click();
    await panel.getByText("卸载",{exact:true}).click({trial:true});
    await page.keyboard.press("Escape");
    await page.keyboard.press("Escape");
    await hint.waitFor({state:"hidden"});
    assert.equal(await field.inputValue(),"草稿");
    await devices("resume");
    await page.getByRole("switch",{name:"Codex",checked:true}).waitFor();
    await open("another","blank","en",805);
    await hint.waitFor();await shot("english");
    await hint.locator(".primary").click();
    await panel.waitFor();await shot("english-panel");
    await help(true,"english-help");
    await panel.getByRole("button",{name:"Set up later"}).click();
    await open("skip","blank");
    await hint.locator(".secondary").click();
    await open("skip","blank");
    assert.equal(await hint.count(),0);
    await open("offline","offline","en",790);
    await hint.locator(".primary").click();
    await panel.getByText(/offline/).waitFor();await shot("offline");
    await panel.getByRole("button",{name:"Close setup"}).click();
    await open("unbound","unbound");
    await hint.locator(".primary").click();
    await panel.getByText("本机尚未连接").waitFor();await shot("unbound");
    await page.keyboard.press("Escape");
    await open("send","offline");
    await hint.waitFor();await field.fill("你好");await field.press("Enter");
    await page.locator(".user-message").first().waitFor();
    assert.equal(await hint.count(),0);await shot("send");
    await open("send","blank");
    assert.equal(await hint.count(),0);
    await open("short","blank","en",820);
    await page.setViewportSize({width:820,height:410});
    await hint.locator(".primary").click();
    await panel.getByText("Set up later").click({trial:true});
    await panel.locator(".managed-cli").last().scrollIntoViewIfNeeded();
    await shot("short");
    await panel.getByText("Set up later").click();
    for(const mode of ["history","read"]) {
      await open(mode,mode);
      await page.locator(".assistant-message").first().waitFor();
      await page.evaluate(()=>window.skiffDesktop.runnerStatus());
      assert.equal(await hint.count(),0);
    }
    await open("no-provider","baseline");
    assert.equal(await hint.count(),0);
  } finally {await app.close();}
}
(async()=>{await run("chrome");await run("electron");await run("electron",true);assert.deepEqual(errors,[]);console.log("667 Chrome and Electron preview passed");})()
.catch(e=>{console.error(e,errors);process.exitCode=1;});

// Build web and desktop first. Only static build assets and synthetic API/IPC responses are used.
const {chromium, _electron} = require("playwright");
const assert = require("node:assert/strict");
const {join,resolve} = require("node:path");
const {mkdirSync,mkdtempSync} = require("node:fs");
const {createHash} = require("node:crypto");
const out=resolve(process.env.SKIFF_QA_DIR), dist=resolve(__dirname,"../../../apps/web/dist");
mkdirSync(out,{recursive:true});
const profile=mkdtempSync(join(out,"profile-"));
const errors=[];
async function run(platform,restart=false,audit,hasTouch=false) {
  const electron=platform==="electron";
  const app=electron ? await _electron.launch({executablePath:process.env.ELECTRON_PATH,
    args:[join(__dirname,"local-setup-electron.cjs"),"--user-data-dir="+profile,"--use-mock-keychain","--disable-background-networking"]})
    : await chromium.launch({channel:"chrome"});
  try {
    const page=electron ? await app.firstWindow() : await app.newPage({serviceWorkers:"block",hasTouch});
    page.setDefaultTimeout(7000);
    page.on("pageerror", e=>errors.push(e.message));
    const origin=restart ? "http://127.0.0.1:46772" : "http://127.0.0.1:46771";
    let user,workspace,mac;
    const calls=[];
    const control=patch=>app.evaluate((_,values)=>Object.assign(globalThis.qa,values)&&true,patch);
    await page.route("**/*",async route=>{
      const req=route.request(), u=new URL(req.url()), path=u.pathname;
      if(u.origin!==origin)return route.abort();
      if(path==="/seed")return route.fulfill({contentType:"text/html",body:"<!doctype html>"});
      if(path==="/")return route.fulfill({path:join(dist,"index.html")});
      if(/^\/(assets|flat-avatars|soft-avatars)\//.test(path)||path==="/theme-init.js"||/^\/icon-\w+.svg$/.test(path))
        return route.fulfill({path:join(dist,path)});
      const send=json=>route.fulfill({json});
      if(path==="/api/me")return send({user_id:user,subject:user,cloud_storage:mac.cloud_storage});
      if(path==="/api/v1/cloud/agents"&&u.searchParams.get("view")==="execution")return send({agents:[],all_disabled:false});
      if(path==="/api/v1/cloud/agents")return send({accounts:[],chat:null,exec:null,exec_inherited:true});
      if(path==="/api/v1/workspace")return send(workspace);
      if(path==="/api/v1/bot-avatars")return send([]);
      if(path==="/api/v1/nodes/register-device")return send({});
      const chat=workspace.sessions[0];
      if(path==="/api/v1/sessions/667/read"){
        chat.unread_count=0;
        chat.last_read_at=chat.updated_at;
        return send({});
      }
      if(path==="/api/v1/nodes/node-mac/agents"){
        if(req.method()==="POST"){
          calls.push("enable");
          mac.agents=[{id:"local",engine:"codex",enabled:true,ready:true,runnable:true}];
        }
        return send(mac.agents);
      }
      if(path==="/api/v1/nodes/node-mac/cli/codex"){
        calls.push(req.postDataJSON().action);
        return send({});
      }
      if(path==="/api/v1/bots/ella/chat"){
        const body=req.postDataJSON();
        calls.push("chat");
        const message={id:"sent",content:body.message,client_message_id:body.client_message_id,role:"user",created_at:chat.updated_at};
        chat.messages.push(message);
        return send({message,session:chat,queued:false});
      }
      if(path.endsWith("/tools")||path==="/api/v1/bots/ella/connectors")return send([]);
      return route.abort();
    });
    const hint=page.locator(".setup-hint"), panel=page.locator(".local-setup"), field=page.locator(".composer textarea");
    const shot=name=>page.screenshot({path:join(out,platform+"-"+name+".png"),animations:"disabled"});
    function setWorkspace(id,mode,lang) {
      user=id;
      const now=new Date().toISOString();
      const chat={id:"667",bot_id:"ella",title:"新会话",messages:[],updated_at:now,last_message_at:now,status:"idle",unread_count:0};
      if(["welcome","history","read"].includes(mode)){
        const welcome=createHash("sha256").update(user+":initial-welcome").digest("hex").slice(0,32);
        chat.messages.push({id:mode==="history"?"other":welcome,role:"assistant",content:"Ella",created_at:now});
        chat.unread_count=1;
        if(mode==="read")chat.last_read_at=now;
      }
      mac={node_id:"node-mac",name:mode==="windows"?"Windows PC":"MacBook Pro",owned:true,agents:[],device_type:"desktop",online:mode!=="offline",
        supports_agents:true,supports_terminal:true,agent_probes:["codex","agy","claude","gemini"].map((engine,i)=>({
          engine,managed:true,status:["not_installed","needs_login","ready","update_available"][i],
          found:i>0,runnable:i>1,available:i>1,...(i===3?{version:"1.0",latest_version:"1.1"}:{})}))};
      if(mode==="help" || mode==="cloud-help"){
        mac.agent_probes=mac.agent_probes.slice(0,2);
        mac.tools=[{id:"github",name:"GitHub",installed:true,logged_in:false,status:"logged_out",supports_remote_login:true}];
        if(mode==="cloud-help") Object.assign(mac,{node_id:"cloud",device_type:"cloud",name:"Cloud Computer",agent_probes:[],supports_agents:false,
          cloud_storage:{quota_bytes:5*1024**3,free_bytes:4*1024**3,used_bytes:1024**3,bot_used_bytes:0,worker_used_bytes:1024**3}});
      }
      if(mode==="ready"){
        mac.agents=[{id:"local",engine:"claude",enabled:true,ready:true,runnable:true}];
        mac.working_folders=["/Demo/Design"];
      }
      workspace={sessions:[chat],projects:[],groups:[],tasks:[],workers:[],collaborations:[],skills:[],schedules:[],
        cloud_setup:{user_managed_models:false,auth_mode:"platform_managed",setup_required:false,logged_in_count:1},
        bots:[{id:"ella",kind:"secretary",role_type:"secretary",name:lang==="zh"?"艾拉":"Ella",avatar:"mascot:ella"}],
        nodes:mode==="unbound"?[]:[mac]};
    }
    async function open(user,mode="welcome",lang="zh",width=1280,theme=lang==="zh"?"light":"dark",configure) {
      await page.setViewportSize({width,height:width<800?710:840});
      await page.goto(origin+"/seed");
      await page.evaluate(({lang,theme})=>{
        localStorage.setItem("skiff.language",lang);
        localStorage.setItem("skiff.theme",theme);
        if(!window.skiffDesktop)localStorage.setItem("skiff.auth.session",JSON.stringify({
          token:"fixture",name:"Demo",email:"demo@example.invalid",expiresAt:Date.now()+3600000
        }));
      },{lang,theme});
      if(electron)await control({user,pick:"cancel"});
      setWorkspace(user,mode,lang);
      configure?.(mac);
      if(electron)await control({toolbox:mac.agent_probes.filter(p=>p.managed)});
      await page.goto(origin+"/");
      await field.waitFor();
      if(electron) await page.evaluate(async()=>{
        await window.skiffDesktop.runnerStatus();
        await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
      });
      assert.equal(await page.locator("dialog").count(),0);
      assert.doesNotMatch(await page.locator("body").innerText(),/API Key|登录云端|Add account/);
    }
    async function help(local,name) {
      const trigger=page.getByRole("button",{name:/智能体使用说明|About agents/});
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
      if (!electron) assert.equal(await page.locator(".folder-permissions-setting,.working-folders button:not(.agent-help)").count(),0);
      await shot(name);
      await help(electron,name+"-help");
      assert.ok(await page.locator(".node-add-agent").isVisible());
    }
    console.log(platform,restart?"restart":"initial", app.version ? app.version() : await app.evaluate(()=>process.versions.electron));
    if(audit) return await audit({page,app,open,control,shot});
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
    await panel.locator(".managed-cli").first().waitFor();
    assert.deepEqual(await app.evaluate(()=>globalThis.qa.permissions),[]);
    const reads=await app.evaluate(()=>globalThis.qa.toolboxCalls);
    assert.equal(reads.length,1);
    assert.doesNotMatch(await panel.innerText(),/扫描|未找到|Rescan|Not scanned|Not found/);
    console.log(JSON.stringify({setupReads:reads}));
    await panel.getByRole("button",{name:"工作文件夹使用说明"}).click();
    await panel.getByRole("region",{name:"派派能在哪里启动任务？"}).waitFor();
    await page.keyboard.press("Escape");
    await panel.waitFor();
    await shot("panel");
    await help(true,"panel-help");
    assert.equal(await panel.getByRole("button",{name:/^更新/}).count(),0);
    await panel.locator(".agent-more:has(.update-dot)").click();
    await panel.locator(".agent-menu").getByRole("button",{name:/更新 Gemini.*1\.1/}).click({trial:true});
    await shot("panel-update");
    await page.keyboard.press("Escape");
    async function probe(change) {
      Object.assign(mac.agent_probes[0],change);
      await control({toolbox:mac.agent_probes});
      const sync=page.waitForResponse(r=>new URL(r.url()).pathname==="/api/v1/workspace");
      await page.waitForTimeout(320); // Existing foreground event debounce is 300 ms.
      await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
      await sync;
    }
    await probe({progress:{action:"install",bytes:31,total:100}});
    await panel.getByText(/31%/).waitFor();
    await shot("progress");
    await probe({progress:{action:"install",error:"network"}});
    await panel.getByText(/下载失败/).waitFor();
    await shot("download-error");
    await probe({progress:null});
    await panel.getByText(/下载失败/).waitFor({state:"hidden"});
    await Promise.all([page.waitForResponse(r=>r.url().endsWith("/cli/codex")),panel.getByText("安装",{exact:true}).click()]);
    assert.deepEqual(calls,["install"]);
    await probe({found:true,status:"needs_login"});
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
    const folders=panel.locator(".working-folders"), add=folders.getByRole("button",{name:"添加文件夹"});
    const done=panel.getByText("完成",{exact:true});
    async function pick(mode) {
      await control({pick:mode});
      await add.click();
      await panel.locator('.working-folders[aria-busy="false"]').waitFor();
    }
    await pick("cancel");
    assert.equal(await folders.locator(".working-folder").count(),0);
    assert.equal(await done.count(),0);
    await pick("fail");
    await folders.getByRole("alert").waitFor();
    await shot("folder-error");
    await control({pick:"cancel"});
    await folders.getByRole("button",{name:"重试"}).click();
    await folders.getByRole("alert").waitFor({state:"hidden"});
    await pick("multi");
    await done.waitFor();
    assert.equal(await folders.locator(".working-folder").count(),2);
    await shot("ready");
    await folders.getByRole("button",{name:"移除 /Demo/PaiCo"}).click();
    await folders.getByText("/Demo/PaiCo",{exact:true}).waitFor({state:"hidden"});
    await folders.getByText("/Demo/Design",{exact:true}).waitFor();
    await pick("expired");
    await done.waitFor({state:"hidden"});
    assert.equal(await folders.locator(".working-folder").count(),0);
    await pick("multi");
    await done.click();
    await hint.waitFor({state:"hidden"});
    assert.equal(await field.inputValue(),"草稿");
    await devices("resume");
    await page.getByRole("switch",{name:"Codex",checked:true}).waitFor();
    await page.getByRole("button",{name:"移除 /Demo/PaiCo"}).click();
    await page.getByText("/Demo/PaiCo",{exact:true}).waitFor({state:"hidden"});
    await page.getByText("/Demo/Design",{exact:true}).waitFor();
    await open("another","blank","en",805);
    await hint.waitFor();await shot("english");
    await hint.locator(".primary").click();
    await panel.waitFor();await shot("english-panel");
    await help(true,"english-help");
    await control({pick:"multi"});
    await folders.getByRole("button",{name:"Add folders"}).click();
    await folders.getByText("/Demo/Design",{exact:true}).waitFor();
    setWorkspace("switched","blank","en");
    await app.evaluate(()=>globalThis.qa.switchTo("switched"));
    await panel.waitFor({state:"hidden"});
    await hint.locator(".primary").click();
    await panel.locator('.working-folders[aria-busy="false"]').waitFor();
    assert.equal(await folders.locator(".working-folder").count(),0);
    assert.deepEqual(await app.evaluate(()=>globalThis.qa.calls.at(-1)),["list","switched"]);
    await shot("switched");
    await panel.getByRole("button",{name:/Set up later|稍后再配置/}).click();
    await open("ready","ready");
    assert.equal(await hint.count(),0);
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
    await open("unbound","blank");
    assert.equal(await hint.count(),0);
    await open("send","offline");
    await hint.waitFor();await field.fill("你好");
    await Promise.all([page.waitForResponse(r=>r.url().endsWith("/ella/chat")),field.press("Enter")]);
    await page.locator(".user-message").first().waitFor();
    assert.equal(await hint.count(),0);await shot("send");
    await open("send","blank");
    assert.equal(await hint.count(),0);
    await open("short","blank","en",820);
    await page.setViewportSize({width:820,height:410});
    await hint.locator(".primary").click();
    await panel.getByText("Set up later").click({trial:true});
    await panel.getByText("Add folders").click({trial:true});
    await shot("short");
    await panel.getByText("Set up later").click();
    for(const mode of ["history","read"]) {
      await open(mode,mode);
      await page.locator(".assistant-message").first().waitFor();
      await page.evaluate(()=>window.skiffDesktop.runnerStatus());
      assert.equal(await hint.count(),0);
    }
    assert.deepEqual(calls,["install","enable","chat"]);
  } finally {await app.close();}
}
module.exports=run;
if(require.main===module)(async()=>{await run("chrome");await run("electron");await run("electron",true);assert.deepEqual(errors,[]);console.log("667 Chrome and Electron production renderer passed");})()
.catch(e=>{console.error(e,errors);process.exitCode=1;});

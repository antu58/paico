// Same synthetic account, real Chrome → Electron restarts. Only the isolated shell's hint file is reset.
const assert = require("node:assert/strict");
const {existsSync,unlinkSync,readFileSync} = require("node:fs");
const {join} = require("node:path");
const {selectCases} = require("../../shared/browser.cjs");
const run = require("../../devices/ui/local-setup.audit.cjs");
const v = require("../../../packages/protocol/testdata/host-v1/http.json");
const {events} = require("../../../packages/protocol/testdata/host-v1/sse.json");
const extension = process.env.SKIFF_QA_HOST_FIXTURE && JSON.parse(readFileSync(process.env.SKIFF_QA_HOST_FIXTURE,"utf8"));
const workspace = extension?.workspacePath ?? "/api/v1/workspace";
const user="a".repeat(32), id="node-mac";
const toolbox=["claude","gemini"].map(engine=>({engine,managed:true,found:true,runnable:false,status:"needs_login"}));

function snapshot(ready) {
  const state=structuredClone(ready?v.first.body:v.attached.body);
  const node=structuredClone(v.node.body);
  Object.assign(node,state.nodes[0],{node_id:id,name:"本机",host_bot_ids:[],supports_terminal:true});
  node.agents=ready ? [{...node.agents[0],engine:"claude",name:"Claude"}] : [];
  node.agent_probes=ready ? [{...node.agent_probes[0],engine:"claude"}] : [];
  if(ready)Object.assign(state.onboarding,{configured_host_node_ids:[id],ready_host_node_ids:[id],setup_host_node_id:id});
  return {...state,nodes:[node]};
}

async function replay(theme) {
  let dismissed=0, file, pid;
  for(const scene of ["web","new","restart","reinstall","configured","detected","form"]){
    const desktop=!["web","form"].includes(scene);
    const restart=["restart","configured"].includes(scene);
    if(["reinstall","detected"].includes(scene))unlinkSync(file);
    await run(desktop?"electron":"chrome",restart,async({page,app,control,shot})=>{
      const origin="http://127.0.0.1:"+(restart?46772:46771);
      let state=desktop && scene!=="detected" ? snapshot(false) : structuredClone(v.zero.body);
      state.onboarding.extensions.host_acquisition=true;
      if(desktop){
        await control({user,toolbox});
        const path=join(await app.evaluate(({app})=>app.getPath("userData")),"desktop-settings.json");
        if(file)assert.equal(path,file);
        file=path;
        assert.notEqual(pid,app.process().pid);
        pid=app.process().pid;
        assert.equal(existsSync(file),restart);
      }
      await page.route("**/*",route=>{
        const req=route.request(),path=new URL(req.url()).pathname.replace("/identity-api/","/");
        if(new URL(req.url()).origin!==origin)return route.abort();
        if(path==="/" || /^\/(assets|flat-avatars|soft-avatars|jelly-avatar|river)\//.test(path) || path==="/theme-init.js")return route.fallback();
        if(!path.startsWith("/api/"))return route.abort();
        const send=json=>route.fulfill({json});
        if(path==="/api/me")return send({user_id:user,subject:user});
        if(path===workspace || path===workspace+"/delta")return send({...state,show_onboarding_guide:!dismissed});
        if(path==="/api/v1/workspace/onboarding"){
          assert.equal(req.method(),"PATCH");
          assert.deepEqual(req.postDataJSON(),{dismissed:true});
          dismissed++;
          return send({show_onboarding_guide:false});
        }
        if(path.endsWith("/register-device")){
          if(scene==="detected")state=snapshot(true);
          return send({});
        }
        if(path.endsWith("/notifications/visibility"))return send({});
        if(path.endsWith("/streams"))return send({streams:[]});
        assert.equal(req.method(),"GET",path);
        return send([]);
      });
      await page.addInitScript(({theme,ready})=>{
        localStorage.setItem("skiff.theme",theme);
        localStorage.setItem("skiff.language","zh");
        if(!window.skiffDesktop)localStorage.setItem("skiff.auth.session",JSON.stringify({token:"fixture",email:"test@example.invalid",expiresAt:Date.now()+3600000}));
        const fetch=window.fetch;
        window.fetch=(url,options)=>String(url).endsWith("/notifications/stream") ?
          Promise.resolve(new Response(new ReadableStream({start(stream){
            stream.enqueue(new TextEncoder().encode("event: ready\ndata: "+JSON.stringify(ready)+"\n\n"));
          }}),{headers:{"Content-Type":"text/event-stream"}})) : fetch(url,options);
        new MutationObserver(records=>{
          if(records.some(r=>[...r.addedNodes].some(el=>el.matches?.(".host-onboarding"))))window.opened=true;
        }).observe(document,{childList:true,subtree:true});
      },{theme,ready:events[0].data});
      const guide=page.locator(".host-onboarding"),tools=guide.locator(".managed-cli");
      const close=()=>guide.getByRole("button",{name:"暂不"}).click();
      const makeReady=async()=>{
        state=snapshot(true);
        await page.evaluate(()=>window.dispatchEvent(new Event("paico:local-host-ready")));
        await guide.waitFor({state:"detached"});
      };
      const empty=page.locator(".main-area .river-empty button");
      const photo=async name=>{
        assert.equal(await page.evaluate(()=>document.documentElement.dataset.theme),theme);
        assert(await page.locator("dialog[open]").evaluateAll(ds=>ds.every(d=>{
          const r=d.getBoundingClientRect();
          return r.left>=0 && r.right<=innerWidth && r.bottom<=innerHeight && d.scrollWidth<=d.clientWidth+1;
        })));
        await shot(theme+"-"+name);
      };
      await page.setViewportSize({width:1180,height:820});
      const sync=page.waitForResponse(r=>r.url().includes(workspace+"/delta"));
      await page.goto(origin);
      await empty.waitFor();
      await sync;
      if(scene==="web"){
        await guide.getByText("自己的电脑").waitFor();
        await Promise.all([page.waitForResponse(r=>r.url().endsWith("/workspace/onboarding")),close()]);
      }else if(restart || scene==="detected"){
        if(scene==="detected")await page.waitForFunction(async user=>!await window.skiffDesktop.claimSetupHint(user,"check"),user);
        await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
        assert.equal(await page.evaluate(()=>!!window.opened),false);
        assert(existsSync(file));
      }else if(desktop){
        try{await tools.nth(1).waitFor();}
        catch(error){await photo("missing-local-setup");throw error;}
        assert.equal(existsSync(file),false);
        assert.equal(await guide.getByRole("button",{name:"登录",exact:true}).count(),2);
        if(scene==="new"){
          await photo("first");
          await close();
        }else await makeReady();
        assert(existsSync(file));
      }
      if(scene==="form" || scene==="restart"){
        for(const opener of [empty,page.locator(".sidebar-new-pai:visible")]){
          await opener.click();
          const form=page.getByRole("dialog",{name:"新建派派"});
          await form.locator("input").fill("小禾");
          await form.locator("textarea").fill("整理每周的项目进展");
          assert.equal(await form.locator("select option:checked").innerText(),"暂无可用设备");
          assert(await form.getByRole("button",{name:"创建",exact:true}).isDisabled());
          const action=form.getByRole("button",{name:desktop?"配置本机智能体":"添加设备",exact:true});
          if(opener===empty)await photo("form");
          else if(desktop)await form.locator("select").selectOption(id);
          await action.click();
          if(desktop)await tools.nth(1).waitFor();
          else{
            await guide.getByText("自己的电脑").waitFor();
            assert.equal(await guide.locator(".host-action-row").count(),extension?3:2);
            if(extension)await guide.getByRole("button",{name:extension.zh}).waitFor();
          }
          if(opener===empty){
            await photo("devices");
            await close();
          }else{
            await makeReady();
            assert(await form.getByRole("button",{name:"创建",exact:true}).isEnabled());
            assert.equal(await form.locator("select").inputValue(),id);
            assert.equal(await action.count(),0);
          }
          assert.equal(await form.locator("input").inputValue(),"小禾");
          assert.equal(await form.locator("textarea").inputValue(),"整理每周的项目进展");
          await form.getByRole("button",{name:"关闭",exact:true}).click();
        }
      }
      assert.equal(dismissed,1);
      console.log(theme,scene,"PASS",JSON.stringify({dismissed}));
    });
  }
  unlinkSync(file);
}
(async()=>{
  for(const theme of selectCases(["light","dark"],x=>x))await replay(theme);
})().catch(error=>{console.error(error);process.exitCode=1;});

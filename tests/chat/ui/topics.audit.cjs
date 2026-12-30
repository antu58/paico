// Build both clients in remote mode. Exercise the actual network stack against a disposable loopback gateway.
const assert = require("node:assert/strict");
const {selectCases} = require("../../shared/browser.cjs");
const {once} = require("node:events");
const {createServer} = require("node:http");
const {join, resolve, sep} = require("node:path");
const {realpathSync} = require("node:fs");
const {chromium, _electron} = require("playwright");
const desktop = resolve(__dirname, "../../../apps/desktop");
const {createPageServer} = require(join(desktop, "dist/page-server"));
const {resolveDesktopTestUserData, assertDesktopUserData} = require(join(desktop, "test/auth-session-harness.cjs"));
const workspace = require("../../../packages/protocol/testdata/host-v1/http.json").complete.body;
const photos = require("../../../server/assets/default-photos.json");
workspace.bots[0].avatar = photos["mascot:ella"];
const out = realpathSync(process.env.SKIFF_QA_DIR);
const phoneOnly = process.env.PAICO_PHONE_ONLY === "1";
assert(process.env.PAICO_PHONE_ONLY === undefined || ["0","1"].includes(process.env.PAICO_PHONE_ONLY), "Invalid PAICO_PHONE_ONLY");
assert(!phoneOnly || process.env.SKIFF_QA_CASE!=="all","conflicting PAICO_PHONE_ONLY");
assert(out.startsWith(resolve(__dirname, "../../.runs") + sep));
assert.equal(process.argv.length, 2);

async function check(platform, width, theme, lang, chrome, count=31, portrait, palette, stress) {
  const app = platform === "electron", mobile = width < 768;
  const t = (zh, en) => lang === "zh" ? zh : en;
  const name = [platform, width, theme, lang].join("-");
  const bot=workspace.bots[0].id, user="f".repeat(32), now=new Date().toISOString();
  const row=(id,title,status="active")=>({id,user_id:user,bot_id:bot,title,is_main:!status,topic_status:status,
    updated_at:now,last_message_at:now,status:"idle",unread_count:0,messages:[]});
  const height=portrait?872:820;
  const workers=[];
  const bots=portrait || palette ? [{...workspace.bots[0],avatar:portrait ?? photos["mascot:design"]}] : workspace.bots;
  const main=row(workspace.onboarding.first_session_id,"default",null);
  const split={proposal_id:"proposal",status:"pending",title:t("项目排期","Project schedule"),context_summary:t("整理里程碑和交付日期。","Collect milestones and delivery dates.")};
  const message=(id,fields)=>({id,session_id:main.id,role:"assistant",content:"compatibility text",status:"sent",created_at:now,...fields});
  main.messages=[message("external",{role:"user",source:{kind:"forward",channel:"feishu"},content:t("安排下周的评审","Plan next week’s review")}),
    message("regular",{content:t("周三上午还有空。","Wednesday morning is free.")}),
    message("note",{topic_message:{source_session_id:"source",source_bot_id:bot,ask:false,conclusion:t("已确认场地","Venue confirmed")}}),
    message("proposal",{topic_split:split})];
  if(palette) {
    const lines=["周末想去看展，顺便逛一下附近的书店。","先去市美术馆看水彩展，午饭后沿河散步，最后到书店休息。",
      "美术馆几点开门？","周六上午九点开门。建议从南门入馆，二层是常设展，三层是临时展厅。",
      "把上午的安排再放慢一点。","那就十点出发，先看水彩展。午餐可以选河边的小店，书店放在下午三点。"];
    main.messages=Array.from({length:24},(_,i)=>message("plan"+i,{role:i%2?"assistant":"user",content:lines[i%lines.length]}));
  }
  const history=stress==="history" && require("./topic-history.cjs")(main,message);
  const transfer=stress==="transfer" && require("./topic-transfer.cjs")({main,message,bot,workers,split,now});
  const long=t("跨设备协作中的设计评审、历史记录整理和会前资料准备清单","Design review and meeting notes across devices");
  const topics=Array.from({length:count},(_,i)=>row("row"+i,i<2?long:i<5?i+" "+long:t("备忘 ","Notes ")+i));
  if(mobile && count)topics[0].messages=[message("list",{session_id:"row0",
    content:Array.from({length:60},(_,i)=>"- "+t("评审记录 ","Review notes ")+(i+1)).join("\n")})];
  const review=t("选择评审日期","Select a review date");
  if(count>=4){
    topics[0].status="running";
    topics[1].unread_count=1;
    topics[1].messages=[message("same",{session_id:topics[1].id,content:"Second ID"})];
    Object.assign(topics[2],{needs_you:true,status:"running",unread_count:1,messages:[
      message("review",{session_id:topics[2].id,content:review,question_card:{kind:"item-decision",title:review}})]});
  }
  const external={...row("inbound","Not a topic"),connector_kind:"feishu"};
  const clients=new Set(),unexpected=[],writes=[],changes=[];
  let reads=0;
  let sequence=0, mode="accept", release;
  function emit(type,id,payload) {
    const event={type,user_id:user,event_id:"e"+(++sequence),occurred_at:now,resource_type:type.split(".")[0],resource_id:id,payload};
    for(const client of clients)client.write("event: "+type+"\ndata: "+JSON.stringify(event)+"\n\n");
  }
  const update=()=>emit("message.created",split.proposal_id,{operation:"update",session_id:main.id,role:"assistant"});
  const server = createServer(async (req, res) => {
    const {pathname:path, searchParams} = new URL(req.url, "http://localhost");
    const send = (data, status = 200) => res.writeHead(status, {"Content-Type":"application/json", "Cache-Control":"no-store"}).end(JSON.stringify(data));
    if (path === "/oauth2/browser-session") return send({protocol_version:1, active:true});
    if (req.headers.authorization !== "Bearer synthetic") return send({}, 401);
    if(transfer && path.startsWith("/api/v1/attachments/"))return transfer.content(res,path);
    if (path === "/api/me") return send({subject:"fixture", user_id:user});
    if (path === "/notifications/stream") {
      clients.add(res);
      res.on("close", () => clients.delete(res));
      res.writeHead(200, {"Content-Type":"text/event-stream"});
      res.write('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n');
      return;
    }
    if (path === "/api/v1/workspace/streams") return send({streams:[]});
    if(path==="/api/v1/search"){
      const found=topics[4];
      return send({messages:[],tasks:[],sessions:[{session_id:found.id,bot_id:bot,bot_name:workspace.bots[0].name,
        title:found.title,last_message_at:now,highlights:[{start:0,end:1}]}],counts:{messages:0,sessions:1,tasks:0},has_more:{}});
    }
    const rows=[external,...topics,main];
    if(/^\/api\/v1\/(pc\/)?workspace(\/delta)?$/.test(path))
      return send({...workspace,bots,sessions:rows.map(({topic_status,...s})=>history && path.endsWith("/delta") ?
        {...s,changed_message_ids:[],messages:[]} : s),tasks:[],skills:[],workers,schedules:[],connectors:[],notifications:[]});
    const current=rows.find(s=>path.startsWith("/api/v1/sessions/"+s.id+"/"));
    if(current && path.endsWith("/read")){current.unread_count=0;return send({});}
    if(history && current===main && path.endsWith("/messages") && searchParams.has("before_cursor"))return send(history.older(searchParams));
    if(current && path.endsWith("/messages"))return send({items:current.messages,has_more:false});
    if(path==="/api/v1/bots/"+bot+"/topics" && req.method==="GET"){
      const offset=Number(searchParams.get("offset")),limit=Number(searchParams.get("limit"));
      const list=topics.filter(s=>s.topic_status===searchParams.get("status"));
      return send({main_session:main,items:list.slice(offset,offset+limit),has_more:offset+limit<list.length});
    }
    if(path==="/api/v1/message-resources/files/files/f" && searchParams.get("preview")==="1"){
      res.writeHead(200,{"Content-Type":"text/plain","Cache-Control":"private, no-store"});
      if(++reads===1)return res.end("topic-only");
      return res.write("pending");
    }
    if(req.method==="GET")return send([]);
    if(path.includes("/sessions/"))changes.push(path);
    let raw="";for await(const chunk of req)raw+=chunk;
    const data=JSON.parse(raw||"{}");
    if(current===main && path.endsWith("/topic-split")){
      writes.push(data);
      if(mode==="retry"){mode="accept";return send({code:"TOPIC_BUSY"},409);}
      if(data.decision==="decline"){split.status="declined";update();return send({topic_split:split});}
      const target=row("new-"+sequence,data.title||split.title);
      Object.assign(split,{status:"accepted",session_id:target.id,title:target.title});
      target.messages=[message("summary",{session_id:target.id,topic_context:{source_session_id:main.id,proposal_id:"proposal",context_summary:split.context_summary}})];
      if(transfer)transfer.attach(target);
      else target.messages.push(message("files",{session_id:target.id,content:"",resource_card:{
        schema:1,id:"files",kind:"files",rev:1,title:"Review",items:[{id:"f",name:"plan.txt",size_bytes:10,
          node_id:"mac",device_name:"Mac",mime_type:"text/plain",preview_kind:"text"}]}}));
      topics.unshift(target); update();
      if(mode==="conflict")return send({code:"TOPIC_SPLIT_RESOLVED"},409);
      const body={session:target,session_id:target.id,topic_split:{...split}};
      if(mode==="late"){release=()=>send(body);return;}
      return setTimeout(()=>send(body),480);
    }
    if(path==="/api/v1/bots/"+bot+"/topics" && req.method==="POST"){
      const target=row("manual",data.title);topics.unshift(target);return send(target,201);
    }
    if(current&&current!==main&&path.endsWith("/topic")&&req.method==="PATCH"){
      current.topic_status=data.status;return send(current);
    }
    if(current && path.endsWith("/title/generate"))return send({title:"Team review"});
    if(current && path.endsWith("/state") && typeof data.title==="string"){
      current.title=data.title;current.updated_at=new Date().toISOString();return send(current);
    }
    if(path.includes("/sessions/")||path.endsWith("/sessions"))unexpected.push(path);
    send([]);
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const url = "http://127.0.0.1:" + server.address().port;
  const profile = app && resolveDesktopTestUserData();
  let browser, page, relay;
  try {
    if (app) {
      browser = await _electron.launch({executablePath:require(join(desktop,"node_modules/electron")),
        args:[desktop, "--user-data-dir="+profile.userData, "--use-mock-keychain"],
        env:{...process.env, SKIFF_WEB_URL:"", SKIFF_GATEWAY_URL:url, SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")}});
      await assertDesktopUserData(browser, profile.userData);
      page = await browser.firstWindow();
      await browser.evaluate(({BrowserWindow}, [w,h]) => BrowserWindow.getAllWindows()[0].setContentSize(w,h), [width,height]);
      await page.waitForLoadState();
    } else {
      relay = createPageServer({webRoot:resolve(desktop,"../web/dist"), packaged:true, gateway:()=>url, proxyFor:async()=>undefined});
      browser = await chrome.newContext({viewport:{width,height}, deviceScaleFactor:palette?2:1, hasTouch:mobile, serviceWorkers:"block"});
      page = await browser.newPage();
      await page.goto(await relay.pageURL());
    }
    page.setDefaultTimeout(5500);
    page.on("pageerror", error => unexpected.push(error.name));
    await page.emulateMedia({reducedMotion:"reduce"});
    await page.addInitScript(({theme,lang})=>{
      localStorage.setItem("skiff.theme",theme);
      localStorage.setItem("skiff.language",lang);
    },{theme,lang});
    await page.evaluate(async app => {
      const login = {token:"synthetic", loginId:"fixture", email:"tester@example.test", expiresAt:Date.now()+900000};
      if (app) {
        const {baseUrl,clientId} = await window.skiffDesktop.serverSettings();
        await window.skiffDesktop.storeAuthSession({...login,gateway:baseUrl,clientId});
      } else localStorage.setItem("skiff.auth.session", JSON.stringify(login));
    },app);
    await page.reload();
    const loc = selector => page.locator(selector);
    const button = (scope, label) => scope.getByRole("button", {name:label,exact:true});
    const shot=async step=>{
      assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth &&
        [...document.querySelectorAll(".topic-split button,.topic-context button")].every(el=>{
          const r=el.getBoundingClientRect();return r.left>=0&&r.right<=innerWidth+1;
        })));
      if (stress || palette || !process.env.SKIFF_QA_CASE || process.env.SKIFF_QA_CASE==="all" || ["initial","topics-archived-empty","archive-fallback"].includes(step))
        await page.screenshot({path:join(out,name+"-"+step+".png"),scale:palette?"device":"css"});
    };
    const heading=loc(".sidebar-pai-main").first(), rows=loc(".sidebar-session-row");
    const proposal=loc(".topic-split"),create=proposal.locator(".primary");
    const editor=loc('dialog[open] input'),save=loc('dialog[open] .primary');
    await loc('[data-auth-state="signed-in"]').waitFor();
    if(app) {
      await button(page,t("暂不","Not now")).click();
      await loc("dialog.host-onboarding").waitFor({state:"hidden"});
    }
    const tabs=loc(".session-tab"), titles=loc(".session-tab-title"), mainTab=tabs.first();
    const track=loc(".topic-tabs"), opened=track.locator(".session-tab-select"), composer=loc(".composer textarea");
    const selected=id=>loc('.bot-workspace[data-session-id="'+id+'"]').waitFor();
    const tap=el=>mobile?el.tap():el.click();
    const tab=index=>tabs.nth(index).locator(".session-tab-select");
    const close=async el=>{
      if(mobile){
        await el.scrollIntoViewIfNeeded();
        const box=await el.boundingBox(),client=await browser.newCDPSession(page);
        await client.send("Input.dispatchTouchEvent",{type:"touchStart",touchPoints:[{x:box.x+box.width/2,y:box.y+box.height/2}]});
        await loc(".agent-menu .session-tab-close").waitFor();
        await client.send("Input.dispatchTouchEvent",{type:"touchEnd",touchPoints:[]});
        await client.detach();
      }else await el.click({button:"right"});
      await tap(loc(".agent-menu .session-tab-close"));
    };
    const reconnect=async()=>{
      const reread=page.waitForResponse(r=>r.url().includes("/workspace"));
      for(const client of clients)client.write('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n');
      await (await reread).finished();
    };
    const openRow=async index=>{
      if(mobile)await loc(".mobile-list-button").tap();
      await tap(rows.nth(index));
    };
    await heading.waitFor();
    if(history)return await history.verify(page,emit,shot);
    if(transfer){
      if(mobile)await heading.tap();
      page.on("console",entry=>{if(entry.type()==="error")unexpected.push(entry.text());});
      await transfer.verify({page,create,emit,shot,writes,selected,mainTab,topics,desktop:app && browser,out});
      assert.deepEqual(unexpected,[]);
      return;
    }
    if(palette) {
      assert.equal(await page.evaluate(()=>document.documentElement.dataset.theme),theme);
      const scroll=loc(".chat-scroll"), motion=loc(".pai-motion [data-motion]");
      const photo=loc('.pai-motion [data-avatar-mode="photo"] img');
      const runtime={running:true,active_turn:false,running_workers:0,active_collaborations:0,pending_receipts:0,queued_messages:0};
      await page.clock.install();
      await page.emulateMedia({reducedMotion:"no-preference"});
      await loc("#message-plan15").waitFor({state:"attached"});
      const still=async()=>{
        await motion.waitFor({state:"detached"});
        await photo.waitFor();
        await page.waitForFunction(src=>document.querySelector(".pai-motion img")?.src===src,
          "data:image/png;base64,"+bots[0].avatar.split(":").at(-1));
        await photo.evaluate(img=>img.decode());
      };
      for(const id of ["ella","visual-orange","panda","lion","rabbit","black"]) {
        bots[0].avatar=photos["mascot:"+id];
        workers.length=0;
        delete main.runtime_activity;
        topics[0].runtime_activity={...runtime,active_turn:true};
        await reconnect();
        await loc('.pai-motion canvas[data-motion="ponder"]').waitFor();
        await scroll.evaluate(el=>{el.scrollTop=el.scrollHeight;});
        await shot(id+"-ponder");
        topics[0].runtime_activity={...runtime,active_collaborations:1};
        await reconnect();
        await loc('.pai-motion [data-motion="work"]').waitFor();
        {
          const first=await motion.evaluate(c=>c.toDataURL());
          await page.clock.runFor(1040);
          assert.notEqual(await motion.evaluate(c=>c.toDataURL()),first);
          await motion.evaluate((canvas,hex)=>{
            const rgb=[0,2,4].map(k=>parseInt(hex.slice(k,k+2),16));
            const data=canvas.getContext("2d").getImageData(0,0,canvas.width,canvas.height).data;
            // Opaque samples on the bell, short tentacle and reaching arm, clear of the computer.
            for(const [x0,x1,y0,y1] of [[38,55,91,99],[32,51,115,130],[67,92,118,126]]){
              let seen=0;
              for(let y=y0;y<y1;y++)for(let x=x0;x<x1;x++){
                const at=(canvas.width*y+x)*4;
                if(data[at+3]!==255)continue;
                seen++;
                for(let k=0;k<3;k++){
                  const j=(k+1)%3,d=rgb[k]-rgb[j],v=data[at+k]-data[at+j];
                  if(d===0?v!==0:v*d<0)throw Error("Colour mismatch at "+[x,y]);
                }
              }
              if(!seen)throw Error("Missing portrait region");
            }
          },bots[0].avatar.split(":")[2]);
        }
        await shot(id+"-work");
        delete topics[0].runtime_activity;
        main.runtime_activity={...runtime,running_workers:1};
        workers.push({id:"visit",bot_id:bot,session_id:main.id,task:"整理周末参观计划",engine:"codex",node_id:"mac",updated_at:now,status:"running"});
        await reconnect();
        await still();
        await loc(".session-runtime").filter({hasText:"1 台设备在工作"}).waitFor();
        await shot(id+"-dispatched");
        await scroll.evaluate(el=>{
          const line=el.querySelector("#message-plan15 .message-content");
          const edge=el.parentElement.querySelector(".chat-top-edge");
          const bounds=edge.getBoundingClientRect();
          const layers=Array.from(edge.children,child=>getComputedStyle(child));
          if (bounds.height<el.parentElement.querySelector(".compact-chat-heading").offsetHeight ||
              Math.abs(bounds.top-el.getBoundingClientRect().top)>1 || getComputedStyle(edge).pointerEvents!=="none" ||
              new Set(layers.filter(layer=>layer.maskImage.includes("gradient") && layer.backdropFilter.includes("blur("))
                .map(layer=>layer.backdropFilter)).size<3) throw Error("Missing progressive chat blur");
          el.scrollTop+=line.getBoundingClientRect().top-(bounds.top+bounds.height/2);
        });
        assert(await scroll.evaluate(el=>el.scrollTop>0 && el.scrollTop+el.clientHeight<el.scrollHeight &&
          getComputedStyle(el).maskImage.includes("linear-gradient")));
        await shot(id+"-scroll");
        await page.clock.pauseAt(new Date(await page.evaluate(()=>Date.now()+500)));
        await page.clock.fastForward(60_100);
        await loc('.pai-motion canvas[data-motion="nap"]').waitFor();
        // 1.6 s opening hold plus frame 137 at 30 fps, the sail's highest point.
        await page.clock.runFor(6180);
        assert(await motion.evaluate(canvas=>{
          const r=canvas.getBoundingClientRect(), base=canvas.parentElement.getBoundingClientRect();
          return r.top>=0 && r.top<base.top && Math.abs(r.bottom-base.bottom)<0.1;
        }));
        if(id==="lion") assert(await motion.evaluate(canvas=>{
          const top=canvas.getContext("2d").getImageData(0,0,canvas.width,4).data;
          return top.some((value,i)=>i%4===3 && value>160);
        }));
        await shot(id+"-nap");
        await page.clock.runFor(1850);
        await page.clock.resume();
        await still();
      }
      assert.deepEqual(unexpected,[]);
      console.log("PASS portrait activity and tint",name);
      return;
    }
    const visible=Math.min(4,count);
    const green=theme==="light"?"rgb(38, 139, 73)":"rgb(82, 191, 120)";
    if(count)await rows.nth(visible-1).waitFor();
    assert.equal(await rows.count(),visible);
    if(count>=4){
      for(const [i,status] of ["running","complete-unread","attention"].entries())
        assert.deepEqual(await rows.nth(i).locator("[data-status]").evaluateAll(es=>es.map(e=>e.dataset.status)),[status]);
      assert.equal(await heading.locator("[data-status]").count(),0);
      assert.equal(await rows.nth(1).locator("[data-status]").evaluate(el=>getComputedStyle(el).backgroundColor),green);
      assert.equal(await loc(".sidebar-hash").count(),4);
      const x=async el=>(await el.boundingBox()).x;
      assert(Math.abs(await x(heading.locator("strong"))-await x(rows.first().locator(".session-name")))<1);
    }
    if(mobile){
      await shot("list");
      if(width===320)assert(await loc(".mobile-nav button").evaluateAll(items=>{
        const rects=items.map(el=>{
          const range=document.createRange();
          range.selectNodeContents(el.lastChild);
          return range.getBoundingClientRect();
        });
        return rects.every((r,i)=>r.left>=(i ? rects[i-1].right+2 : 0) && r.right<=innerWidth);
      }));
      await heading.tap();
      assert(!await loc(".mobile-nav").isVisible());
    }
    async function dismissSetup() {
      if(!app)return;
      await loc(".host-onboarding .ghost").click();
      await loc(".toast-close").click();
      await loc(".toast").waitFor({state:"detached"});
    }
    await dismissSetup();
    await create.waitFor();
    assert.equal(await page.getByText("compatibility text",{exact:true}).count(),0);
    assert.equal(await loc(".sidebar-compose,.workspace-titlebar-actions .session-more,.compact-chat-heading .session-more,.session-tabs [data-status]").count(),0);
    if(count)await opened.nth(visible-1).waitFor({state:"attached"});
    assert.equal(await loc(".session-tab-close,.assistant-message > .avatar,.user-message > .user-avatar").count(),0);
    assert(await loc(".chat-area").evaluate(el=>{
      const rect=s=>el.querySelector(s).getBoundingClientRect();
      const box=rect(".composer"),title=rect(".pai-motion");
      return Math.abs(rect(".assistant-message .message-content").left-box.left)<1 &&
        Math.abs(rect(".user-bubble").right-box.right)<1 && Math.abs(title.left+title.right-(el.closest(".browser-shell") ? box.left+box.right : innerWidth))<2;
    }));
    if(count)assert(await loc(".session-tabs").evaluate((strip,mobile)=>{
      const edge=strip.parentElement.querySelector(".chat-top-edge").getBoundingClientRect();
      const row=strip.getBoundingClientRect();
      return row.height===(mobile ? 44 : 36) && edge.bottom>row.bottom &&
        [...strip.querySelectorAll(".session-tab")].every(tab=>{
          const style=getComputedStyle(tab);
          return style.backdropFilter.includes("blur(4px)") && style.backgroundImage.includes("gradient") &&
            style.borderRadius==="7px" && tab.offsetHeight===32;
        });
    },mobile),"Individual frosted tabs and a separate reading edge");
    if(count && !mobile && platform==="electron"){
      const sidebar=loc(".chat-sidebar");
      assert.match(await sidebar.locator(".sidebar-scroll").evaluate(el=>getComputedStyle(el).scrollbarColor),/rgba\(0, 0, 0, 0\)$/);
      const dark=theme==="dark";
      assert.deepEqual(await sidebar.evaluate(el=>[getComputedStyle(el).backgroundColor,getComputedStyle(el).borderRadius,
        getComputedStyle(el.querySelector(".selected")).backgroundColor,getComputedStyle(document.querySelector(".main-area")).backgroundColor]),
        dark ? ["rgb(16, 17, 20)","16px","rgb(29, 32, 38)","rgb(8, 9, 10)"] :
          ["rgb(248, 249, 251)","16px","rgb(238, 240, 244)","rgb(255, 255, 255)"]);
      const main=await mainTab.boundingBox(),area=await loc(".chat-area").boundingBox();
      assert.equal(main.x-area.x,10);
    }else if(count === 1)assert(await loc(".session-tabs").evaluate(el=>{
      const {left,right}=el.getBoundingClientRect();
      const first=el.querySelector(".session-tab"),last=el.querySelector(".topic-tabs .session-tab");
      return Math.abs(first.getBoundingClientRect().left+last.getBoundingClientRect().right-left-right)<2;
    }));
    if(portrait){
      await page.emulateMedia({reducedMotion:"no-preference"});
      await tap(tab(1));await selected("row0");
      const photo=loc('.pai-motion [data-avatar-mode="photo"] img');
      const original=await photo.getAttribute("src");
      await photo.evaluate(img=>img.decode());
      await shot("photo");
      const worker=(id,status,session_id)=>({id,bot_id:bot,session_id,task:"核对设计文件",engine:"codex",node_id:"mac",updated_at:now,status});
      workers.push(worker("active","running","row0"),worker("old","cancelled","row0"),worker("older","canceled","row0"));
      await reconnect();
      await loc(".session-runtime").filter({hasText:"1 台设备在工作"}).waitFor();
      assert.equal(await loc("#message-active, #message-old, #message-older").count(),0);
      const work=loc('.pai-motion canvas[data-motion="work"]');
      assert.equal(await work.count(),0);
      topics[1].runtime_activity={running:true,active_turn:false,running_workers:0,active_collaborations:1,pending_receipts:0,queued_messages:0};
      await reconnect();
      await work.waitFor();
      const playing=await work.elementHandle();
      const frame=()=>work.evaluate(c=>c.toDataURL());
      const first=await frame();
      await shot("work");
      await page.waitForFunction(src=>document.querySelector(".pai-motion canvas").toDataURL()!==src,first);
      workers.push(worker("other","running",main.id));
      await reconnect();
      await tap(tab(0));await selected(main.id);
      await shot("across");
      workers[0].status="canceled";
      await reconnect();
      await loc(".session-runtime").filter({hasText:"1 台设备在工作"}).waitFor();
      assert(await playing.evaluate(el=>el.isConnected));
      await shot("remaining");
      const collaboration=topics[1].runtime_activity;
      delete topics[1].runtime_activity;
      workers.at(-1).status="succeeded";
      await reconnect();
      await work.waitFor({state:"detached"});
      await photo.evaluate(img=>img.decode());
      assert.equal(await photo.getAttribute("src"),original);
      await shot("restored");
      workers[0].status="running";
      topics[1].runtime_activity=collaboration;
      await page.reload();
      await dismissSetup();
      await work.waitFor();
      await shot("reload");
      await page.emulateMedia({reducedMotion:"reduce"});
      await work.waitFor({state:"detached"});
      await photo.waitFor();
      assert.deepEqual(unexpected,[]);
      console.log("PASS custom motion",name);
      return;
    }
    await shot("initial");
    if(width===960 || (app && width===1360)){
      const photo=loc('.pai-motion [data-avatar-mode="photo"] img');
      const original=await photo.getAttribute("src");
      const motion=loc(".pai-motion [data-motion]");
      const expectClip=async clip=>{
        await loc('.pai-motion [data-motion="'+clip+'"]').waitFor();
        await shot(clip);
      };
      await page.emulateMedia({reducedMotion:"no-preference"});
      if(!app) {
        await page.clock.install();
        await page.emulateMedia({reducedMotion:"reduce"});
        await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
        await page.emulateMedia({reducedMotion:"no-preference"});
        await page.waitForTimeout(150);
        await page.clock.fastForward(60010);
        await expectClip("nap");
      }
      const runtime={running:true,active_turn:true,running_workers:0,active_collaborations:0,pending_receipts:0,queued_messages:0};
      topics[0].runtime_activity=runtime;
      await reconnect();
      await expectClip("ponder");
      const playing=await motion.elementHandle();
      await tap(tab(1));
      await selected("row0");
      assert(await playing.evaluate(el=>el.isConnected));
      topics[2].runtime_activity={...runtime,active_turn:false,active_collaborations:1};
      await reconnect();
      await expectClip("work");
      await page.emulateMedia({reducedMotion:"reduce"});
      await motion.waitFor({state:"detached"});
      await page.emulateMedia({reducedMotion:"no-preference"});
      await motion.waitFor();
      delete topics[0].runtime_activity;
      delete topics[2].runtime_activity;
      await reconnect();
      await motion.waitFor({state:"detached"});
      await photo.evaluate(img=>img.decode());
      assert.equal(await photo.getAttribute("src"),original);
      await shot("restored");
      await page.emulateMedia({reducedMotion:"reduce"});
      await tap(tab(0));await selected(main.id);
    }
    assert.equal(await opened.count(),visible);
    assert.equal(await tabs.count(),!count?0:visible+1);
    if(!count)assert.equal(await loc(".session-tabs").count(),0);
    if(mobile && count){
      await tap(tab(1));await selected("row0");
      const list=loc(".chat-scroll"), more=button(loc(".compact-chat-heading"),t("展开 派派详情","Expand Pai Details"));
      await list.locator("li").last().waitFor();
      await list.evaluate(el=>el.scrollTop=Math.round((el.scrollHeight-el.clientHeight)/2));
      assert(await list.evaluate(el=>el.scrollTop>0));
      await shot("list-scroll");
      await more.tap();
      const details=loc(".phone-pai");
      await button(details,t("信息","Info")).waitFor();
      await details.locator(".member-profile-heading").waitFor();
      await shot("details");
      await button(details,t("返回","Back")).tap();
      await selected("row0");
      await loc(".topic-tabs .active .session-tab-select").waitFor();
      assert(await list.evaluate(el=>el.scrollTop>0));
      await shot("returned");
      assert.equal(await more.locator(".lucide-ellipsis").count(),1);
      const strip=await loc(".session-tabs").boundingBox(), edge=await loc(".chat-top-edge").boundingBox();
      assert(edge.y+edge.height>=strip.y+strip.height+4);
      await tap(tab(0));await selected(main.id);
    }
    if(mobile && count<=1){
      await button(loc(".compact-chat-heading"),t("展开 派派详情","Expand Pai Details")).tap();
      const details=loc(".phone-pai");
      await button(details,t("话题","Topics")).tap();
      const filters=details.locator(".topic-filters");
      await details.locator(count?".all-session-row":".sessions-empty:not([role])").first().waitFor();
      const checkFilters=async archived=>{
        const items=await filters.locator("button").evaluateAll(nodes=>nodes.map(node=>{
          const {width,height,left,right}=node.getBoundingClientRect();
          const {fontWeight,backgroundColor}=getComputedStyle(node);
          return {width,height,left,right,fontWeight:Number(fontWeight),backgroundColor,pressed:node.getAttribute("aria-pressed")};
        }));
        assert(items.every((r,i)=>r.width>=44 && r.height>=44 && (!i || r.left>=items[i-1].right)));
        assert.equal(items[archived].pressed,"true");
        assert.equal(items[archived].backgroundColor,"rgba(0, 0, 0, 0)");
        assert(items[archived].fontWeight>items[1-archived].fontWeight);
      };
      await checkFilters(0);
      await shot("topics-active");
      if(!count){
        let releaseFailure;
        const blocked=new Promise(resolve=>{releaseFailure=resolve;});
        await page.route(/\/topics\?.*status=archived/,async route=>{
          await blocked;
          await route.fulfill({status:403,json:{}});
        },{times:1});
        await button(filters,t("已归档","Archived")).tap();
        await details.getByRole("status").waitFor();
        await shot("topics-loading");
        releaseFailure();
        await details.getByRole("alert").waitFor();
        await shot("topics-failed");
        await button(filters,t("进行中","Active")).tap();
        await details.getByText(t("暂无进行中的话题","No active topics")).waitFor();
      }
      await button(filters,t("已归档","Archived")).tap();
      await details.getByText(t("暂无已归档话题","No archived topics")).waitFor();
      await checkFilters(1);
      await shot("topics-archived-empty");
      await button(details,t("返回","Back")).tap();
    }
    if(count===4){
      const point=await track.evaluate(el=>{
        const first=el.querySelector(".session-tab");
        el.scrollLeft=first.offsetWidth-26;
        const box=el.getBoundingClientRect();
        return {x:box.left+13,y:box.top+box.height/2,left:first.getBoundingClientRect().right-box.left};
      });
      assert(Math.abs(point.left-26)<1);
      assert.equal(await loc(".session-tab-close").count(),0);
      await shot("edge");
      await page.mouse.click(point.x,point.y);
      await selected("row0");
      assert.equal(await opened.count(),4);
      await tap(tab(0));await selected(main.id);
      await track.evaluate(el=>el.scrollLeft=0);
    }
    if(count<=4){
      if(count){await tap(tab(1));await selected("row0");await tap(tab(0));await selected(main.id)}
      assert.deepEqual(unexpected,[]);
      return console.log("PASS",name,count);
    }
    const initial=[t("主会话","Main"),...topics.slice(0,4).map(s=>s.title)];
    assert.deepEqual(await titles.allTextContents(),initial);
    let fixed=(await mainTab.boundingBox()).x;
    const widths=await track.locator(".session-tab").evaluateAll(items=>items.map(el=>el.offsetWidth));
    assert(widths.every(w=>w>0 && w<=200));
    assert(await titles.nth(1).evaluate(el=>el.scrollWidth>el.clientWidth && getComputedStyle(el).textOverflow==="ellipsis"));
    assert((await tabs.nth(1).getAttribute("title") || await tab(1).getAttribute("title"))?.includes(long));
    assert.equal(await mainTab.locator(".session-tab-close").count(),0);
    if(!mobile){
      if(!await loc(".bot-panel:visible").count())await button(page,t("展开派派详情","Expand Pai Details")).click();
      await button(loc(".bot-panel"),t("话题","Topics")).click();
      await loc(".all-session-row .session-row").nth(4).click();
      await selected("row4");
      assert.equal(await opened.count(),5);
      assert(await track.evaluate(el=>el.scrollWidth>el.clientWidth));
      fixed=(await mainTab.boundingBox()).x;
      await track.hover();
      await page.mouse.wheel(0,-await track.evaluate(el=>el.scrollWidth));
      await page.waitForFunction(()=>document.querySelector(".topic-tabs").scrollLeft===0);
      await reconnect();
      assert.equal(await track.evaluate(el=>el.scrollLeft),0);
      await page.mouse.wheel(0,500);
    }else{
      const close=await opened.first().boundingBox();
      assert(close.width>=44 && close.height>=44);
      const box=await track.boundingBox();
      const client=await browser.newCDPSession(page);
      for(const [index,dx] of [0,40,90,160].entries())
        await client.send("Input.dispatchTouchEvent",{type:index?"touchMove":"touchStart",touchPoints:[{x:box.x+box.width-28-dx,y:box.y+box.height/2}]});
      await client.send("Input.dispatchTouchEvent",{type:"touchEnd",touchPoints:[]});
      await client.detach();
      assert.equal(await opened.count(),4);
    }
    await page.waitForFunction(()=>document.querySelector(".topic-tabs").scrollLeft>0);
    assert.equal((await mainTab.boundingBox()).x,fixed);
    console.log(name,{fixed,widths,scrollLeft:await track.evaluate(el=>el.scrollLeft)});
    await shot("scroll");
    if(!mobile){
      await tab(5).focus();
      await page.keyboard.press("Home");
      await selected(main.id);
      await page.keyboard.press("End");
      await selected("row4");
      assert(await tab(5).evaluate(el=>document.activeElement===el));
      await page.keyboard.press("Delete");
      await selected(main.id);
      await button(page,t("收起派派详情","Collapse Pai Details")).click();
      await tab(0).focus();
      await page.keyboard.press("ArrowRight");
      await page.keyboard.press("Enter");
    }else await tap(tab(1));
    await selected("row0");
    await close(opened.nth(1));await selected("row0");
    assert.equal(topics[1].unread_count,1);
    await openRow(1);
    await page.getByText("Second ID",{exact:true}).first().waitFor();
    await composer.fill("Topic only");
    await close(opened.last());
    await selected("row0");
    await tap(tab(0));
    await selected(main.id);
    for(let i=0;i<3;i++)await close(opened.last());
    await shot("closed");
    assert.equal(await loc(".session-tab-close").count(),0);
    assert.equal(await composer.inputValue(),"");
    await reconnect();
    assert.deepEqual(changes,[]);
    if(mobile)await loc(".mobile-list-button").tap();
    await tap(heading);
    await create.waitFor();
    assert.equal(await opened.count(),0);
    await openRow(1);await selected("row1");
    assert.equal(await composer.inputValue(),"Topic only");
    await tap(tab(0));await selected(main.id);
    assert.equal(await opened.count(),1);
    if(phoneOnly){
      assert.deepEqual(unexpected,[]);
      return console.log("PASS",name,count);
    }
    const nav=loc(".mobile-nav button");
    const notifications=nav.filter({hasText:t("通知","Notifications")});
    const bell=loc(".rail-bottom .notification-trigger");
    if(mobile){
      await loc(".mobile-list-button").tap();
      assert.deepEqual(await nav.allInnerTexts(),t(["对话","设备","通知","我的"],["Chats","Devices","Notifications","Me"]));
      assert((await loc(".sidebar-search").boundingBox()).x<(await loc(".sidebar-new-pai").boundingBox()).x);
      await notifications.tap();
      await loc(".notification-page").waitFor();
      assert.equal(await notifications.locator(".notification-dot").evaluate(el=>getComputedStyle(el).backgroundColor),green);
    }else{
      assert((await bell.boundingBox()).y<(await loc(".account-button").boundingBox()).y);
      await bell.click();
    }
    const notice=loc(".notification-item").filter({hasText:review});
    await notice.waitFor();
    assert(await notice.evaluate(el=>el.querySelector("strong").getBoundingClientRect().bottom<=el.querySelector("span").getBoundingClientRect().top));
    await shot("notifications");
    if(mobile){
      await page.setViewportSize({width:960,height:820});
      await bell.click();
      await shot("notifications-wide");
      assert.equal(await notice.count(),1);
      assert.equal(await loc(".notification-center").count(),0);
      assert(await loc(".notification-page").evaluate(el=>el.contains(document.activeElement)));
      await page.setViewportSize({width,height:820});
      await notifications.locator(".notification-dot").waitFor();
      assert.equal(await notifications.getAttribute("aria-current"),"page");
      await notice.waitFor();
      await shot("notifications-restored");
    }
    const marking=page.waitForResponse(r=>r.url().endsWith("/row2/read"));
    await tap(notice);await selected("row2");
    await marking;
    assert.equal(await opened.count(),2);
    if(mobile){
      await loc(".mobile-list-button").tap();
      await notice.waitFor();
      await notifications.locator(".notification-dot").waitFor();
      await nav.first().tap();
    }
    await rows.nth(2).locator('[data-status="attention"]').waitFor();
    const search=loc(mobile?".sidebar-search":".search-rail-button");
    await tap(search);
    const query=loc("dialog.global-search input");
    await query.waitFor();assert(await query.evaluate(el=>document.activeElement===el));
    await query.fill("4");
    const result=loc('[data-search-hit="row4"]');
    await result.waitFor();
    if(mobile){
      await loc(".search-filter-button").tap();
      await loc(".search-options .search-scopes button").nth(2).tap();
      await loc('.search-options button[type="submit"]').tap();
    }
    await shot("search");
    await tap(result);await selected("row4");
    await loc(".session-tab.active").filter({hasText:topics[4].title}).waitFor();
    assert(await track.evaluate(el=>{
      const box=el.getBoundingClientRect(),active=el.querySelector(".active").getBoundingClientRect();
      return active.left>=box.left-1 && active.right<=box.right+1;
    }));
    await shot("historic");
    if(mobile){
      await loc(".mobile-list-button").tap();
      await result.waitFor();
      assert.equal(await query.inputValue(),"4");
      assert.equal(await loc(".search-filter-button").getAttribute("data-active"),"true");
      await button(page,t("关闭搜索","Close search")).tap();
    }
    assert.deepEqual(await rows.evaluateAll(es=>es.map(e=>e.title)),initial.slice(1));
    await tap(heading);await create.waitFor();
    await composer.fill("Main only");
    await shot("main");
    await proposal.locator(".topic-edit").click();
    await editor.fill("🪴".repeat(61));assert(await save.isDisabled());
    await editor.fill("🪴".repeat(60));assert(await save.isEnabled());
    const title=t("周三评审","Wednesday review");
    await editor.fill("  "+title+"  ");await save.click();
    mode="retry";await create.click();await proposal.getByRole("alert").waitFor();
    assert.equal(writes.length,1);
    await create.evaluate(el=>{el.click();el.click()});
    await loc(".topic-context button").waitFor();
    assert.equal(writes.length,2);assert.equal(writes[1].title,title);
    assert.equal(await composer.inputValue(),"");
    assert.equal(await page.getByText("compatibility text",{exact:true}).count(),0);
    const preview=button(page,t("预览","Preview")+" plan.txt");
    await preview.click();
    await loc(".resource-preview pre").filter({hasText:"topic-only"}).waitFor();
    await shot("context");
    const viewer=loc("dialog.preview-surface:modal");
    await viewer.waitFor();
    await page.keyboard.press("Escape");
    await viewer.waitFor({state:"detached"});
    await loc(".topic-context button").click();
    await loc(".topic-created").waitFor();
    assert.equal(await composer.inputValue(),"Main only");
    assert.equal(await loc(".resource-preview").count(),0);
    await shot("accepted");
    await loc(".topic-created").click();
    await loc(".topic-context button").waitFor();
    if(!mobile){
      const details=loc(".bot-panel:visible");
      if(!await details.count())await button(page,t("展开派派详情","Expand Pai Details")).click();
      await button(details,t("话题","Topics")).click();
      const first=loc(".all-session-row").first();
      await first.hover();await shot("topics");
      await button(details,t("下一页","Next")).click();
      await loc(".history-title strong").filter({hasText:"30"}).waitFor();
      await button(details,t("上一页","Previous")).click();
      await first.locator(".topic-more").click();
      await button(page,t("编辑话题标题","Edit topic title")).click();
      await loc("dialog .title-generate").click();
      await page.waitForFunction(()=>document.querySelector("dialog[open] input")?.value==="Team review");
      assert.equal(topics[0].title,title);
      await save.click();
      await first.filter({hasText:"Team review"}).waitFor();
      await loc(".session-tab.active").filter({hasText:"Team review"}).waitFor();
      assert.equal(await loc(".resource-preview").count(),0);
      const reading=page.waitForResponse(r=>r.url().endsWith("/files/f?preview=1"));
      await preview.click();
      const response=await reading;
      const aborted=page.waitForEvent("requestfailed",request=>request===response.request());
      assert.equal(reads,2);
      await page.keyboard.press("Escape");
      await viewer.waitFor({state:"detached"});
      await first.locator(".topic-more").click();
      await button(page,t("归档话题","Archive topic")).click();
      await page.waitForFunction(id=>document.querySelector(".bot-workspace")?.dataset.sessionId===id,main.id);
      assert.equal(await loc(".resource-preview").count(),0);
      await aborted;
      assert.equal(await details.getByText("Team review",{exact:true}).count(),0);
      await button(details,t("已归档","Archived")).click();
      await first.filter({hasText:"Team review"}).locator(".history-title").click();
      await loc(".topic-archived").waitFor();
      assert.equal(await loc(".composer textarea:enabled").count(),0);
      await shot("archived");
      await loc(".topic-archived button").click();
      await composer.waitFor();
      await loc(".new-topic").click();
      await editor.fill("  Review  ");await save.click();
      await loc(".session-tab.active").filter({hasText:"Review"}).waitFor();
      await heading.click();
    } else await loc(".topic-context button").click();
    await loc(".topic-created").waitFor();
    // New proposal, decided on a different client before our conflict response.
    function next(id){
      split.proposal_id=id;split.status="pending";delete split.session_id;
      main.messages.at(-1).id=id;
      emit("message.created",id,{operation:"insert",session_id:main.id,role:"assistant"});
    }
    next("remote");mode="conflict";await create.click();
    await loc(".topic-created").waitFor();
    assert.equal(await composer.inputValue(),"Main only");
    next("keep");await button(proposal,t("留在主会话","Keep in Main")).click();
    await loc(".topic-kept").waitFor();
    assert.deepEqual(writes.at(-1),{proposal_id:"keep",decision:"decline"});
    await shot("kept");
    if(!mobile){
      next("late");mode="late";
      const received=page.waitForResponse(r=>r.url().endsWith("/topic-split"));
      await create.click();
      await loc(".topic-created").waitFor();
      await rows.filter({has:page.getByText("Review",{exact:true})}).click();
      const current=loc(".bot-workspace");
      const selected=await current.getAttribute("data-session-id");
      assert.notEqual(selected,main.id);
      assert.notEqual(selected,topics[0].id);
      release();
      await (await received).finished();
      await reconnect();
      assert.equal(await current.getAttribute("data-session-id"),selected);
      // Remote owner action, no local mutation receipt. Both lists must converge.
      const remote=topics.find(s=>s.id===selected);
      const notify=operation=>emit("session.updated",selected,{operation,bot_id:bot});
      const match=rows.filter({has:page.getByText(remote.title,{exact:true})});
      const details=loc(".bot-panel:visible");
      if(!await details.count())await button(page,t("展开派派详情","Expand Pai Details")).click();
      await button(details,t("话题","Topics")).click();
      await button(details,t("进行中","Active")).click();
      const item=details.locator(".all-session-row").filter({has:page.getByText(remote.title,{exact:true})});
      await item.waitFor();
      const tab=loc(".session-tab").filter({has:page.getByText(remote.title,{exact:true})});
      await tab.waitFor();
      remote.topic_status="archived";notify("update");
      await page.waitForFunction(id=>document.querySelector(".bot-workspace")?.dataset.sessionId===id,main.id);
      await item.waitFor({state:"hidden"});await match.waitFor({state:"hidden"});
      await tab.waitFor({state:"detached"});
      await shot("archive-fallback");
      await button(details,t("已归档","Archived")).click();await item.waitFor();
      remote.topic_status="active";notify("update");
      await item.waitFor({state:"hidden"});await match.waitFor();
      await button(details,t("进行中","Active")).click();await item.waitFor();
      assert.equal(await tab.count(),0);
      await match.click();
      topics.splice(topics.indexOf(remote),1);notify("delete");
      await page.waitForFunction(id=>document.querySelector(".bot-workspace")?.dataset.sessionId===id,main.id);
      await match.waitFor({state:"hidden"});await item.waitFor({state:"hidden"});
      await reconnect();
      assert.equal(await match.count()+await item.count(),0);
    }
    assert.deepEqual(unexpected,[]);
    console.log("PASS", name);
  } catch (error) {
    await page?.screenshot({path:join(out,name+"-failed.png"), timeout:2000}).catch(()=>{});
    throw error;
  } finally {
    await browser?.close();
    relay?.close();
    if (profile) profile.cleanup();
    server.closeAllConnections();
    server.close();
  }
}

(async()=>{
  const cases = [
    ["chrome",1180,"dark","zh",0,false,"history"],["electron",1180,"light","zh",0,false,"history"],
    ["chrome",1210,"light","zh",0,false,"transfer"],["chrome",393,"dark","zh",0,false,"transfer"],
    ["electron",1210,"dark","zh",0,false,"transfer"],
    ...["chrome","electron"].flatMap(platform=>["light","dark"].map(theme=>[platform,1280,theme,"zh",1,true])),
    ...["chrome","electron"].flatMap(platform=>[[platform,1291,"light","zh",4],[platform,1291,"dark","en",1]]),
    ["chrome",320,"dark","en",0], ["chrome",390,"light","zh",1],
    ["chrome",960,"dark","en",4], ["chrome",1360,"light","zh"], ["chrome",1360,"dark","en"],
    ["chrome",360,"light","zh"], ["chrome",360,"dark","en"],
    ["electron",1360,"light","zh"], ["electron",1040,"dark","en"],
  ];
  const selected = selectCases(phoneOnly ? cases.filter(row=>row[1]<768) : cases,
    row=>row.slice(0,4).join("-"));
  let chrome;
  try {
    for (const [platform,width,theme,lang,count,palette,stress] of selected) {
      const photo=width===1291 && count===4;
      if (platform==="chrome" || photo || palette) chrome ??= await chromium.launch({channel:"chrome",args:["--use-mock-keychain"]});
      let portrait;
      if(photo || palette){
        // Ask the bundled editor for a genuine, independent photo, including its static fallback.
        const editor=await chrome.newPage();
        await editor.goto(require("node:url").pathToFileURL(resolve(desktop,"../../packages/jelly-avatar/editor.html")).href);
        const saved=await editor.evaluate(async black=>{
          let result;
          window.Ella={postMessage:value=>{result=JSON.parse(value).avatar}};
          await window.ellaOpen(black?"jelly:1:000000:7:-3300:-1600:":"jelly:1:393878:1:-3300:-1600:","zh",true);
          document.getElementById("capture").click();
          if(black){
            const c=document.querySelector("canvas"),y=Math.ceil(c.height*.7);
            const p=c.getContext("2d").getImageData(0,y,c.width,c.height-y).data;
            let seen=0;
            for(let i=0;i<p.length;i+=4)if(p[i+3]){
              seen++;
              if(p[i]!==p[i+1] || p[i]!==p[i+2])throw Error("Non-neutral tentacle shadow");
            }
            if(!seen)throw Error("No tentacles");
          }
          document.getElementById("save").click();
          return result;
        },palette);
        await editor.close();
        assert.match(saved,palette ? /^jelly:1:000000:7:/ : /^jelly:1:393878:1:/);
        if(palette) photos["mascot:black"]=saved;
        else portrait=saved;
      }
      await check(platform,width,theme,lang,chrome,count,portrait,palette,stress);
    }
  } finally { await chrome?.close(); }
})().catch(error=>{console.error(error);process.exitCode=1;});

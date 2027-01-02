// Real Chrome and real Electron; start VITE_MODE=preview vite dev with an
// isolated loopback URL and build apps/desktop. NODE_PATH must resolve Playwright.
const { chromium, _electron } = require("playwright");
const assert = require("node:assert/strict");
const {selectCases} = require("../../shared/browser.cjs");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../../apps/desktop/test/auth-session-harness.cjs");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:38132/";
const out = process.env.SKIFF_QA_DIR;
mkdirSync(out, { recursive: true });
async function openQueue(page) {
  await page.reload();
  await page.evaluate(async()=>{
    const {api}=await import("/src/api/index.ts");
    const {fixtureHosts}=await import("/src/hostFixture.ts");
    api.hosts=fixtureHosts(JSON.parse(localStorage.getItem("skiff.preview.v2")));
  });
  if(await page.evaluate(()=>innerWidth<768))await page.locator(".sidebar-pai-main").first().click();
  await page.locator('.bot-workspace[data-session-id=qa-queue]').waitFor();
}
async function prepare(page, theme, lang) {
  page.setDefaultTimeout(15000);
  // Electron serves the renderer on its own trusted private loopback origin.
  // Navigating directly to Vite would be rejected by its navigation guard.
  if(!await page.evaluate(()=>Boolean(window.skiffDesktop)).catch(()=>false))await page.goto(url);
  await page.locator('[data-auth-state=signed-in]').waitFor();
  await page.evaluate(async ({theme,lang}) => {
    const {previewSeed}=await import("/src/api/seed.ts");
    const state=previewSeed(lang), stamp=new Date().toISOString(), zh=lang==="zh";
    state.nodes.find(n=>n.node_id==="node-mac").local=!!window.skiffDesktop;
    state.sessions=[{session_id:"qa-queue",is_main:true,bot_id:"bot-secretary",title:zh?"发布准备":"Release preparation",status:"running",active_turn_id:null,
      updated_at:stamp,last_message_at:stamp,last_message_preview:"",has_unread:false,unread_count:0,needs_you:false,
      messages:[],worker_ids:["worker-web"]}];
    state.workers=state.workers.filter(w=>w.worker_id==="worker-web").map(w=>({...w,session_id:"qa-queue",bot_id:"bot-secretary",title:zh?"准备发布资料":"Prepare release materials",detail:zh?"正在整理交付物":"Organizing deliverables"}));
    state.collaborations=[];state.tasks=[];state.schedules=[];state.notifications=[];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);
  },{theme,lang});
  await openQueue(page);
  assert.equal(await page.locator("html").getAttribute("data-theme"),theme);
}
const runningOnly=process.argv[2]==="running";
async function checkRunning(page, input, panel, capture) {
  if (runningOnly) {
    await page.locator("#message-ask .message-reply").click();
    await page.locator(".composer-quote").waitFor();
  }
  await input.fill("Draft 草稿");
  await input.evaluate(el=>el.setSelectionRange(1,4));
  const anchor=()=>page.locator(".chat-scroll").evaluate((el,reading)=>{
    const row=el.querySelector(reading?"#message-history-6":"#message-ask");
    return [el.scrollTop,el.clientHeight,row.getBoundingClientRect().top];
  },runningOnly);
  if (runningOnly) await page.locator(".chat-scroll").evaluate(el=>el.scrollTop=220);
  const initial=await anchor();
  if (runningOnly) {
    assert.equal(initial[0],220);
    assert(initial[2]>120 && initial[2]<initial[1]-100);
  }
  {
    const entry=page.locator(".chat-signal"), hub=page.locator("dialog.chat-hub");
    await entry.click();
    assert.equal(await hub.locator(".runtime-stop").count(),2);
    assert.deepEqual(await hub.locator(".runtime-stop > span").evaluateAll(rows=>rows.map(el=>getComputedStyle(el,"::after").width)),["8.5px","8.5px"]);
    await capture("running");
    await page.keyboard.press("Escape");
    await hub.waitFor({state:"detached"});
    assert.deepEqual(await input.evaluate(el=>[el.value,el.selectionStart,el.selectionEnd]),["Draft 草稿",1,4]);
    assert.deepEqual(await anchor(),initial);
    await entry.click();
    for(const kind of ["collaboration","device"]){
      const row=hub.locator("[data-kind="+kind+"]");
      await row.locator(".runtime-stop").click();
      await page.locator(".chat-stop .danger").click();
      await row.waitFor({state:"detached"});
    }
    await entry.waitFor({state:"detached"});
    await page.keyboard.press("Escape");
    await hub.waitFor({state:"detached"});
    assert.deepEqual(await anchor(),initial);
  }
  if (runningOnly) {
    await panel.locator(".queued-turn").waitFor();
    await page.locator(".composer-quote").waitFor();
    await page.evaluate(()=>{
      const key="skiff.preview.v2", state=JSON.parse(localStorage.getItem(key));
      state.workers=Array.from({length:12},(_,i)=>({...state.workers.find(w=>w.worker_id==="worker-web"),
        node_id:"desk-"+i,
        session_id:"qa-queue",worker_id:"long-"+i,status:"running",title:"Long task title for release preparation "+i}));
      localStorage.setItem(key,JSON.stringify(state));
      window.dispatchEvent(new StorageEvent("storage",{key}));
      document.documentElement.style.fontSize="22px";
    });
    await page.locator(".chat-signal").click();
    const list=page.locator(".chat-hub [role=tabpanel]");
    const last=list.locator(".runtime-stop").last();
    await last.scrollIntoViewIfNeeded();
    assert.equal(await list.evaluate(el=>el.scrollTop>0),true);
    await capture("large");
    assert.equal(await input.inputValue(),"Draft 草稿");
  }
}

async function review(page,lang,prefix) {
  for(const scene of runningOnly ? ["handoff","multi"] : ["idle","reply","handoff","multi","decision"]) {
    await page.evaluate(async ({scene,lang,runningOnly})=>{
      const {previewSeed}=await import("/src/api/seed.ts");
      const s=previewSeed(lang), zh=lang==="zh", stamp=new Date().toISOString();
      const w=s.workers.find(w=>w.worker_id==="worker-web");
      const decision=s.sessions.find(c=>c.session_id==="session-preview-decision").messages[1];
      const device=scene==="handoff"||scene==="multi",reply=scene==="reply"||device,collab=scene==="multi";
      const order={id:"review",kind:"delegate",status:"running",origin_session_id:"qa-queue",target_session_id:"receiver",
        title:zh?"复核发布说明":"Review release notes",from_bot_id:"bot-secretary",to_bot_id:"bot-orange",progress_note:"正在核对更新清单",expect_reply:true};
      const messages=[{message_id:"ask",role:"user",content:({idle:"请核对发布清单。",reply:"帮我梳理一下本周的工作重点。",handoff:"请帮我整理发布资料。",multi:"请帮我准备本周的发布。",decision:"请帮我整理工作报告。"})[scene],created_at:stamp,turn_id:reply?"turn":null}];
      if(runningOnly) {
        messages[0].reply_kind="message";
        messages.unshift(...Array.from({length:16},(_,i)=>({message_id:"history-"+i,role:"assistant",
          content:(zh?"核对清单":"Checklist")+" "+i, created_at:new Date(Date.now()-60000+i).toISOString()})));
      }
      if(scene==="idle")messages.push({message_id:"answer",role:"assistant",content:"清单已经核对完毕。",created_at:stamp});
      if(scene==="multi")messages.push({message_id:"next",role:"user",content:"再加上下一周的安排。",status:"queued",created_at:stamp});
      if(device){
        const current=scene==="handoff";
        const job={message_id:"work",role:"assistant",content:"",activity_turn_id:current?"turn":"prior",created_at:stamp,
          task_card:{id:w.worker_id,kind:"request",created_seq:1,created_at:stamp,from_kind:"pai",to_kind:"device",
            to_name:"Mac",description:w.title,status:w.status,need_callback:true}};
        if(current)messages.push(job);else messages.unshift(job);
      }
      if(collab)messages.push({message_id:"order",role:"assistant",content:"",question_card:{kind:"bot-collaboration",collaboration:order},created_at:stamp});
      if(scene==="decision"){
        Object.assign(decision.question_card.worker_decision.options[0],{
          label:"合并为一份完整的工作报告，按优先级列出本周进展、需要团队确认的风险和下周计划",
          recommended:true,description:"保留每项工作的负责人和时间安排。"
        });
        messages.push({...decision,created_at:stamp});
      }
      s.sessions=[{session_id:"qa-queue",is_main:true,bot_id:"bot-secretary",title:"本周发布准备",status:reply?"running":"idle",
        active_turn_id:reply?"turn":null,last_message_at:stamp,updated_at:stamp,needs_you:scene==="decision",messages}];
      s.collaborations=collab?[order]:[];
      Object.assign(w,{session_id:"qa-queue",bot_id:"bot-secretary",title:zh?"整理发布资料":"Prepare release materials",detail:"正在生成任务结果",agent_id:"agent-mac-codex"});
      s.workers=s.workers.filter(row=>row.status==="waiting_user"||device&&row===w);
      s.tasks=[];s.notifications=[];s.schedules=[];
      localStorage.setItem("skiff.preview.v2",JSON.stringify(s));
    },{scene,lang,runningOnly});
    await openQueue(page);
    await page.locator(".composer").waitFor();
    const wide=await page.evaluate(()=>innerWidth>=768);
    const capture=async name=>{
      if (process.env.SKIFF_QA_CASE==="all" || ["running","large"].includes(name))
        await page.screenshot({path:join(out,prefix+"-"+name+".png"),animations:"disabled"});
    };
    const stop=page.getByRole("button",{name:lang==="en"?"Stop response":"停止回复",exact:true});
    const input=page.locator(".composer textarea");
    const dots=page.locator(".stream-thinking");
    assert.equal(await page.locator('.runtime-tabs [data-kind="reply"]').count(),0);
    if(scene==="idle" || scene==="reply"){
      assert.equal(await page.locator(".session-runtime").count(),0);
      if(scene==="idle"){
        assert.equal(await page.locator(".send-button").isDisabled(),true);
        await capture("idle");
        await input.fill("@");
        const panel = page.locator(".mention-panel");
        await panel.waitFor();
        const box = await panel.boundingBox(), frame = await page.locator(".composer").boundingBox();
        assert.equal(box.width, frame.width);
        assert.equal(box.x, frame.x);
        assert.ok(box.y >= 0 && box.y + box.height <= frame.y);
        assert.equal((await panel.locator(".avatar").first().boundingBox()).width, 20);
        await capture("mention");
        await input.press("ArrowDown");
        assert.equal(await input.getAttribute("aria-activedescendant"), "mention-1");
        await input.press("ArrowUp");
        await input.press("Escape");
        await panel.waitFor({state:"hidden"});
        await input.fill("@开");
        await panel.waitFor();
        await input.press("Backspace");
        await panel.waitFor({state:"hidden"});
        await input.fill("@开");
        const option = panel.getByRole("option");
        assert.equal(await option.count(), 1);
        await capture("filter");
        if (wide) await input.press("Enter"); else await option.tap();
        await panel.waitFor({state:"hidden"});
        assert.equal(await input.inputValue(), "@开发派派 ");
        assert.equal(await input.evaluate(el=>el.selectionStart===el.value.length && document.activeElement===el), true);
        assert.equal(await page.locator(".user-message").count(),1);
        await capture("insert");
        await input.fill("问 @OrAnGe 后续");
        await input.evaluate(el=>el.setSelectionRange(9,9));
        await panel.waitFor();
        await input.press("Tab");
        assert.equal(await input.inputValue(), "问 @开发派派  后续");
        await input.fill("user@163.example.test");
        assert.equal(await panel.count(),0);
        await input.fill("请整理本周的工作重点。");
        await input.press("Enter");
        await page.locator(".stream-cursor").waitFor({state:"attached"});
        await page.waitForFunction(()=>document.querySelector("[data-live-stream=true] .markdown")?.textContent.length>=20);
        await stop.waitFor();
        await capture("stream");
        await stop.click();
        await stop.waitFor({state:"detached"});
        assert.equal(await dots.count(),0);
      }else{
        await stop.waitFor();
        assert.equal(await dots.locator("i").count(),3);
        await capture("reply");
        await input.fill("按优先级排序");
        assert.equal(await page.locator(".send-button").isEnabled(),true);
        assert.equal(await stop.count(),0);
        await page.locator(".composer-queue").waitFor();
        await capture("typing");
        await input.fill("");
        await stop.waitFor();
      }
      continue;
    }
    if(scene==="handoff"){
      await stop.waitFor();
      await page.locator(".chat-signal").waitFor();
      await page.locator("#message-work .activity-toggle").waitFor();
      assert.equal(await page.locator(".stream-thinking,[data-live-stream]").count(),0);
      continue;
    }
    if(scene==="multi"){
      await stop.waitFor();
      assert.equal(await dots.count(),1);
      assert.equal(await page.locator(".queued-turn").count(),1);
      if(wide){
        const mark=page.locator(".chat-avatar-entry .session-status-ring");
        await mark.waitFor({state:"detached"});
        await page.getByRole("button",{name:lang==="en"?"Collapse sidebar":"收起左侧栏",exact:true}).click();
        assert.equal(await mark.count(),0);await capture("folded");
        await page.getByRole("button",{name:lang==="en"?"Expand sidebar":"展开左侧栏",exact:true}).click();
        await mark.waitFor({state:"detached"});
      }
    }
    if(scene==="multi"){
      const queue=page.locator(".queue-heading");
      const panel=page.locator(".runtime-panel");
      assert.equal(await queue.count(),0);
      const check=async()=>{
        const [top,bottom]=await Promise.all([panel.boundingBox(),page.locator(".composer").boundingBox()]);
        assert.equal(top.x,bottom.x);assert.equal(top.width,bottom.width);
        assert.equal(await panel.locator(".runtime-stop").count(),0);
      };
      await check();assert.equal(await page.locator(".user-message").count(),1);
      await capture("multi");
      if (runningOnly) {
        await checkRunning(page, input, panel, capture);
        continue;
      }
      await input.fill("先通知，@开");
      const mentions = page.locator(".mention-panel");
      await mentions.waitFor();
      assert.equal(await panel.isVisible(),false);
      const [list,frame] = await Promise.all([
        mentions.boundingBox(),page.locator(".composer").boundingBox()]);
      assert.ok(list.y + list.height <= frame.y);
      await capture("queued-mention");
      await input.press("Tab");
      assert.equal(await input.inputValue(),"先通知，@开发派派 ");
      await panel.waitFor();
      assert.equal(await page.locator(".queued-turn").count(),1);
      await input.fill("");
      assert.equal(await queue.count(),0);
      assert.equal(await stop.isVisible(),true);
      await checkRunning(page, input, panel, capture);
    } else {
      const card=page.locator(".worker-decision-card");
      const choice=card.locator(".decision-option").first(), confirm=card.locator("button.primary");
      assert.equal(await confirm.isEnabled(),false);
      await choice.click();await choice.click();assert.equal(await confirm.isEnabled(),false);
      await choice.click();await capture("decision");
      await card.locator("input").fill("请按周一到周五的顺序整理。");
      await confirm.click();await card.locator(".completed").waitFor();
      assert.match(await card.innerText(),/周一到周五/);await capture("done");
    }
  }
}
async function flow(page,theme,lang,prefix) {
  const errors=[];page.on("pageerror", e=>errors.push(e.message));
  const zh=lang==="zh", t=(a,b)=>zh?a:b;
  const input=page.locator(".composer textarea");
  const bar=page.locator(".composer-bar");
  const stop=()=>page.locator(".stop-response");
  const stopReply=async()=>{await stop().click();};
  const interrupt=()=>bar.getByRole("button",{name:t("打断并发送","Interrupt"),exact:true});
  const send=()=>bar.getByRole("button",{name:t("发送消息","Send message"),exact:true});
  const queued=text=>page.locator('.queued-turn').filter({hasText:text});
  const live=page.locator("[data-live-stream=true]");
  const stopped=page.locator(".stopped-turn");
  const task=page.locator(".chat-signal");
  const snap=async name=>{
    if(process.env.SKIFF_QA_CASE==="all" || ["typing-card","failed","dialog","queued","steered"].includes(name))
      await page.screenshot({path:join(out,prefix+"-"+name+".png"),animations:"disabled"});
  };
  const inside=async(locator)=>{
    const box=await locator.boundingBox(),viewport=await page.evaluate(()=>({w:innerWidth,h:innerHeight}));
    assert.ok(box&&box.x>=-1&&box.y>=-1&&box.x+box.width<=viewport.w+1&&box.y+box.height<=viewport.h+1,JSON.stringify({box,viewport}));
  };
  const current=()=>page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.find(s=>s.session_id==="qa-queue"));
  const waitPartial=()=>page.waitForFunction(()=>{const p=document.querySelector('[data-live-stream=true] .markdown');return p&&p.textContent.length>8;});
  async function sendText(text) {await input.fill(text);await input.press("Enter");}
  await prepare(page,theme,lang);
  if(process.argv[2]==="withdraw"){
    await page.evaluate(()=>{
      const key="skiff.preview.v2", state=JSON.parse(localStorage.getItem(key)), session=state.sessions[0];
      session.active_turn_id="turn";
      const created_at=session.updated_at;
      session.messages=[{message_id:"origin",role:"user",content:"这周的更新记录已经整理好了吗？",reply_kind:"message",created_at},
        {message_id:"ask",role:"assistant",content:"需要附上测试记录吗？",reply_kind:"question",created_at},
        ...["Alpha","补充本周的更新说明","检查手机端和桌面端的排版","列出下周的安排"].map((content,i)=>({
          message_id:"queued"+i,role:"user",content,status:"queued",created_at}))];
      localStorage.setItem(key,JSON.stringify(state));
    });
    await openQueue(page);
    await page.locator("#message-origin .message-reply").click();
    await input.fill("Beta");
    const heading=page.locator(".queue-heading");
    assert.equal(await page.locator(".reply-bookmark").count(),1);
    const sizes=await bar.locator(".composer-attach,.composer-queue").evaluateAll(buttons=>buttons.map(b=>[b.offsetWidth,b.offsetHeight]));
    assert.equal(sizes.length,2);
    assert.deepEqual(sizes[0],sizes[1]);
    assert.equal(await page.locator(".queue-list").evaluate(el=>el.clientHeight===3*el.firstElementChild.offsetHeight && el.scrollHeight>el.clientHeight),true);
    await heading.click();
    assert.match(await heading.textContent(),/4/);
    assert.equal(await page.locator(".queued-turn").count(),0);
    await heading.click();
    await queued("Alpha").locator(".queue-more").click();
    await snap("queued");
    await queued("Alpha").locator(".queue-withdraw").click();
    await queued("Alpha").waitFor({state:"detached"});
    assert.equal(await input.inputValue(),"Alpha\nBeta");
    await page.locator(".quote-cancel").click();
    assert.equal(await input.inputValue(),"Alpha\nBeta");
    assert.deepEqual(errors,[]);
    console.log(prefix,"PASS");
    return;
  }
  if(process.argv[2]==="typing"){
    await page.evaluate(()=>{
      const key="skiff.preview.v2", state=JSON.parse(localStorage.getItem(key));
      state.sessions[0].messages=Array.from({length:36},(_,i)=>({message_id:"history-"+i,
        role:"assistant",content:"检查记录 "+i,created_at:new Date(Date.now()-60000+i).toISOString()}));
      localStorage.setItem(key,JSON.stringify(state));
    });
    await openQueue(page);
    await input.fill("保留草稿");
    const cdp=await page.context().newCDPSession(page);
    await cdp.send("Input.imeSetComposition",{text:"zhong",selectionStart:5,selectionEnd:5});
    await page.locator(".chat-scroll").evaluate(el=>el.scrollTop=240);
    const state=()=>input.evaluate(el=>[el.value,document.activeElement===el,el.selectionStart,el.selectionEnd,document.querySelector(".chat-scroll").scrollTop]);
    const before=await state();
    assert.deepEqual(before,["保留草稿zhong",true,9,9,240]);
    await page.evaluate(async()=>{
      const {previewSeed}=await import("/src/api/seed.ts");
      const key="skiff.preview.v2", s=JSON.parse(localStorage.getItem(key)),chat=s.sessions[0];
      const card=previewSeed("zh").sessions.find(x=>x.session_id==="session-preview-decision").messages[1];
      chat.messages.push({...card,message_id:"incoming",created_at:new Date().toISOString()});
      chat.needs_you=true;
      chat.updated_at=new Date().toISOString();
      localStorage.setItem(key,JSON.stringify(s));
      window.dispatchEvent(new StorageEvent("storage",{key}));
    });
    await page.locator("#message-incoming .worker-decision-card").waitFor({state:"attached"});
    assert.deepEqual(await state(),before);
    await cdp.send("Input.insertText",{text:"中"});
    assert.deepEqual(await state(),["保留草稿中",true,5,5,240]);
    await snap("typing-card");
    assert.deepEqual(errors,[]);
    console.log(prefix,"PASS");
    return;
  }
  if (process.argv[2]==="resend") {
    await page.evaluate(async()=>{
      const {api}=await import("/src/api/index.ts");
      if(api.mode!=="preview")throw new Error("Requires isolated preview");
      const {RemoteRequestError}=await import("/src/api/remote.ts");
      const send=api.send;
      window.attempts=[];
      api.send=async(req,delta)=>{
        window.attempts.push(req.client_message_id);
        if(window.attempts.length===1)throw new RemoteRequestError("fixture",409,undefined,"PAI_HOST_OFFLINE");
        return send(req,delta);
      };
    });
    await sendText(t("整理本周的周报，列出已完成的事项和仍需跟进的任务，按时间排序。",
      "Summarize the week’s progress, including completed work and remaining tasks in chronological order."));
    const icon=page.getByRole("button",{name:t("发送失败","Send failed"),exact:true});
    await icon.waitFor();
    await inside(icon);
    const bubble=await page.locator('[data-local-send=failed] .user-bubble').boundingBox();
    const box=await icon.locator("svg").boundingBox();
    assert.ok(box.width===18 && box.x+18<bubble.x && Math.abs(box.y+9-bubble.y-bubble.height/2)<1);
    await snap("failed");
    await icon.press("Enter");
    const dialog=page.getByRole("dialog",{name:t("发送失败","Send failed")});
    await dialog.waitFor();
    await inside(dialog);
    assert.ok((await dialog.innerText()).includes(t("设备已离线","device is offline")));
    await snap("dialog");
    await page.keyboard.press("Escape");
    await dialog.waitFor({state:"detached"});
    assert.ok(await icon.evaluate(el=>document.activeElement===el));
    assert.equal(await page.evaluate(()=>window.attempts.length),1);
    await input.fill("Draft");
    await icon.click();
    await dialog.getByRole("button",{name:t("重新发送","Resend")}).click();
    await icon.waitFor({state:"detached"});
    await page.locator(".user-message:not([data-local-send])").waitFor();
    const ids=await page.evaluate(()=>window.attempts);
    assert.equal(ids.length,2);
    assert.equal(ids[0],ids[1]);
    assert.equal(await input.inputValue(),"Draft");
    assert.equal(await page.locator(".user-message").count(),1);
    assert.deepEqual(errors,[]);
    console.log(prefix,"PASS");
    return;
  }
  if (zh || runningOnly) await review(page,lang,prefix);
  if (runningOnly) { assert.deepEqual(errors,[]); console.log(prefix,"PASS"); return; }
  await prepare(page,theme,lang);
  // Keep the scripted response in flight while the native file picker is open.
  await page.evaluate(async()=>{
    const {api}=await import("/src/api/index.ts");
    api.beforeChunk=(turn,offset)=>offset!==30 ? undefined : new Promise(resolve=>{
      const controller=new AbortController();
      void api.subscribe("",controller.signal,event=>{
        if(event?.type==="chat.stream.end" && event.payload.turn_id===turn){
          controller.abort();
          resolve();
        }
      });
    });
  });
  await task.waitFor();assert.equal(await stop().count(),0);
  const firstText=t("整理一份发布清单","Draft a release checklist");
  const cancelText=t("这条先不处理","Don't process this one");
  const nextText=t("优先检查附件","Review the attached notes first");
  await sendText(firstText);await waitPartial();
  const firstTurn=(await current()).active_turn_id;
  await input.fill(cancelText);
  assert.equal(await input.isEnabled(),true);assert.equal(await send().isEnabled(),true);assert.equal(await interrupt().count(),0);
  assert.equal(await bar.getByRole("button",{name:t("添加附件","Add attachment")}).isEnabled(),true);
  await inside(bar.locator(".composer-queue"));await inside(send());await snap("active-compose");
  await input.press("Alt+Enter");
  await queued(cancelText).waitFor();
  if (prefix.startsWith("electron")) await page.locator(".composer-attach").click();
  else await page.locator('.composer input[type=file]').setInputFiles({name:"release-notes.txt",mimeType:"text/plain",buffer:Buffer.from("Local UI audit fixture")});
  await page.locator(".composer").getByText("release-notes.txt",{exact:true}).waitFor();
  await input.fill(nextText);await bar.locator(".composer-queue").click();await queued(nextText).waitFor();
  const nextId=await queued(nextText).getAttribute("data-message-id");
  assert.equal((await current()).messages.find(m=>m.content===nextText).message_id,nextId);
  assert.equal(await page.locator(".user-message").count(),1);
  assert.equal(await input.inputValue(),"");
  assert.equal(await queued(nextText).locator(".queue-files").textContent({timeout:1500}),"1");
  await queued(nextText).scrollIntoViewIfNeeded();
  await queued(nextText).locator(".queue-more").click();
  await inside(queued(nextText));await inside(queued(nextText).getByRole("button",{name:t("引导","Steer")}));
  const actions = queued(nextText).locator(".queue-actions button");
  const minHeight = await page.evaluate(() => matchMedia("(pointer: coarse), (max-width: 767px)").matches ? 44 : 30);
  for (const button of await actions.all()) {
    const box = await button.boundingBox();
    assert.ok(box.width >= 44 && box.height >= minHeight, JSON.stringify(box));
  }
  await snap("queued");
  await queued(cancelText).locator(".queue-more").click();
  await queued(cancelText).locator(".queue-withdraw").click();
  await queued(cancelText).waitFor({state:"detached"});
  assert.equal(await input.inputValue(),cancelText);
  await input.fill("");
  await queued(nextText).locator(".queue-more").click();
  await queued(nextText).getByRole("button",{name:t("引导","Steer"),exact:true}).click();
  await stopped.first().waitFor();await waitPartial();
  const secondTurn=(await current()).active_turn_id;
  assert.notEqual(firstTurn,secondTurn);
  assert.equal((await current()).messages.find(m=>m.message_id===nextId).status,"sending");
  assert.equal((await current()).messages.some(m=>m.content===cancelText),false);
  await stopReply();await stopped.nth(1).waitFor();await stop().waitFor({state:"detached"});
  assert.equal((await current()).active_turn_id,null);
  assert.equal((await current()).status,"running");
  assert.equal(await input.inputValue(),"");assert.equal(await live.count(),0);assert.equal(await task.isVisible(),true);
  await stopped.last().scrollIntoViewIfNeeded();await inside(stopped.last());await snap("stopped");
  await sendText(t("复核方案","Review the plan"));
  await waitPartial();
  await input.fill(t("改成简报","Switch to a brief"));await send().click();
  await page.locator(".user-message").filter({hasText:t("改成简报","Switch to a brief")}).waitFor();
  await stopped.nth(2).waitFor();
  assert.equal(await page.locator(".queued-turn").count(),0);
  await snap("steered");
  await stopReply();
  await stop().waitFor({state:"detached"});
  assert.equal((await current()).active_turn_id,null);
  assert.equal((await current()).messages.some(m=>m.status==="failed"),false);
  assert.equal(await page.getByText(/发送失败|Could not send:/).count(),0);
  assert.equal(await task.isVisible(),true);assert.deepEqual(errors,[]);
  console.log(prefix,"PASS");
}
(async()=>{
  const surface=process.env.SKIFF_QA_SURFACE;
  assert(surface===undefined||["chrome","electron"].includes(surface),"Unknown SKIFF_QA_SURFACE");
  assert(!surface || process.env.SKIFF_QA_CASE!=="all","conflicting SKIFF_QA_SURFACE");
  assert(process.argv.length===2||process.argv.length===3&&["running","typing","resend","withdraw"].includes(process.argv[2]),"Unknown queue action");
  const cases=[];
  for(const theme of ["light","dark"])for(const lang of ["zh","en"]){
    if(surface!=="electron")for(const width of [1440,390])cases.push(["chrome",theme,lang,width]);
    if(surface!=="chrome")cases.push(["electron",theme,lang,(process.argv[2]&&lang==="en")?600:lang==="zh"?1440:1024]);
  }
  const selected=selectCases(cases);
  let chrome;
  try {
    for(const [platform,theme,lang,width] of selected){
      if(platform==="chrome"){
        chrome ??= await chromium.launch({channel:"chrome",executablePath:process.env.CHROME_PATH,headless:true});
        const context=await chrome.newContext({hasTouch:width < 768,viewport:{width,height:width<768?844:900},locale:lang==="zh"?"zh-CN":"en-US",colorScheme:theme,deviceScaleFactor:1,reducedMotion:"reduce"});
        try{await flow(await context.newPage(),theme,lang,`chrome-${theme}-${lang}-${width}`);}finally{await context.close();}
        continue;
      }
      const electronPath = require("../../../apps/desktop/node_modules/electron");
      const {userData,cleanup}=resolveDesktopTestUserData();
      let app;
      try{
        app=await _electron.launch({executablePath:electronPath,args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+userData],
          env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:url,SKIFF_RUNNER_BINARY:join(userData,"nonexistent-runner")},timeout:30000});
        await assertDesktopUserData(app,userData);
        // Electron uses a native picker. Only return a file in this test profile.
        const sample = join(userData,"release-notes.txt");
        writeFileSync(sample,"Local UI audit fixture");
        await app.evaluate(({dialog},file) => {
          dialog.showOpenDialog = async () => ({canceled:false,filePaths:[file]});
        },sample);
        const page=await app.firstWindow();
        await page.waitForURL(/^http:\/\/127\.0\.0\.1:/);
        await app.evaluate(({BrowserWindow},width)=>{
          const win=BrowserWindow.getAllWindows()[0];
          if (width<768) win.setMinimumSize(width,600);
          win.setSize(width,900);
        },width);
        if (width<768) await page.waitForFunction(()=>innerWidth<768);
        await page.addLocatorHandler(page.locator("dialog.host-onboarding"),dialog=>dialog.locator(".secondary").click());
        await flow(page,theme,lang,`electron-${theme}-${lang}-${width}`);
      }finally{await app?.close();cleanup();}
    }
  }finally{await chrome?.close();}
})().catch(error=>{console.error(error);process.exitCode=1;});

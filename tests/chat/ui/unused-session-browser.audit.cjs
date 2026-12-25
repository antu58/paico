// Real Chrome, disposable contexts only. Build Preview first, start vite preview,
// then NODE_PATH=<playwright modules> python3 tests/run.py ui/chat/unused-session-browser.audit.cjs.
const {openTasks}=require("../../shared/task-navigation.cjs");
const {chromium}=require("playwright");
const assert=require("node:assert/strict");
const {mkdirSync}=require("node:fs");
const {join}=require("node:path");
const url=process.env.SKIFF_QA_URL||"http://127.0.0.1:53172/";
const output=process.env.SKIFF_QA_DIR;
const chrome=process.env.CHROME_PATH;
async function verify(page,width,theme,lang){
 const t=(zh,en)=>lang==="zh"?zh:en,mobile=width<768,prefix=[width,theme,lang].join("-");
 const errors=[];page.on("pageerror",e=>errors.push(e.message));
 page.setDefaultTimeout(10000);
 await page.addInitScript(({theme,lang})=>{localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);},{theme,lang});
 await page.goto(url);await page.locator('[data-auth-state=signed-in]').waitFor();
 await page.evaluate(()=>{
   const state=JSON.parse(localStorage.getItem("skiff.preview.v2")),time=new Date().toISOString();
   state.sessions=["History","Review"].map((title,i)=>({session_id:"audit-draft-"+i,bot_id:i?"bot-orange":"bot-secretary",title,
     status:i?"idle":"running",has_unread:false,unread_count:0,needs_you:false,updated_at:time,last_message_at:time,last_message_preview:"Saved",
     messages:[{message_id:"audit-msg-"+i,role:"user",content:"Saved",created_at:time}]}));
   state.workers=[];state.tasks=[];state.collaborations=[];state.schedules=[];
   localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
 });
 await page.reload();await page.locator('[data-auth-state=signed-in]').waitFor();
 // The Operations overlay ships the same stand-alone SVG; check actual rendered pixels.
 assert.ok(await page.evaluate(async theme=>{
   const pixels=async src=>{
     const img=new Image();img.src=src;await img.decode();
     const canvas=document.createElement("canvas");canvas.width=canvas.height=64;
     canvas.getContext("2d").drawImage(img,0,0,64,64);
     return canvas.toDataURL();
   };
   const link=document.querySelector('link[data-app-favicon]');
   return matchMedia('(prefers-color-scheme: dark)').matches===(theme==="dark") &&
     link.href.endsWith(`/icon-${theme}.svg`) &&
     await pixels("favicon.svg")===await pixels(`icon-${theme}.svg`);
 },theme),"favicon must render the official system appearance");
 const loc=s=>page.locator(s),btn=(name,scope=page)=>scope.getByRole("button",{name,exact:true});
 const input=()=>loc(".composer textarea"),selected=()=>loc(".bot-workspace").getAttribute("data-session-id");
 const snapshot=()=>page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")));
 const row=(title)=>loc(`.session-row[title="${title}"]`);
 const create=()=>btn(t("新建会话","New chat"),loc(mobile?".topbar-actions":".workspace-titlebar-actions"));
 const openDrawer=async()=>{if(mobile&&!await loc(".context-sidebar:visible").count())await loc(".mobile-list-button").click();};
 const openHistory=async()=>{await openDrawer();await row("History").click();};
 const shot=async name=>{
   await page.evaluate(()=>document.fonts.ready);
   assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),"horizontal overflow");
   await page.screenshot({path:join(output,prefix+"-"+name+".png"),animations:"disabled"});
 };
 // Durable chat text is private to this tab and survives unmounting the chat view.
 const nav=loc(mobile?".mobile-nav":".rail");
 const roundTrip=async()=>{
   await openTasks(page,lang);
   await btn(t("对话","Chats"),nav).click();
   if(mobile)await openHistory();
 };
 await openHistory();await input().fill("History unsent");await roundTrip();
 assert.equal(await input().inputValue(),"History unsent");
 await create().click();const empty=await selected();assert.match(empty,/^[0-9a-f]{32}$/);
 await input().fill("   ");
 const currentTitle=loc(mobile?".session-select option:checked":".session-tab.active .session-tab-title");
 assert.equal(await currentTitle.textContent(),t("新会话","New chat"));
 await roundTrip();await create().click();const id=await selected();assert.notEqual(id,empty);
 assert.equal(await input().inputValue(),"");
 await input().fill("x");assert.equal(await currentTitle.textContent(),t("新会话","New chat"));
 await input().fill("");assert.equal(await currentTitle.textContent(),t("新会话","New chat"));
 await input().fill(t("未发送的草稿","Unsent draft"));
 await create().click();assert.equal(await selected(),id);
 assert.equal(await loc("[data-testid=composer-model-status]").count(),0);
 assert.equal((await snapshot()).sessions.length,2);
 if(!mobile){
   assert.equal(await loc(".session-tab[data-temporary=true]").count(),1);
   assert.equal(await loc(".session-tab[data-temporary=true] .session-status-ring").count(),0);
   await row("History").locator("xpath=../..").locator(".sidebar-member-row").hover();
   await row("History").locator("xpath=../..").locator(".sidebar-compose").click();
   assert.equal(await selected(),id);
 }
 assert.equal(await loc(mobile?".session-select option:checked":".session-tab[data-temporary=true] .session-tab-title").textContent(),t("新会话","New chat"));
 await shot("draft");
 const detail=btn(mobile?t("展开 派派详情","Expand Pai Details"):t("展开派派详情","Expand Pai Details"));
 await detail.click();await loc(".bot-panel").waitFor();
 await loc(".bot-panel").getByRole("button",{name:t("会话记录","Chat history"),exact:true}).click();
 const previews=loc(".bot-panel .draft-preview");
 assert.deepEqual(await previews.allTextContents(),[t("[草稿] 未发送的草稿","[Draft] Unsent draft"),t("[草稿] History unsent","[Draft] History unsent")]);
 assert.equal(await loc(".all-session-row").first().locator(".session-delete").count(),0);
 assert.equal(await loc(".bot-panel").getByText(/重置为空闲|Reset to idle/i).count(),0);
 await shot("history-local-previews");
 await (mobile?loc(".phone-pai").getByRole("button",{name:t("返回","Back"),exact:true}):btn(t("收起派派详情","Collapse Pai Details"))).click();
 await loc(".bot-panel").waitFor({state:"detached"});
 // Switch same member then another member with no history.
 await openHistory();
 assert.equal(await input().inputValue(),"History unsent");
 if(!mobile)assert.equal(await loc(".session-tab[data-temporary=true]").count(),1);
 await create().click();assert.equal(await selected(),id);assert.equal(await input().inputValue(),t("未发送的草稿","Unsent draft"));
 await openDrawer();
 const research=loc(".context-sidebar:visible .sidebar-pai-main").filter({hasText:"研究员"});
 assert.equal(await research.getAttribute("aria-expanded"),null);
 await research.click();const other=await selected();assert.notEqual(other,id);
 await input().fill("research unsent");
 await openHistory();assert.equal(await input().inputValue(),"History unsent");
 await openDrawer();const resume=row("History").locator("xpath=../..").locator(".draft-preview").filter({hasText:t("未发送的草稿","Unsent draft")});
 assert.match(await resume.textContent(),/草稿|Draft/);await shot("resume-draft");await resume.click();
 assert.equal(await selected(),id);
 assert.equal(await input().inputValue(),t("未发送的草稿","Unsent draft"));
 await openDrawer();assert.equal(await research.evaluate(el=>el.tagName),"BUTTON");await research.locator("xpath=../..").locator(".draft-preview").click();
 assert.equal(await selected(),other);assert.equal(await input().inputValue(),"research unsent");
 await btn(mobile?t("关闭会话","Close chat"):t("关闭会话 新会话","Close chat New chat")).click();
 assert.equal(await selected(),"");assert.equal(await input().count(),0);await shot("guide");
 await loc(".chat-scroll .empty .primary").click();assert.notEqual(await selected(),other);assert.equal(await input().inputValue(),"");
 // Confirm search only sees durable state.
 await openHistory();await create().click();const firstSend=await selected();
 if(mobile)await btn(t("搜索","Search"),loc(".mobile-nav")).click();
 else await btn(t("全局搜索","Global search")).click();
 await loc("dialog.global-search input[role=combobox]").fill(t("未发送的草稿","Unsent draft"));
 await page.waitForTimeout(400);
 assert.equal(await loc("dialog.global-search [data-search-hit]").count(),0);
 await page.keyboard.press("Escape");
 await input().fill(t("首轮消息226","First message 226"));await btn(t("发送消息","Send message")).click();
 await page.waitForFunction(id=>JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.some(s=>s.session_id===id&&s.messages.some(m=>m.role==="user")),firstSend);
 await page.waitForFunction(()=>!document.querySelector(".session-tab[data-temporary=true]"));
 assert.equal(await selected(),firstSend);await shot("promoted");
 await input().fill(t("第二条消息","Second message"));await btn(t("发送消息","Send message")).click();
 await page.waitForFunction(id=>JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.find(s=>s.session_id===id)?.messages.filter(m=>m.role==="user").length===2,firstSend);
 // Upload shell: picker cancel and invalid selection do not change history.
 await create().click();const upload=await selected(),count=(await snapshot()).sessions.length;
 let [chooser]=await Promise.all([page.waitForEvent("filechooser"),btn(t("添加附件","Add attachment")).click()]);
 await chooser.setFiles([]);assert.equal((await snapshot()).sessions.length,count);
 await loc('input[type=file]').setInputFiles({name:"empty.txt",mimeType:"text/plain",buffer:Buffer.alloc(0)});
 assert.equal((await snapshot()).sessions.length,count);
 await input().fill("Keep until upload");
 const png=Buffer.from(await page.evaluate(()=>document.createElement("canvas").toDataURL().split(",")[1]),"base64");
 await loc('input[type=file]').setInputFiles(["one.png","two.png"].map(name=>({name,mimeType:"image/png",buffer:png})));
 await page.waitForFunction(id=>JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.find(s=>s.session_id===id)?.draft_attachments?.length===2,upload);
 await page.waitForFunction(()=>document.querySelectorAll(".draft-attachment").length===2&&!document.querySelector(".send-button").disabled);
 await create().click();assert.equal(await selected(),upload);assert.equal(await input().inputValue(),"Keep until upload");
 await loc(".toast").waitFor({state:"detached"});
 await shot("attachments");
 await btn(t("移除附件 one.png","Remove attachment one.png")).click();await btn(t("移除附件 two.png","Remove attachment two.png")).click();
 await page.waitForFunction(id=>!JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.some(s=>s.session_id===id),upload);
 assert.equal(await selected(),upload);assert.equal(await input().inputValue(),"Keep until upload");
 await create().click();const reloadId=await selected();await input().fill("Lost only on reload");
 assert.equal((await snapshot()).sessions.some(s=>s.session_id===reloadId),false);
 await page.reload();await loc(".bot-workspace").waitFor();
 assert.notEqual(await selected(),reloadId);
 assert.equal((await snapshot()).sessions.some(s=>s.session_id===reloadId),false);
 assert.deepEqual(errors,[]);
 console.log("PASS "+prefix+" — reuse, local previews and private search, scoped text, close, promote, follow-up, attachment cancellation and reload");
}
(async()=>{
 mkdirSync(output,{recursive:true});
 const browser=await chromium.launch({channel:"chrome",executablePath:chrome,headless:true});
 try{
  for(const [width,height] of [[1440,900],[390,844]])for(const theme of ["light","dark"])for(const lang of ["zh","en"]){
   const context=await browser.newContext({viewport:{width,height},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US",reducedMotion:"reduce",serviceWorkers:"block",hasTouch:width<768});
   try{await verify(await context.newPage(),width,theme,lang);}finally{await context.close();}
  }
 }finally{await browser.close();}
})().catch(error=>{console.error(error);process.exitCode=1;});

// VITE_MODE=preview npm --prefix apps/web run dev -- --port 49381
// NODE_PATH=<playwright modules> node apps/web/test/milestone-browser.audit.cjs
const {chromium}=require("playwright");
const assert=require("node:assert/strict");
const {mkdirSync,writeFileSync}=require("node:fs");
const {join}=require("node:path");
const output=process.env.SKIFF_QA_DIR||"/tmp/skiff-milestone-web-shots";
const url=process.env.SKIFF_QA_URL||"http://127.0.0.1:49381/";
mkdirSync(output,{recursive:true});
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.CHROME_PATH||"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",headless:true});
 const results=[];
 try {
  for(const [viewport,width,height] of [["desktop",1440,900],["ipad",1024,768],["phone",390,844]])for(const theme of ["dark","light"])for(const lang of ["zh","en"]){
   const mobile=viewport==="phone", prefix=[viewport,theme,lang].join("-"),t=(zh,en)=>lang==="zh"?zh:en;
   const context=await browser.newContext({viewport:{width,height},locale:t("zh-CN","en-US"),colorScheme:theme,hasTouch:mobile,serviceWorkers:"block",reducedMotion:"reduce"});
   await context.addInitScript(({theme,lang})=>{localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);},{theme,lang});
   const page=await context.newPage();page.setDefaultTimeout(8000);const errors=[];page.on("pageerror",e=>errors.push(e.message));
   const capture=async name=>{await page.locator(".toast").waitFor({state:"hidden",timeout:4500});await page.mouse.move(1,1);await page.evaluate(()=>document.fonts.ready);assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),`${prefix} overflow`);for(const dialog of await page.locator("dialog[open]").all()){const r=await dialog.boundingBox();assert.ok(r&&r.x>=-1&&r.y>=-1&&r.x+r.width<=width+1&&r.y+r.height<=height+1,`${prefix} dialog overflow ${JSON.stringify(r)}`);}await page.screenshot({path:join(output,`${prefix}-${name}.png`),animations:"disabled"});};
   const nav=(name)=>page.locator(mobile?".mobile-nav":".rail").getByRole("button",{name,exact:true}).click();
   const profile=async name=>{await nav(t("我的","Me"));await page.locator(".profile-link").filter({hasText:name}).click();await page.locator(".context-sidebar:visible").waitFor();};
   const sidebar=page.locator(".context-sidebar");
   const closeDrawer=()=>sidebar.locator(".mobile-close").click();
   try{
    await page.goto(url);await page.locator("[data-auth-state=signed-in]").waitFor();
    if(!await page.evaluate(()=>!!localStorage.getItem("skiff.preview.v2"))){await page.locator(mobile?".topbar-actions":".workspace-titlebar-actions").getByRole("button",{name:mobile?"新建会话":t("新建会话","New chat"),exact:true}).click();await page.waitForFunction(()=>!!localStorage.getItem("skiff.preview.v2"));}
    await page.evaluate(()=>{const state=JSON.parse(localStorage.getItem("skiff.preview.v2"));state.skills=[];state.sessions=[];state.workers=[];state.schedules=[];state.bots.forEach(b=>b.skill_ids=[]);localStorage.setItem("skiff.preview.v2",JSON.stringify(state));});
    await page.reload();await page.locator("[data-auth-state=signed-in]").waitFor();
    await page.locator(".bot-workspace").waitFor();assert.equal(await page.locator(".bot-workspace").getAttribute("aria-label"),t("艾拉","Ella"));
    if(mobile)await page.locator(".mobile-list-button").click();
    const ella=sidebar.locator(".sidebar-pai-main").filter({hasText:t("艾拉","Ella")});assert.equal(await ella.locator(".sidebar-chevron").count(),0);assert.equal(await ella.locator("xpath=../..").locator(".session-list").count(),0);
    if(!mobile){const geometry=await page.evaluate(()=>({height:document.querySelector(".workspace-titlebar").getBoundingClientRect().height,sidebarTop:document.querySelector(".context-sidebar").getBoundingClientRect().top,headers:document.querySelectorAll(".context-sidebar .sidebar-head").length}));assert.deepEqual(geometry,{height:48,sidebarTop:48,headers:0});}
    await capture("chat");if(mobile)await closeDrawer();else{await page.getByRole("button",{name:t("收起左侧栏","Collapse sidebar"),exact:true}).click();assert.equal(await sidebar.count(),0);await page.getByRole("button",{name:t("展开左侧栏","Expand sidebar"),exact:true}).click();}
    if(mobile) await nav(t("我的", "Me"));
    assert.equal(await page.locator(mobile?".profile-link":".rail button").filter({hasText:t("连接器","Connectors")}).count(),0);
    const skills=t("技能","Skills");if(mobile)await profile(skills);else await nav(skills);
    assert.equal(await sidebar.locator(".add-row,.group-label").count(),0);await sidebar.getByText(t("暂无技能","No skills"),{exact:true}).waitFor();if(mobile){await capture("skills-sidebar");await closeDrawer();}
    await page.locator(".recommended-library .recommended-row").first().waitFor();assert.equal(await page.locator(".recommended-library .recommended-row").count(),6);await capture("skills");
    await page.locator(".recommended-library input[type=search]").fill("paico-design");assert.equal(await page.locator(".recommended-library .recommended-row").count(),1);await page.locator(".recommended-library .recommended-add").click();await page.locator(".detail-title-row h1").getByText(t("PaiCo设计风格","PaiCo Design Style"),{exact:true}).waitFor();
    const nodes=t("设备","Devices");await nav(nodes);if(mobile)await sidebar.waitFor();await sidebar.locator(".device-node-card").filter({hasText:t("研发 Mac","Dev Mac")}).click();await page.locator(".agent-compact-row").first().waitFor();
    assert.equal(await page.locator(".agent-compact-row .agent-icon").count(),0);
    const checks=await page.locator(".agent-compact-row:has(.quota-window)").first().evaluate(card=>{const more=card.querySelector(".agent-more").getBoundingClientRect();const rows=[...card.querySelectorAll(".quota-window")].map(row=>{const track=row.querySelector(".quota-track").getBoundingClientRect(), pct=row.querySelector(".quota-percent").getBoundingClientRect(), reset=row.querySelector(".quota-reset").getBoundingClientRect();return {gap:pct.left-track.right,bar:track.width,offset:Math.abs(reset.left-track.left),right:Math.abs(more.right-pct.right)};});return rows;});
    for(const c of checks)assert.ok(c.gap>=9&&c.gap<=13&&c.bar>60&&c.offset<=1&&c.right<=2,`${prefix} quota alignment ${JSON.stringify(c)}`);
    await capture("agents");assert.deepEqual(errors,[]);results.push({prefix,ok:true});console.log(prefix,"PASS");
   }finally{await context.close();}
  }
 }finally{await browser.close();writeFileSync(join(output,"results.json"),JSON.stringify(results,null,2));}
})().catch(e=>{console.error(e);process.exitCode=1;});

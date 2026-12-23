// Use a local preview build and real Chrome. No network fixtures or real accounts.
const assert = require("node:assert/strict");
const {mkdirSync,writeFileSync} = require("node:fs");
const {join} = require("node:path");
const {chromium} = require("playwright");

const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4287/";
assert.ok(["127.0.0.1","localhost"].includes(new URL(url).hostname));
const out = process.env.SKIFF_QA_DIR;
mkdirSync(out,{recursive:true});
const metrics = [];

async function audit(page,platform,theme,lang,width,height) {
  const t = (zh,en) => lang==="zh" ? zh : en;
  const prefix = [platform,theme,lang,width].join("-");
  const result = {prefix,headers:{},errors:[]};
  metrics.push(result);
  page.on("pageerror",e=>result.errors.push(e.message));
  page.on("console",m=>{if(m.type()==="error") result.errors.push(m.text());});
  page.setDefaultTimeout(5000);
  const loc = selector => page.locator(selector);
  const button = (scope,name) => scope.getByRole("button",{name,exact:true});
  const nav = name => button(loc(".rail"),name).click();
  const shot = async name => {
    await page.mouse.move(2,2);
    await page.screenshot({path:join(out,prefix+"-"+name+".png"),animations:"disabled"});
  };
  const selected = async selector => {
    const style = await loc(selector).evaluate(el => {
      const css = getComputedStyle(el);
      return [css.backgroundColor,css.borderWidth,css.boxShadow,
        !el.querySelector("svg") || getComputedStyle(el.querySelector("svg")).color===css.color];
    });
    assert.deepEqual(style,[theme==="light"?"rgb(223, 227, 236)":"rgb(36, 38, 48)","0px","none",true]);
  };
  const header = async name => {
    const h=loc(".workspace-page-header");
    await h.waitFor();
    const data=await h.evaluate(el=>{
      const box=el.getBoundingClientRect();
      const centers=[...el.querySelectorAll(".workspace-page-title,button")].filter(e=>e.offsetWidth).map(e=>{
        const r=e.getBoundingClientRect();
        return r.y+r.height/2;
      });
      return {top:box.y,height:box.height,centers,merged:!!el.closest(".workspace-titlebar"),overflow:el.scrollWidth-el.clientWidth};
    });
    result.headers[name]=data;
    assert.equal(data.top,platform==="chrome" ? 0 : 43); // 42px window bar + 1px content border
    assert.equal(data.height,42);
    assert.ok(data.centers.length && data.centers.every(y=>y===data.top+21),JSON.stringify(data));
    assert.equal(data.merged,false);
    assert.equal(data.overflow,0);
    assert.equal(await loc(".workspace-titlebar").count(),Number(platform!=="chrome"));
  };
  if(platform!=="electron"){
    await page.addInitScript(({theme,lang,platform})=>{
      localStorage.setItem("skiff.language",lang);
      localStorage.setItem("skiff.theme",theme);
      if(platform==="windows") window.skiffDesktop={
        isDesktop:true,hostname:"Fixture",
        windowChrome:{platform:"win32",immersive:true,controlsSide:"right",titleBarHeight:42,insetLeft:0,insetRight:0,customWindowControls:true},
        serverSettings:async()=>({baseUrl:location.origin,clientId:"layout",proxyMode:"direct",proxyUrl:""}),
        runnerStatus:async()=>({running:false,configured:false}),setTitleBarTheme:async()=>{},isWindowMaximized:async()=>false,
      };
    },{theme,lang,platform});
    await page.goto(url);
  }
  await loc(".rail").waitFor();
  await page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
  await page.evaluate(lang=>{
    const state=JSON.parse(localStorage.getItem("skiff.preview.v2"));
    const t=(zh,en)=>lang==="zh"?zh:en;
    if(lang==="en"){
      Object.assign(state.groups[0],{name:"Release group",description:"Coordinate releases",context_note:"Release notes and shared archives."});
      state.projects[0].description="Web, PWA and Electron clients for PaiCo.";
      state.projects[1].description="Cloud services and application backend.";
    }
    const notes=state.projects.find(p=>p.project_id==="project-notes");
    notes.description=t("日常文档与研究资料。","Personal documents and research materials.");
    notes.name=t("个人知识库与跨端文档检索体验优化及多语言内容质量跟踪项目","Personal knowledge library and cross-platform multilingual documentation search");
    for(const [index,[name,description]] of [
      [t("设计规范","Design system"),t("维护组件、图标与排版规范。","Maintain components, icons and typography.")],
      [t("移动端体验","Mobile experience"),t("跟进手机和平板体验。","Review phone and tablet usability.")],
      [t("发布日志","Release notes"),t("记录每个版本的重要变化。","Document updates in each release.")],
    ].entries()){
      state.projects.push({...notes,project_id:"sample-"+index,code:"P-00"+(4+index),name,description,
        created_at:"2026-12-01T09:00:00Z"});
    }
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
  },lang);
  await page.reload();
  await loc("html[data-theme="+theme+"] .rail").waitFor();
  assert.deepEqual(await page.evaluate(()=>[innerWidth,innerHeight]),[width,height]);
  await nav(t("项目","Projects"));
  await header("projects");
  result.grid=await loc(".projects-scroll").evaluate(el=>{
    const group=el.querySelector(".group-card");
    const cards=[...el.querySelectorAll(".projects-grid .project-card")];
    const first=cards[0].getBoundingClientRect();
    const next=cards.find(c=>c.getBoundingClientRect().top>first.top).getBoundingClientRect();
    const long=cards[2].querySelector("h2 button");
    return {group:group.offsetHeight,card:first.height,secondTop:next.top,secondBottom:next.bottom,
      truncated:long.scrollWidth>long.clientWidth,overflow:el.scrollWidth-el.clientWidth,
      columns:cards.filter(c=>c.getBoundingClientRect().top===first.top).length,
      heights:cards.map(c=>c.getBoundingClientRect().height),
      tasks:el.querySelectorAll(".structured-task,.project-activity-list,.project-task-history").length};
  });
  const grid=result.grid;
  assert.ok(grid.group<100 && grid.card<400 && grid.secondTop<height && grid.truncated && !grid.overflow && grid.tasks===0,JSON.stringify(grid));
  assert.equal(grid.columns,width>=1100?3:2);
  assert.equal(new Set(grid.heights).size,1);
  await shot("projects");
  const drawer=loc(".project-drawer");
  for(const kind of ["project","group"]){
    if(kind==="project"){
      await loc(".projects-grid .project-card").first().click();
      await drawer.locator(".structured-task").first().waitFor();
      assert.equal(await drawer.locator(".structured-task").count(),4);
      await shot("project-tasks");
      await button(drawer,t("资料","Details")).click();
      await drawer.locator(".project-device-row").first().waitFor();
      result.detailsBottom = await drawer.locator(".project-add-row").evaluate(el => el.getBoundingClientRect().bottom);
      assert.ok(result.detailsBottom <= height, String(result.detailsBottom));
      await shot("project-details");
    }else{
      await loc(".group-card .project-card-open").click();
      await drawer.waitFor();
      assert.equal(await drawer.locator("select").count(),0);
      await shot("group-empty");
    }
    assert.equal(await drawer.locator(".danger").count(),0);
    await drawer.locator(".project-more").click();
    const danger=loc(".project-menu .danger");
    await danger.waitFor();
    await shot(kind+"-menu");
    await danger.click();
    const modal=loc("dialog.modal[open]");
    await modal.locator("button.danger").waitFor();
    await shot(kind+"-confirm");
    await button(modal,t("取消","Cancel")).click();
    assert.ok(await drawer.locator(".project-more").evaluate(el=>el===document.activeElement));
    if(kind==="group"){
      await button(drawer,t("关联项目","Link project")).click();
      await drawer.locator("select").waitFor();
    }
    await drawer.locator(".project-drawer-meta > button:last-child").click();
  }
  await nav(t("任务","Tasks"));
  await header("tasks");
  await loc(".task-search input").focus();
  await selected(".task-filters [aria-pressed=true]");
  const border=theme==="light"?"rgb(200, 205, 214)":"rgb(57, 60, 68)";
  const verifyFocus=async selector=>{
    await page.waitForFunction(({selector,border})=>getComputedStyle(document.querySelector(selector)).borderColor===border,{selector,border});
    assert.deepEqual(await loc(selector).evaluate(el=>{
      const css=getComputedStyle(el);
      return [css.borderWidth,css.boxShadow,css.outlineStyle,el.matches(":focus-within")];
    }),["1px","none","none",true]);
  };
  await verifyFocus(".task-search");
  await shot("tasks");
  await loc(".task-schedules").click();
  await header("schedules");
  await shot("schedules");
  for(const [name,label] of [["skills",t("技能","Skills")],["devices",t("设备","Devices")]]){
    await nav(label);
    await header(name);
    await shot(name);
    if(name==="skills"){
      await loc(".context-sidebar .list-row").first().click();
      await loc(".skill-title-actions .node-more").click();
      await button(loc(".skill-menu"),t("编辑","Edit")).click();
      const input=".skill-edit-form input:focus";
      await loc(input).waitFor();
      await verifyFocus(input);
      await shot("skill-focus");
      await button(loc(".skill-edit-form"),t("取消","Cancel")).click();
    }
  }
  await loc(".account-button").click();
  await button(loc(".account-options"),t("设置","Settings")).click();
  await loc(".settings-dialog").waitFor();
  await selected(".settings-dialog .account-center-nav .selected");
  await shot("settings");
  await page.keyboard.press("Escape");
  await loc(".settings-dialog").waitFor({state:"hidden"});
  await loc(".search-rail-button").click();
  await loc(".search-input-row input").fill("飞书 release");
  await selected(".search-scopes [aria-pressed=true]");
  await shot("search");
  assert.deepEqual(result.errors,[]);
  console.log("PASS",prefix,result.grid);
}

module.exports = {audit,metrics};
if(require.main===module) (async()=>{
  const browser=await chromium.launch({channel:"chrome"});
  try{
    for(const platform of ["chrome","windows"]) for(const theme of ["light","dark"]){
      for(const [width,height,lang] of [[1440,900,"zh"],[1280,800,"en"],[960,800,"zh"]]){
        if(width===960 && platform!=="chrome") continue;
        const page=await browser.newPage({viewport:{width,height},colorScheme:theme,reducedMotion:"reduce"});
        try{await audit(page,platform,theme,lang,width,height);}
        finally{await page.close();}
      }
    }
  }finally{
    writeFileSync(join(out,"layout.json"),JSON.stringify(metrics,null,2));
    await browser.close();
  }
})().catch(error=>{console.error(error);process.exitCode=1;});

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

async function audit(page,scene,platform,width,height,lang,theme) {
  const t = (zh,en) => lang==="zh" ? zh : en;
  const prefix = [scene,platform,width,height,lang,theme].join("-");
  const checks=name=>scene==="all" || scene===name;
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
    assert.equal(data.top,platform==="chrome" ? 16 : 44);
    assert.equal(data.height,platform==="chrome" ? 62 : 56);
    assert.ok(data.centers.length && data.centers.every(y=>y===data.top+data.height/2),JSON.stringify(data));
    assert.equal(data.merged,false);
    assert.equal(data.overflow,0);
    assert.equal(await loc(".workspace-titlebar").count(),Number(platform!=="chrome"));
  };
  await page.addInitScript(({theme,lang,platform})=>{
    localStorage.setItem("skiff.language",lang);
    localStorage.setItem("skiff.theme",theme);
    if(platform==="windows") window.skiffDesktop={
      isDesktop:true,hostname:"Fixture",
      windowChrome:{platform:"win32",immersive:true,controlsSide:"right",titleBarHeight:44,insetLeft:0,insetRight:0,customWindowControls:true},
      serverSettings:async()=>({baseUrl:location.origin,clientId:"layout",proxyMode:"direct",proxyUrl:""}),
      runnerStatus:async()=>({running:false,configured:false}),setTitleBarTheme:async()=>{},isWindowMaximized:async()=>false,
    };
  },{theme,lang,platform});
  await page.goto(url);
  await loc(".rail").waitFor();
  if(checks("tasks")){
    await page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
    await page.evaluate(lang=>{
      const state=JSON.parse(localStorage.getItem("skiff.preview.v2"));
      const t=(zh,en)=>lang==="zh"?zh:en;
      state.tasks[0].title=t("个人知识库与跨端文档检索体验优化及多语言内容质量跟踪","Personal knowledge library and cross-platform multilingual documentation search");
      localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    },lang);
    await page.reload();
  }
  await loc("html[data-theme="+theme+"] .rail").waitFor();
  assert.deepEqual(await page.evaluate(()=>[innerWidth,innerHeight]),[width,height]);
  const border=theme==="light"?"rgb(200, 205, 214)":"rgb(57, 60, 68)";
  const verifyFocus=async selector=>{
    await page.waitForFunction(({selector,border})=>getComputedStyle(document.querySelector(selector)).borderColor===border,{selector,border});
    assert.deepEqual(await loc(selector).evaluate(el=>{
      const css=getComputedStyle(el);
      return [css.borderWidth,css.boxShadow,css.outlineStyle,el.matches(":focus-within")];
    }),["1px","none","none",true]);
  };
  if(checks("tasks")){
    await nav(t("任务","Tasks"));
    await header("tasks");
    await loc(".task-search input").focus();
    assert.equal(await loc(".task-filter-menu select").inputValue(),"active");
    await verifyFocus(".task-search");
    await shot("tasks");
    await loc(".task-schedules").click();
    await header("schedules");
    await shot("schedules");
  }
  for(const [name,label] of [["skills",t("技能","Skills")],["devices",t("设备","Devices")]]){
    if(!checks(name)) continue;
    await nav(label);
    if(name==="devices") await loc(".context-sidebar .device-node-card").filter({hasText:/Mac/}).first().click();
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
  if(checks("settings")){
    await loc(".account-button").click();
    await button(loc(".account-options"),t("设置","Settings")).click();
    await loc(".settings-dialog").waitFor();
    assert.equal(await loc(".settings-dialog .account-center-nav").count(),0);
    await shot("settings");
    await page.keyboard.press("Escape");
    await loc(".settings-dialog").waitFor({state:"hidden"});
  }
  if(checks("search")){
    await loc(".search-rail-button").click();
    await loc(".search-input-row input").fill("飞书 release");
    await selected(".search-scopes [aria-pressed=true]");
    await shot("search");
  }
  assert.deepEqual(result.errors,[]);
  console.log("PASS",prefix);
}

(async()=>{
  const {selectMatrix}=require("../../shared/browser.cjs");
  const scenes=process.env.SKIFF_QA_CASE==="all"?["all"]:["tasks","skills","devices","settings","search"];
  const sizes=[["chrome",1440,900,"zh"],["chrome",1280,800,"en"],["chrome",960,800,"zh"],
    ["windows",1440,900,"zh"],["windows",1280,800,"en"]];
  const cases=selectMatrix(scenes,sizes,["light","dark"]);
  const browser=await chromium.launch({channel:"chrome"});
  try{
    for(const row of cases){
      const [,,width,height,,colorScheme]=row;
      const page=await browser.newPage({viewport:{width,height},colorScheme,reducedMotion:"reduce"});
      try{await audit(page,...row);}
      finally{await page.close();}
    }
  }finally{
    writeFileSync(join(out,"layout.json"),JSON.stringify(metrics,null,2));
    await browser.close();
  }
})().catch(error=>{console.error(error);process.exitCode=1;});

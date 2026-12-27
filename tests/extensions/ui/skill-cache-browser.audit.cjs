// Run against a locally served build:preview with NODE_PATH resolving Playwright.
// No production login, network requests, or native user data are used.
const {chromium}=require("playwright");
const assert=require("node:assert/strict");
const {join}=require("node:path");
const {mkdirSync}=require("node:fs");
const origin=new URL(process.env.SKIFF_QA_URL || "http://127.0.0.1:4199/");
assert.equal(origin.hostname,"127.0.0.1");
const out=process.env.SKIFF_QA_DIR;
assert.ok(out,"Set an isolated screenshot directory");mkdirSync(out,{recursive:true});

async function main(){
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases = selectMatrix(["dark","light"], ["zh","en"], ["wide","narrow"], ["web","desktop"]);
  const browser=await chromium.launch({channel:"chrome",headless:true,executablePath:process.env.CHROME_PATH});
  try{
    for (const [theme,lang,screen,surface] of cases) {
      const desktop = surface==="desktop", narrow = screen==="narrow";
      const t=(zh,en)=>lang==="zh"?zh:en;
      const context=await browser.newContext({viewport:narrow?{width:390,height:844}:{width:1152,height:810},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US",reducedMotion:"reduce"});
      try{
        await context.route("**/*",route=>new URL(route.request().url()).origin===origin.origin?route.continue():route.abort());
        await context.addInitScript(({theme,lang,desktop})=>{
          localStorage.setItem("skiff.language",lang);localStorage.setItem("skiff.theme",theme);
          if(desktop){
            let bytes=24*1024,versions=2;
            const stats=()=>({bytes,versions,protectedVersions:1,skippedVersions:0,skippedNodes:0});
            window.skiffDesktop={isDesktop:true,appVersion:"0.1.0",hostname:"MacBook Pro",serverSettings:async()=>({baseUrl:"http://127.0.0.1",clientId:"fixture",proxyMode:"system",proxyUrl:""}),runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac"}),readAvatarCache:async()=>null,writeAvatarCache:async()=>true,setTitleBarTheme:async()=>{},powerSettings:async()=>({preventSleep:true}),setPreventSleep:async value=>({preventSleep:value}),onPowerSettingsChanged:()=>()=>{},receiveDir:async()=>"/Users/demo/Downloads",skillCacheStats:async()=>stats(),clearSkillCache:async()=>{bytes=12*1024;versions=1;return {...stats(),releasedBytes:12*1024,clearedVersions:1};}};
          }
        },{theme,lang,desktop});
        const page=await context.newPage();page.setDefaultTimeout(10000);
        await page.goto(origin.href);await page.locator('[data-auth-state="signed-in"]').waitFor();
        await page.keyboard.press("Control+,");
        const dialog=page.locator(".settings-dialog");await dialog.waitFor();
        await dialog.getByRole("button",{name:t("本机设备","Local Device"),exact:true}).click();
        const panel=dialog.locator(".skill-cache-setting");
        await panel.getByText(t("技能缓存 · 24 KB","Skill cache · 24 KB"),{exact:true}).waitFor();
        const name=`${desktop?"desktop":"preview"}-${theme}-${lang}-${narrow?"narrow":"wide"}`;
        const geometry=async()=>{
          const boxes=await dialog.evaluate(el=>{
            const d=el.getBoundingClientRect(),p=el.querySelector(".skill-cache-setting"),r=p.getBoundingClientRect(),b=p.querySelector("button").getBoundingClientRect();
            return {d:{left:d.left,right:d.right,top:d.top,bottom:d.bottom},r:{left:r.left,right:r.right,top:r.top,bottom:r.bottom},b:{left:b.left,right:b.right,top:b.top,bottom:b.bottom},width:innerWidth,height:innerHeight,scroll:p.scrollWidth,client:p.clientWidth};
          });
          assert.ok(boxes.d.left>=0&&boxes.d.right<=boxes.width&&boxes.d.top>=0&&boxes.d.bottom<=boxes.height,`${name} dialog outside viewport`);
          assert.ok(boxes.r.left>=boxes.d.left&&boxes.r.right<=boxes.d.right&&boxes.b.left>=boxes.r.left&&boxes.b.right<=boxes.r.right&&boxes.scroll<=boxes.client+1,`${name} panel overflow`);
        };
        await geometry();
        if(!desktop)await page.screenshot({path:join(out,name+".png"),animations:"disabled"});
        await panel.getByRole("button",{name:t("清理缓存","Clear cache"),exact:true}).click();
        const toast=page.locator(".toast [role=status]");
        await toast.getByText(desktop?t("已清理 12 KB 技能缓存","Cleared 12 KB of skill cache"):t("已清理 24 KB 技能缓存","Cleared 24 KB of skill cache"),{exact:true}).waitFor();
        if(desktop)await toast.getByText(t("已保留 1 项正在使用的缓存","Kept 1 item in use"),{exact:true}).waitFor();
        await panel.getByText(desktop?t("技能缓存 · 12 KB","Skill cache · 12 KB"):t("技能缓存 · 0 B","Skill cache · 0 B"),{exact:true}).waitFor();
        await geometry();
        if(desktop||theme==="light"&&lang==="en"&&narrow)await page.screenshot({path:join(out,name+(desktop?"":"-cleared")+".png"),animations:"disabled"});
        console.log(name,"OK");
      }finally{await context.close();}
    }
  }finally{await browser.close();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});

// VITE_MODE=preview npm --prefix apps/web run dev -- --port 4288
// Run with NODE_PATH resolving Playwright; real Chrome uses isolated temporary contexts.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR || "/tmp/skiff-cloud-agents-web";
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4288/";
const executablePath = process.env.CHROME_PATH || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const groups = ["Gemini Models", "Claude and GPT models"];
const near = (a,b) => Math.abs(a-b) <= 1;

async function run() {
  mkdirSync(out,{recursive:true});
  const browser=await chromium.launch({executablePath,headless:true});
  const results=[];
  const cases=[
    ...["light","dark"].flatMap(theme=>["zh","en"].map(lang=>({surface:"web",width:1440,height:1000,theme,lang}))),
    {surface:"web",width:390,height:896,theme:"light",lang:"en"},
    {surface:"desktop",width:1440,height:1000,theme:"dark",lang:"zh"},
  ];
  try {
    for(const {surface,width,height,theme,lang} of cases){
      const mobile=width===390,desktop=surface==="desktop",name=`${surface}-${width}-${theme}-${lang}`;
      const context=await browser.newContext({viewport:{width,height},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US",hasTouch:mobile,reducedMotion:"reduce"});
      try{
        await context.addInitScript(({theme,lang,desktop})=>{
          localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);
          if(desktop)window.skiffDesktop={isDesktop:true,hostname:"MacBook Pro",appVersion:"0.1.0",
            windowChrome:{platform:"darwin",immersive:true,titleBarHeight:42,controlsSide:"left",insetLeft:75,insetRight:0},
            runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac",os_version:"macOS 15.4"}),
            serverSettings:async()=>({baseUrl:"http://127.0.0.1:4288",clientId:"fixture",proxyMode:"system",proxyUrl:""}),
            readAvatarCache:async()=>null,writeAvatarCache:async()=>true,setTitleBarTheme:async()=>{}};
        },{theme,lang,desktop});
        const page=await context.newPage();page.setDefaultTimeout(10000);
        const errors=[];page.on("pageerror",error=>errors.push(error.message));
        const t=(zh,en)=>lang==="zh"?zh:en;
        const screenshot=suffix=>page.screenshot({path:join(out,`${name}-${suffix}.png`),animations:"disabled"});
        await page.goto(url);
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        await page.locator(mobile?".mobile-nav":".rail").getByRole("button",{name:t("设备","Devices"),exact:true}).click();
        await page.locator(".context-sidebar:visible .device-node-card").filter({hasText:t("云电脑","Cloud Computer")}).click();
        const legend=page.locator(".storage-legend");
        await legend.waitFor();
        const labels=await legend.locator("span").allTextContents();
        assert.deepEqual(labels.map(label=>label.split(" ")[0]),lang==="zh"?["派派","任务","闲置","共"]:["Pais","Tasks","Free","Total"]);
        await screenshot("storage");
        const cards=page.locator(".agent-compact-row");
        const builtin=cards.filter({has:page.locator(".agent-name",{hasText:new RegExp(`^${t("默认","Default")}$`)})});
        const agy=cards.filter({has:page.locator(".agent-name",{hasText:/^Agy$/})});
        await agy.scrollIntoViewIfNeeded();
        assert.deepEqual(await cards.locator(".agent-name").allTextContents(),[t("默认","Default"),"Agy"]);
        assert.equal(await page.locator(".node-add-agent").count(),0);
        assert.equal(await builtin.locator(".agent-default-pill").textContent(),t("默认执行","Default"));
        assert.equal(await agy.locator(".agent-model-line").textContent(),t("agy/standard · 中","agy/standard · Medium"));
        assert.deepEqual(await agy.locator(".quota-group-title").allTextContents(),groups);
        assert.equal(await agy.locator(".quota-scope-label").textContent(),t("共享额度","Shared quota"));
        assert.deepEqual(await agy.locator(".quota-window-label").allTextContents(),["7d","5h","7d","5h"]);
        assert.deepEqual(await agy.locator(".quota-percent").allTextContents(),["89%","96%","100%","100%"]);
        const metrics=await agy.evaluate(el=>{
          const bounds=e=>{const r=e.getBoundingClientRect();return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,width:r.width,height:r.height};};
          const text=e=>({...bounds(e),text:e.textContent,scroll:e.scrollWidth,client:e.clientWidth,whiteSpace:getComputedStyle(e).whiteSpace});
          return {more:bounds(el.querySelector(".agent-more")),titles:[...el.querySelectorAll(".quota-group-title")].map(text),scope:text(el.querySelector(".quota-scope-label")),
            rows:[...el.querySelectorAll(".quota-window")].map(r=>({row:bounds(r),label:text(r.querySelector(".quota-window-label")),track:bounds(r.querySelector(".quota-track")),percent:text(r.querySelector(".quota-percent"))}))};
        });
        for(const title of [...metrics.titles,metrics.scope])assert.ok(title.scroll<=title.client&&title.whiteSpace==="nowrap",JSON.stringify(title));
        for(const r of metrics.rows){
          assert.ok(near(r.percent.right,metrics.more.right)&&near(r.percent.width,40),JSON.stringify(r));
          assert.ok(near(r.label.width,32)&&near(r.track.left,r.label.right+10)&&near(r.track.right,r.percent.left-10)&&near(r.track.width,r.row.width-92),JSON.stringify(r));
        }
        assert.ok(near(metrics.scope.right,metrics.more.right));
        await screenshot("cards");

        const bubble=page.getByRole("tooltip");
        if(mobile)await agy.locator(".quota-window").first().tap();
        else await agy.locator(".quota-group-title").first().hover();
        await bubble.waitFor();
        assert.equal(await bubble.locator(".quota-tooltip-scope").textContent(),t("共享额度","Shared quota"));
        assert.deepEqual(await bubble.locator(".quota-tooltip-title").allTextContents(),groups);
        const descriptions=await bubble.locator(".quota-tooltip-group > div:not(.quota-tooltip-title)").allTextContents();
        assert.deepEqual(descriptions.map(s=>s.split(" · ")[0]),lang==="zh"?["7天剩余 89%","5小时剩余 96%","7天剩余 100%","5小时剩余 100%"]:["7-day window: 89% remaining","5-hour window: 96% remaining","7-day window: 100% remaining","5-hour window: 100% remaining"]);
        const inside=async el=>{
          const r=await el.boundingBox();
          assert.ok(r.x>=0&&r.y>=0&&r.x+r.width<=width+1&&r.y+r.height<=height+1,JSON.stringify(r));
        };
        await inside(bubble);
        if(!mobile&&!desktop&&(lang==="zh"&&theme==="light"||lang==="en"&&theme==="dark"))await screenshot("tooltip");
        await page.keyboard.press("Escape");await page.mouse.move(2,2);await bubble.waitFor({state:"hidden"});

        const menu=page.locator(".agent-menu");
        await agy.locator(".agent-more").click();await menu.waitFor();
        assert.deepEqual(await menu.locator("button").allTextContents(),[t("模型设置","Model"),t("设为默认","Set as default")]);
        await inside(menu);
        if(!mobile&&!desktop)await screenshot("menu");
        await menu.getByRole("button",{name:t("模型设置","Model"),exact:true}).click();
        const dialog=page.locator("dialog.agent-model-modal");await dialog.waitFor();
        const model=dialog.getByLabel(t("模型","Model"),{exact:true}),thinking=dialog.getByLabel(t("思考","Thinking"),{exact:true});
        assert.deepEqual(await model.locator("option").evaluateAll(options=>options.map(o=>o.value)),["agy/standard","agy/fast"]);
        assert.deepEqual(await thinking.locator("option").evaluateAll(options=>options.map(o=>o.value)),["low","medium","high","xhigh"]);
        assert.equal(await model.inputValue(),"agy/standard");
        assert.equal(await thinking.inputValue(),"medium");
        await inside(dialog);
        if(!mobile&&!desktop)await screenshot("model");
        await thinking.selectOption("high");
        await dialog.getByRole("button",{name:t("保存","Save"),exact:true}).click();await dialog.waitFor({state:"hidden"});
        await agy.locator(".agent-model-line").filter({hasText:t("agy/standard · 高","agy/standard · High")}).waitFor();
        await agy.locator(".agent-more").click();await menu.waitFor();
        await menu.getByRole("button",{name:t("设为默认","Set as default"),exact:true}).click();
        await agy.locator(".agent-default-pill").waitFor();
        assert.equal(await builtin.locator(".agent-default-pill").count(),0);
        await builtin.locator(".agent-more").click();await menu.waitFor();
        await menu.getByRole("button",{name:t("设为默认","Set as default"),exact:true}).click();
        await builtin.locator(".agent-default-pill").waitFor();
        assert.equal(await agy.locator(".agent-default-pill").count(),0);
        assert.deepEqual(errors,[]);
        results.push({name,metrics,descriptions});console.log("PASS "+name);
      }finally{await context.close();}
    }
    writeFileSync(join(out,"pixel-assertions.json"),JSON.stringify(results,null,2));
  }finally{await browser.close();}
}
run().catch(error=>{console.error(error);process.exitCode=1;});

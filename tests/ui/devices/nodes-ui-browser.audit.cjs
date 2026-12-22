// Run against a VITE_MODE=preview Vite dev server with NODE_PATH resolving Playwright.
// Real Chrome uses temporary profiles; the optional desktop bridge is in-memory.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4199/";
const executablePath = process.env.CHROME_PATH;
mkdirSync(out, {recursive:true});

async function run() {
  const browser = await chromium.launch({channel:"chrome",executablePath,headless:true});
  const results = [];
  try {
    for(const desktop of [false,true]) for(const theme of ["light","dark"]) for(const lang of ["zh","en"]) for(const width of [1440,1024,390]) {
      const mobile=width===390, height=mobile?844:1000, t=(zh,en)=>lang==="zh"?zh:en;
      const context=await browser.newContext({viewport:{width,height},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US",hasTouch:mobile,reducedMotion:"reduce"});
      await context.addInitScript(({theme,lang,desktop})=>{
        localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);
        if(desktop) window.skiffDesktop={isDesktop:true,hostname:"MacBook Pro",appVersion:"0.1.0",
          windowChrome:{platform:"darwin",immersive:true,titleBarHeight:42,controlsSide:"left",insetLeft:75,insetRight:0},
          runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac",os_version:"macOS 15.4",allowed_repos:["/Users/demo/Desktop","/Volumes/WorkDisk"]}),
          serverSettings:async()=>({baseUrl:"http://127.0.0.1:4199",clientId:"fixture",proxyMode:"system",proxyUrl:""}),
          readAvatarCache:async()=>null,writeAvatarCache:async()=>true,setTitleBarTheme:async()=>{}};
      },{theme,lang,desktop});
      const page=await context.newPage();
      page.setDefaultTimeout(8000);
      const errors=[];page.on("pageerror",error=>errors.push(error.message));
      const name=`${desktop?"desktop":"web"}-${theme}-${lang}-${width}`;
      const screenshot=async suffix=>page.screenshot({path:join(out,`${name}-${suffix}.png`),animations:"disabled"});
      const rail=page.locator(".rail");
      const list=()=>page.locator(".context-sidebar:visible");
      const nav=async(label)=> (mobile?page.locator(".mobile-nav"):rail).getByRole("button",{name:label,exact:true}).click();
      const validateList=async()=>{
        const sidebar=list();
        const header=mobile?page.locator(".device-list-page .mobile-empty-header"):sidebar.locator(".sidebar-head.workspace-page-header");
        await header.waitFor();
        assert.equal(await header.evaluate(el=>getComputedStyle(el).borderBottomWidth),"0px");
        assert.equal(await sidebar.locator(".device-node-card .linear-pill,.device-node-card .node-metrics-line").count(),0);
        const cloud=sidebar.locator(".device-node-card").first();
        assert.match(await cloud.innerText(),/云电脑|Cloud Computer/);
        assert.equal(await cloud.locator(".status-dot").count(),0);
        const rows=await sidebar.locator(".device-row[data-status] .device-node-card").evaluateAll(elements=>elements.map(el=>{
          const box=el.getBoundingClientRect(),name=el.querySelector("strong"),dot=el.querySelector(".status-dot"),icon=el.querySelector("svg");
          const title=name.getBoundingClientRect(),end=dot.getBoundingClientRect(),start=icon.getBoundingClientRect(),css=getComputedStyle(name);
          return {text:name.textContent,whiteSpace:css.whiteSpace,overflow:css.overflow,textOverflow:css.textOverflow,scroll:name.scrollWidth,client:name.clientWidth,dotGap:box.right-end.right,center:Math.abs((title.top+title.bottom)/2-(end.top+end.bottom)/2),iconCenter:Math.abs((start.top+start.bottom)/2-(end.top+end.bottom)/2),dotWidth:end.width};
        }));
        assert.ok(rows.length>=4);
        assert.ok(rows.every(row=>!["派派引擎","Pai Engine","Safari · iPad"].includes(row.text)));
        for(const r of rows){
          assert.equal(r.whiteSpace,"nowrap");assert.equal(r.overflow,"hidden");assert.equal(r.textOverflow,"ellipsis");
          assert.ok(r.dotWidth===7&&r.dotGap>30&&r.center>10&&r.iconCenter>4,JSON.stringify(r));
        }
        return rows;
      };
      const validateQuota=async()=>{
        const cards=page.locator(".agent-compact-row");
        assert.ok(await cards.count()>=3);
        assert.equal(await cards.first().locator(".agent-quota-line").count(),0);
        assert.equal(await cards.nth(1).locator(".quota-group-title").count(),0);
        assert.deepEqual(await cards.nth(2).locator(".quota-group-title").allTextContents(),["Gemini Models","Claude and GPT models"]);
        const rows=await page.locator(".quota-window").evaluateAll(elements=>elements.map(el=>{
          const label=el.querySelector(".quota-window-label"),track=el.querySelector(".quota-track"),fill=el.querySelector(".quota-fill"),percent=el.querySelector(".quota-percent"),reset=el.querySelector(".quota-reset");
          const l=label.getBoundingClientRect(),tr=track.getBoundingClientRect(),f=fill.getBoundingClientRect(),p=percent.getBoundingClientRect(),r=reset?.getBoundingClientRect();
          return {label:label.textContent,percent:percent.textContent,labelHeight:l.height,labelLine:parseFloat(getComputedStyle(label).lineHeight),labelSpace:getComputedStyle(label).whiteSpace,trackX:tr.x,trackWidth:tr.width,trackHeight:tr.height,fillWidth:f.width,percentRight:p.right,percentSpace:getComputedStyle(percent).whiteSpace,reset:reset?.textContent,resetX:r?.x,resetY:r?.y,trackBottom:tr.bottom};
        }));
        assert.deepEqual(rows.map(r=>r.label),["5h","7d","7d","5h","7d","5h"]);
        assert.deepEqual(rows.map(r=>r.percent),["78%","46%","89%","96%","100%","100%"]);
        for(const r of rows){
          assert.equal(r.labelSpace,"nowrap");assert.ok(r.labelHeight<=r.labelLine+1);
          assert.equal(r.percentSpace,"nowrap");assert.equal(r.trackHeight,6);
          assert.ok(Math.abs(r.fillWidth-r.trackWidth*parseInt(r.percent)/100)<=1);
          if(r.reset){
            assert.ok(Math.abs(r.resetX-r.trackX)<=1&&r.resetY>=r.trackBottom,JSON.stringify(r));
            assert.match(r.reset,lang==="zh"?/后重置$/:/^Resets in /);
          }
          assert.equal(r.trackX,rows[0].trackX);assert.equal(r.percentRight,rows[0].percentRight);
        }
        return rows;
      };
      const validateBubble=async()=>{
        const row=page.locator(".quota-window").first();
        if(mobile) await row.tap();else await row.hover();
        const bubble=page.getByRole("tooltip");
        await bubble.waitFor();
        const metrics=await bubble.evaluate(el=>{
          const r=el.getBoundingClientRect();return {text:el.textContent,portal:el.parentElement===document.body,left:r.left,right:r.right,top:r.top,bottom:r.bottom,shadow:getComputedStyle(el).boxShadow,border:getComputedStyle(el).borderTopWidth};
        });
        assert.ok(metrics.portal&&metrics.left>=7&&metrics.right<=width-7&&metrics.top>=7&&metrics.bottom<=height-7&&metrics.shadow!=="none"&&metrics.border==="1px",JSON.stringify(metrics));
        assert.match(metrics.text,lang==="zh"?/^5小时剩余 78% · .*后重置7天剩余 46% · .*后重置$/:/^5-hour window: 78% remaining · Resets in .*7-day window: 46% remaining · Resets in /);
        await screenshot("bubble");
        if(mobile)await page.locator(".detail-inner h1").tap();else await page.mouse.move(2,2);
        await bubble.waitFor({state:"hidden"});
        if(!mobile){
          await page.keyboard.press("Tab");
          await row.focus();
          await bubble.waitFor();
          await page.keyboard.press("Escape");
          await bubble.waitFor({state:"hidden"});
          await page.locator(".detail-inner h1").click();
        }
        return metrics;
      };
      await page.goto(url);
      await page.locator('[data-auth-state="signed-in"]').waitFor();
      // Keep all three quota layouts under test independent of the default
      // preview workspace, including a default agent without quota data.
      await page.evaluate(async lang => {
        const {previewSeed} = await import("/src/api/seed.ts");
        const state = previewSeed(lang);
        const mac = state.nodes.find(node => node.node_id === "node-mac");
        mac.agents.unshift({agent_id:"audit-gemini",kind:"gemini",enabled:true});
        mac.default_worker_engine = "gemini";
        localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
      },lang);
      await page.reload();
      await page.locator('[data-auth-state="signed-in"]').waitFor();
      const headers=[];
      if(!mobile){
        for(const [key,label] of [["projects",t("项目","Projects")],["skills",t("技能","Skills")],["schedules",t("定时任务","Schedules")]]){
          await nav(label);
          const header=page.locator(".workspace-page-header:visible").first();
          await header.waitFor();
          const result=await header.evaluate(el=>({height:el.getBoundingClientRect().height,border:getComputedStyle(el).borderBottomWidth,font:getComputedStyle(el.querySelector(".workspace-page-title")).fontSize,weight:getComputedStyle(el.querySelector(".workspace-page-title")).fontWeight,buttons:[...el.querySelectorAll("button")].map(b=>b.getBoundingClientRect().height).filter(h=>h>0)}));
          assert.equal(result.height,42);assert.equal(result.font,key==="skills"?"15px":"17px");assert.equal(result.weight,key==="skills"?"700":"600");
          assert.equal(result.border,"0px");
          assert.ok(result.buttons.every(h=>h===(key==="skills"?28:32)));headers.push({key,...result});
        }
        await nav(t("设备","Devices"));
      }else await nav(t("设备","Devices"));
      const listRows=await validateList();
      if(mobile)await screenshot("list");
      await list().locator(".device-node-card").filter({hasText:"MacBook Pro"}).click();
      assert.equal(await page.locator(".device-runtime .device-os").textContent(),"macOS 15.4");
      const sections=await page.locator(".detail-inner .section-heading h3").evaluateAll(elements=>elements.map(el=>({text:el.textContent,y:el.getBoundingClientRect().top})));
      assert.deepEqual(sections.map(s=>s.text),[t("设备信息","Device Info"),t("工作文件夹授权","Working folders"),t("智能体","Agents"),t("第三方工具","Third-Party Tools")]);
      assert.ok(sections.every((s,i)=>!i||s.y>sections[i-1].y));
      assert.equal(await page.locator(".device-delete").count(),0);
      assert.equal(await page.locator(".node-title-row .node-more").count(),1);
      const quota=await validateQuota();
      await screenshot("detail");
      const bubble=await validateBubble();
      await page.locator(".node-title-row .node-more").click();
      await page.locator(".node-menu .device-delete").waitFor();
      await screenshot("menu");
      await page.keyboard.press("Escape");
      await page.locator(".detail-inner h1").scrollIntoViewIfNeeded();
      if(!desktop&&width===1440){
        for(const [device,version,online] of [["Linux Server","Ubuntu 24.04 LTS",false],["iPhone","iOS 18.4",true],["Android","Android 15",true]]){
          await list().locator(".device-node-card").filter({hasText:device}).click();
          assert.equal(await page.locator(".device-runtime .device-os").textContent(),version);
          assert.equal(await page.locator(".device-runtime .device-status").textContent(),online?t("设备在线","Device online"):t("设备离线","Device offline"));
          assert.equal(await page.locator(".hardware-detail").getByText(/^CPU /).count(),0);
          if(lang==="zh"&&device==="Linux Server")await screenshot("offline");
        }
      }
      // Persist a normal preview mutation before injecting deliberately oversized
      // strings. This is a fresh test-only browser storage, not a production device.
      let long;
      if(mobile){
        await page.locator(".agent-compact-row").nth(1).locator(".agent-more").click();
        await page.getByRole("button",{name:t("设为默认","Set as default"),exact:true}).click();
        await page.waitForFunction(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")||"{}").nodes?.some(n=>n.node_id==="node-mac"&&n.default_worker_engine==="codex"));
        await page.evaluate(()=>{
          const data=JSON.parse(localStorage.getItem("skiff.preview.v2")),mac=data.nodes.find(n=>n.node_id==="node-mac"),server=data.nodes.find(n=>n.node_id==="node-linux"),agent=mac.agents.find(a=>a.kind==="codex");
          agent.name="Codex very long agent display name for single-line truncation acceptance";
          agent.model="gpt-very-long-model-name-with-a-large-context-and-extra-thinking-level";
          agent.quota.windows[0].used_percent=90;
          server.name="Linux Server with an extremely long device display name that must be truncated";
          localStorage.setItem("skiff.preview.v2",JSON.stringify(data));
        });
        await page.reload();await page.locator('[data-auth-state="signed-in"]').waitFor();
        await nav(t("设备","Devices"));
        const longRows=await validateList();
        assert.ok(longRows.some(r=>r.text.startsWith("Linux Server with")&&r.scroll>r.client));
        await screenshot("long-list");
        await list().locator(".device-node-card").filter({hasText:"MacBook Pro"}).click();
        const info=page.locator(".agent-compact-row").filter({hasText:"Codex very long"});
        await info.waitFor();
        long=await info.evaluate(el=>{
          const name=el.querySelector(".agent-name"),pill=el.querySelector(".agent-default-pill"),more=el.querySelector(".agent-more"),model=el.querySelector(".agent-model-line");
          const nr=name.getBoundingClientRect(),pr=pill.getBoundingClientRect(),mr=more.getBoundingClientRect();
          return {nameScroll:name.scrollWidth,nameWidth:name.clientWidth,nameOverflow:getComputedStyle(name).textOverflow,nameRight:nr.right,pillLeft:pr.left,pillRight:pr.right,pillHeight:pr.height,pillLine:parseFloat(getComputedStyle(pill).lineHeight),pillWhiteSpace:getComputedStyle(pill).whiteSpace,moreLeft:mr.left,modelScroll:model.scrollWidth,modelWidth:model.clientWidth,modelOverflow:getComputedStyle(model).textOverflow};
        });
        assert.ok(long.nameScroll>long.nameWidth&&long.nameOverflow==="ellipsis"&&long.nameRight<=long.pillLeft&&long.pillRight<=long.moreLeft-8&&long.pillHeight<=long.pillLine+5&&long.pillWhiteSpace==="nowrap"&&long.modelScroll>long.modelWidth&&long.modelOverflow==="ellipsis",JSON.stringify(long));
        assert.equal(await info.locator(".quota-percent").first().textContent(),"10%");
        assert.ok(await info.locator(".quota-fill.low").first().evaluate(el=>{
          const sample=document.createElement("span");
          sample.style.color="var(--amber)";document.body.append(sample);
          const matches=getComputedStyle(el).backgroundColor===getComputedStyle(sample).color;
          sample.remove();return matches;
        }));
        await screenshot("long-card");
      }
      assert.deepEqual(errors,[],name);
      results.push({name,headers,listRows,sections,quota,bubble,long});
      console.log("PASS "+name);
      await context.close();
    }
    writeFileSync(join(out,"pixel-assertions.json"),JSON.stringify(results,null,2));
  } finally {await browser.close();}
}
run().catch(e=>{console.error(e);process.exitCode=1;});

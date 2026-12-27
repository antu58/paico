// VITE_MODE=preview npm --prefix apps/web run dev -- --port 4287
// Run with NODE_PATH resolving Playwright; Chrome uses isolated temporary contexts.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4287/";
const executablePath = process.env.CHROME_PATH;
const titles = ["Gemini Models", "Claude and GPT models"];
const near = (a,b) => Math.abs(a-b) <= 1;

async function run() {
  mkdirSync(out,{recursive:true});
  const {selectCases}=require("../../shared/browser.cjs");
  const rows=[];
  for(const [surface,width,height] of [["web",1440,1000],["web",390,896],["desktop",1440,1000]]){
    for(const theme of ["light","dark"]) for(const lang of ["zh","en"]){
      const actions=["quota","menu"];
      if(surface==="desktop") actions.push("toggle");
      if(surface==="web"&&width===1440&&theme==="light"&&lang==="zh") actions.push("transfer");
      // Keep the full sweep at one context per device, language and theme.
      for(const scene of process.env.SKIFF_QA_CASE==="all"?["all"]:actions) rows.push([scene,surface,width,height,theme,lang,actions]);
    }
  }
  const cases=selectCases(rows,([scene,surface,width,,theme,lang])=>[scene,surface,width,theme,lang].join("-"));
  const browser=await chromium.launch({channel:"chrome",executablePath,headless:true});
  const results=[];
  try {
    for (const [scene,surface,width,height,theme,lang,actions] of cases) {
      const mobile=width===390,desktop=surface==="desktop",name=`${scene}-${surface}-${width}-${theme}-${lang}`;
      const context=await browser.newContext({viewport:{width,height},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US",hasTouch:mobile,reducedMotion:"reduce"});
      try {
        await context.addInitScript(({theme,lang,desktop})=>{
          localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);
          let running=true;
          const setRunning=async value=>{
            await new Promise(resolve=>setTimeout(resolve,180));
            running=window.localHost.online=value;
            return runnerStatus();
          };
          const runnerStatus=()=>({running,configured:running,node_id:"node-mac",os_version:"macOS 15.4"});
          if(desktop) window.skiffDesktop={isDesktop:true,hostname:"MacBook Pro",appVersion:"0.1.0",
            windowChrome:{platform:"darwin",immersive:true,titleBarHeight:42,controlsSide:"left",insetLeft:75,insetRight:0},
            runnerStatus:async()=>runnerStatus(),
            startRunner:()=>setRunning(true),stopRunner:()=>setRunning(false),
            serverSettings:async()=>({baseUrl:"http://127.0.0.1:4287",clientId:"fixture",proxyMode:"system",proxyUrl:""}),
            readAvatarCache:async()=>null,writeAvatarCache:async()=>true,setTitleBarTheme:async()=>{}};
        },{theme,lang,desktop});
        const page=await context.newPage();page.setDefaultTimeout(10000);
        const errors=[];page.on("pageerror",error=>errors.push(error.message));
        const screenshot=suffix=>page.screenshot({path:join(out,`${name}-${suffix}.png`),animations:"disabled"});
        await page.goto(url);
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        await page.evaluate(async()=>{
          const {api}=await import("/src/api/index.ts");
          const {fixtureHosts}=await import("/src/hostFixture.ts");
          const {nodes}=JSON.parse(localStorage.getItem("skiff.preview.v2"));
          // Unbound Host v1 fixture: exercise quota cards, not the local CLI installer.
          api.hosts=fixtureHosts({nodes,bots:[]});
          window.localHost=api.hosts.confirmed.nodes.find(n=>n.node_id==="node-mac");
          window.localHost.capabilities.manage_cli=false;
        });
        const t=(zh,en)=>lang==="zh"?zh:en;
        await page.locator(mobile?".mobile-nav":".rail").getByRole("button",{name:t("设备","Devices"),exact:true}).click();
        await page.locator(".context-sidebar:visible .device-node-card").filter({hasText:t("研发 Mac","Dev Mac")}).click();
        const card=agent=>page.locator(".agent-compact-row").filter({has:page.locator(".agent-name",{hasText:new RegExp(`^${agent}$`)})});
        const codex=card("Codex"),agy=card("Agy");
        if(mobile)assert.ok((await page.locator(".node-title-row").boundingBox()).y>=56);
        await agy.scrollIntoViewIfNeeded();
        assert.deepEqual(await page.locator(".node-detail-main .section-heading h3").allTextContents(),[t("设备信息","Device Info"),t("存储空间","Storage"),t("智能体","Agents"),t("第三方工具","Third-Party Tools")]);
        assert.equal(await page.locator(".device-delete,.transfer-card,.node-session").count(),0);
        const more=page.locator(".node-title-row .node-more"),plus=page.locator(".section-heading .node-add-agent");
        const toggle=page.locator(".node-title-row [role=switch]");
        assert.equal(await toggle.count(),desktop?1:0);
        assert.equal(await plus.getAttribute("title"),t("管理智能体","Manage agents"));
        assert.equal(await plus.getAttribute("aria-label"),t("管理智能体","Manage agents"));
        if(desktop)assert.equal(await toggle.getAttribute("aria-checked"),"true");
        assert.ok(near(parseFloat(await plus.evaluate(el=>getComputedStyle(el).borderRadius)),50)||await plus.evaluate(el=>getComputedStyle(el).borderRadius)==="50%");
        const result={name},checks=kind=>scene==="all"?actions.includes(kind):scene===kind;
        if(checks("quota")){
          assert.deepEqual(await agy.locator(".quota-group-title").allTextContents(),titles);
          assert.equal(await codex.locator(".quota-group-title").count(),0);
          assert.equal(await codex.locator(".quota-group").count(),1);
          const metrics=[];
          for (const [agent,element,labels,percentages] of [["Codex",codex,["5h","7d"],["78%","46%"]],["Agy",agy,["7d","5h","7d","5h"],["89%","96%","100%","100%"]]]) {
            const m=await element.evaluate(el=>{
              const bounds=e=>{const r=e.getBoundingClientRect();return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,width:r.width,height:r.height};};
              const text=e=>({text:e.textContent,...bounds(e),scroll:e.scrollWidth,client:e.clientWidth,whiteSpace:getComputedStyle(e).whiteSpace,lineHeight:parseFloat(getComputedStyle(e).lineHeight)});
              return {more:bounds(el.querySelector(".agent-more")),titles:[...el.querySelectorAll(".quota-group-title")].map(text),
                groups:[...el.querySelectorAll(".quota-group")].map(bounds),
                rows:[...el.querySelectorAll(".quota-window")].map(r=>({row:bounds(r),label:text(r.querySelector(".quota-window-label")),track:bounds(r.querySelector(".quota-track")),fill:bounds(r.querySelector(".quota-fill")),percent:text(r.querySelector(".quota-percent")),reset:r.querySelector(".quota-reset")?text(r.querySelector(".quota-reset")):null}))};
            });
            assert.deepEqual(m.rows.map(r=>r.label.text),labels);
            assert.deepEqual(m.rows.map(r=>r.percent.text),percentages);
            for (const title of m.titles) assert.ok(title.scroll<=title.client&&title.whiteSpace==="nowrap"&&near(title.height,title.lineHeight),JSON.stringify(title));
            for (const r of m.rows) {
              assert.ok(r.label.scroll<=r.label.client&&r.label.whiteSpace==="nowrap"&&near(r.label.height,r.label.lineHeight),JSON.stringify(r.label));
              assert.ok(r.percent.scroll<=r.percent.client&&near(r.percent.right,m.more.right)&&near(r.percent.width,40),JSON.stringify(r));
              assert.ok(near(r.label.width,32)&&near(r.track.left,r.label.right+10)&&near(r.track.right,r.percent.left-10)&&near(r.track.width,r.row.width-92)&&r.track.height===6,JSON.stringify(r));
              assert.ok(near(r.fill.width,r.track.width*parseInt(r.percent.text)/100));
              if (r.reset) {
                assert.ok(near(r.reset.left,r.track.left)&&r.reset.top>=r.track.bottom);
                assert.match(r.reset.text,lang==="zh"?/后重置$/:/^Resets in /);
              }
            }
            if(agent==="Codex") {
              assert.ok(near(m.groups[0].top,m.rows[0].row.top)&&near(m.rows[1].row.top-m.rows[0].row.bottom,8));
            } else {
              assert.ok(near(m.groups[1].top-m.groups[0].bottom,12));
              assert.deepEqual(m.rows.map(r=>Boolean(r.reset)),[true,true,true,false]);
            }
            metrics.push({agent,...m});
          }
          assert.ok(near(metrics[0].rows[0].track.left,metrics[1].rows[0].track.left));
          assert.ok(near(metrics[0].more.right,metrics[1].more.right));
          for(const button of [more,plus]){
            const rect=await button.boundingBox();assert.ok(near(rect.x+rect.width,metrics[0].more.right),JSON.stringify(rect));
          }
          if(mobile){
            const card=await agy.boundingBox();
            assert.ok(card.y>=56&&card.y+card.height<=height-56,JSON.stringify(card));
          }
          await screenshot("cards");
          const bubble=page.getByRole("tooltip");
          const open=async target=>{if(mobile)await target.tap();else await target.hover();await bubble.waitFor();};
          const close=async()=>{if(mobile)await page.locator(".agent-card-header").first().tap();else await page.mouse.move(2,2);await bubble.waitFor({state:"hidden"});};
          await open(agy.locator(".quota-group-title").first());
          assert.deepEqual(await bubble.locator(".quota-tooltip-title").allTextContents(),titles);
          const descriptions=await bubble.locator(".quota-tooltip-group > div:not(.quota-tooltip-title)").allTextContents();
          const prefixes=lang==="zh"?["7天剩余 89%","5小时剩余 96%","7天剩余 100%","5小时剩余 100%"]:["7-day window: 89% remaining","5-hour window: 96% remaining","7-day window: 100% remaining","5-hour window: 100% remaining"];
          assert.deepEqual(descriptions.map(s=>s.split(" · ")[0]),prefixes);
          for(const s of descriptions.slice(0,3))assert.match(s,lang==="zh"?/ · .*后重置$/:/ · Resets in /);
          assert.equal(descriptions[3],prefixes[3]);
          const tooltip=await bubble.evaluate(el=>{const r=el.getBoundingClientRect(),css=getComputedStyle(el);return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,shadow:css.boxShadow,border:css.borderTopWidth,portal:el.parentElement===document.body};});
          assert.ok(tooltip.portal&&tooltip.left>=7&&tooltip.right<=width-7&&tooltip.top>=7&&tooltip.bottom<=height-7&&tooltip.shadow!=="none"&&tooltip.border==="1px",JSON.stringify(tooltip));
          await screenshot("group-tooltip");
          await close();
          await open(agy.locator(".quota-window").last());
          assert.deepEqual(await bubble.locator(".quota-tooltip-title").allTextContents(),titles);
          await close();
          await open(codex.locator(".quota-window").first());
          assert.equal(await bubble.locator(".quota-tooltip-title").count(),0);
          assert.equal(await bubble.locator(".quota-tooltip-group > div").count(),2);
          await close();
          if(!mobile){
            await page.keyboard.press("Tab");
            await agy.locator(".quota-window").first().focus();
            await bubble.waitFor();
            await page.keyboard.press("Escape");
            await bubble.waitFor({state:"hidden"});
          }
          Object.assign(result,{metrics,tooltip,descriptions});
        }
        const menu=page.locator(".node-menu"),openMenu=async()=>{await more.click();await menu.waitFor();};
        const items=()=>menu.locator("button").allTextContents();
        if(checks("menu")){
          await openMenu();
          assert.deepEqual(await items(),[t("客户端更新","Client update"),t("发送文件","Send file"),t("开启终端","Open terminal"),t("远程桌面","Remote desktop"),t("修改设备名称","Rename device"),t("删除设备","Delete device")]);
          assert.equal(await menu.locator(".node-menu-divider").count(),2);
          const menuMetrics=await menu.evaluate(el=>{const r=el.getBoundingClientRect(),css=getComputedStyle(el);return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,shadow:css.boxShadow,border:css.borderTopWidth};});
          assert.ok(menuMetrics.left>=7&&menuMetrics.right<=width-7&&menuMetrics.top>=7&&menuMetrics.bottom<=height-7&&menuMetrics.shadow!=="none"&&menuMetrics.border==="1px",JSON.stringify(menuMetrics));
          await screenshot("menu");
          await menu.locator(".device-delete").click();
          const confirm=page.getByRole("dialog",{name:t("删除设备","Delete device")});
          await confirm.waitFor();await confirm.getByRole("button",{name:t("取消","Cancel"),exact:true}).click();
          await confirm.waitFor({state:"hidden"});
          await plus.click();
          const manage=page.locator("dialog.manage-agents-modal");await manage.waitFor();
          assert.equal(await manage.locator(".manage-agent-row").count(),11);
          await manage.getByRole("button",{name:t("完成","Done"),exact:true}).click();
          await manage.waitFor({state:"hidden"});
          result.menuMetrics=menuMetrics;
        }
        if(checks("toggle")){
          await toggle.click();
          assert.equal(await toggle.isDisabled(),true);
          await page.waitForFunction(()=>document.querySelector('.node-title-row [role="switch"]')?.getAttribute("aria-checked")==="false"&&!document.querySelector('.node-title-row [role="switch"]').disabled);
          await page.getByRole("status").filter({hasText:t("本机设备已停止","Local device stopped")}).waitFor();
          await screenshot("stopped-toast");
          await openMenu();assert.deepEqual(await items(),[t("客户端更新","Client update"),t("修改设备名称","Rename device"),t("删除设备","Delete device")]);await page.keyboard.press("Escape");
          await toggle.click();
          await page.waitForFunction(()=>document.querySelector('.node-title-row [role="switch"]')?.getAttribute("aria-checked")==="true"&&!document.querySelector('.node-title-row [role="switch"]').disabled);
          await page.getByRole("status").filter({hasText:t("本机设备已启用","Local device started")}).waitFor();
          await screenshot("started-toast");
        }
        if(checks("transfer")){
          await openMenu();
          const chooser=page.waitForEvent("filechooser");await menu.getByRole("button",{name:"发送文件"}).click();
          await (await chooser).setFiles({name:"sample.txt",mimeType:"text/plain",buffer:Buffer.alloc(100)});
          const transfer=page.locator(".transfer-card.transferring");await transfer.locator("progress").waitFor();
          await transfer.scrollIntoViewIfNeeded();await screenshot("transfer-progress");
          await transfer.getByRole("button",{name:"取消传输"}).click();await page.locator(".transfer-card").waitFor({state:"hidden"});
          await page.evaluate(()=>{const slice=File.prototype.slice;File.prototype.slice=function(...args){if(this.name==="failed-demo.txt")throw Error("点对点直连失败，请检查双方网络环境后重试");return slice.apply(this,args);};});
          await openMenu();const failedChooser=page.waitForEvent("filechooser");await menu.getByRole("button",{name:"发送文件"}).click();
          await (await failedChooser).setFiles({name:"failed-demo.txt",mimeType:"text/plain",buffer:Buffer.from("fixture")});
          const failed=page.locator(".transfer-card.failed");await failed.waitFor();await failed.scrollIntoViewIfNeeded();await screenshot("transfer-failed");
          await failed.getByRole("button",{name:"关闭传输状态"}).click();await failed.waitFor({state:"hidden"});
          for(const [label,selector,closeLabel] of [["开启终端",".remote-terminal","关闭终端"],["远程桌面",".desktop-preview","断开桌面"]]){
            await openMenu();await menu.getByRole("button",{name:label,exact:true}).click();
            await page.locator(selector).waitFor();await page.getByRole("button",{name:closeLabel,exact:true}).click();
            await page.locator(selector).waitFor({state:"hidden"});
          }
        }
        assert.deepEqual(errors,[]);
        results.push(result);console.log("PASS "+name);
      } finally {await context.close();}
    }
    writeFileSync(join(out,"pixel-assertions.json"),JSON.stringify(results,null,2));
  } finally {await browser.close();}
}
run().catch(error=>{console.error(error);process.exitCode=1;});

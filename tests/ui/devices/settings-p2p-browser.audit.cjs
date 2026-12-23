// Run against VITE_MODE=preview with NODE_PATH resolving playwright.
// Uses a fresh Chromium profile and an in-memory desktop bridge, never native user data.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4187/";
const executablePath = process.env.CHROME_PATH;
mkdirSync(out,{recursive:true});

async function run() {
  const browser=await chromium.launch({channel:"chrome",executablePath,headless:true,args:["--no-sandbox"]});
  const results=[];
  try {
    for(const theme of ["dark","light"])for(const lang of ["zh","en"]) {
      const t=(zh,en)=>lang==="zh"?zh:en;
      for(const desktop of [true,false]) {
        const context=await browser.newContext({viewport:{width:1152,height:880},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US",reducedMotion:"reduce"});
        await context.addInitScript(({theme,lang,desktop})=>{
          localStorage.setItem("skiff.language",lang);localStorage.setItem("skiff.theme",theme);
          if(desktop) {
            let sleep=true,receive="/Users/demo/Downloads";
            window.skiffDesktop={isDesktop:true,appVersion:"0.1.0",hostname:"MacBook Pro",serverSettings:async()=>({baseUrl:"https://example.test",clientId:"fixture",proxyMode:"system",proxyUrl:""}),runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac",allowed_repos:["/Volumes/WorkDisk"]}),readAvatarCache:async()=>null,writeAvatarCache:async()=>true,setTitleBarTheme:async()=>{},powerSettings:async()=>({preventSleep:sleep}),setPreventSleep:async v=>({preventSleep:sleep=v}),onPowerSettingsChanged:()=>()=>{},receiveDir:async()=>receive,selectReceiveDir:async()=>receive="/Users/demo/Documents",resetReceiveDir:async()=>receive="/Users/demo/Downloads"};
          }
        },{theme,lang,desktop});
        const page=await context.newPage();
        page.setDefaultTimeout(7500);
        const errors=[];page.on("pageerror",error=>errors.push(error.message));
        const base=`${theme}-${lang}-${desktop?"desktop":"web"}`;
        const screenshot=async name=>{await page.screenshot({path:join(out,`${base}-${name}.png`),animations:"disabled"});};
        const rail=page.locator(".rail");
        const nav=name=>rail.getByRole("button",{name,exact:true}).click();
        const dialog=page.locator(".settings-dialog");
        await page.goto(url);await page.locator('[data-auth-state="signed-in"]').waitFor();
        if(desktop){
          // Menu, shortcut, all settings sections, compact navigation and overlay regression.
          await page.locator(".account-button").click();
          assert.deepEqual(await page.locator(".account-options button").allTextContents(),[t("账号中心","Account Center"),t("密钥","Secrets"),t("设置","Settings"),t("退出登录","Sign out")]);
          await screenshot("01-menu");
          await page.locator(".account-options").getByRole("button",{name:t("设置","Settings"),exact:true}).click();
          await dialog.waitFor();await page.keyboard.press("Control+,");assert.equal(await dialog.count(),1);
          const box=await dialog.boundingBox();assert.ok(Math.abs(box.x+box.width/2-576)<1&&Math.abs(box.y+box.height/2-440)<1,"centered settings");
          assert.doesNotMatch(await dialog.innerText(), /应用图标|App Icon/i);
          await screenshot("02-general");
          await dialog.getByRole("button",{name:t("本机设备","Local Device"),exact:true}).click();
          assert.equal(await dialog.getByText("/Volumes/WorkDisk",{exact:true}).count(),0);await dialog.getByText("/Users/demo/Downloads",{exact:true}).waitFor();await screenshot("03-device");
          await dialog.getByRole("button",{name:t("关于","About"),exact:true}).click();await dialog.getByText("0.1.0",{exact:true}).waitFor();await screenshot("04-about");
          await dialog.getByRole("button",{name:t("隐私政策","Privacy Policy"),exact:true}).click();await page.getByRole("dialog",{name:t("隐私政策","Privacy Policy")}).waitFor();await page.keyboard.press("Escape");await page.keyboard.press("Escape");
          await page.locator(".workspace-titlebar").getByRole("button",{name:t("展开派派详情","Expand Pai Details"),exact:true}).click();await page.locator("dialog[open] .bot-panel").waitFor();await screenshot("05-chat-drawer");await page.keyboard.press("Escape");
        }
        const metrics=[];
        for(const [key,label] of [["tasks",t("任务","Tasks")],["skills",t("技能","Skills")],["nodes",t("设备","Devices")],["schedules",t("定时任务","Schedules")]]){
          await nav(key==="schedules"?t("任务","Tasks"):label);
          if(key==="schedules") await page.locator(".task-schedules").click();
          if(["skills","nodes"].includes(key)) await page.locator(".context-sidebar .list-row").first().click();
          const row=page.locator(".workspace-page-header").first();await row.waitFor();
          const headers=await page.locator(".workspace-page-header:visible").evaluateAll(elements=>elements.map(element=>{
            const r=element.getBoundingClientRect(),title=element.querySelector(".workspace-page-title"),style=getComputedStyle(element),titleStyle=getComputedStyle(title);
            const buttons=[...element.querySelectorAll("button")].filter(b=>b.getBoundingClientRect().height>0).map(b=>({height:b.getBoundingClientRect().height,font:getComputedStyle(b).fontSize}));
            const titleRect=title.getBoundingClientRect();
            return {height:r.height,y:r.y,bottom:r.bottom,font:titleStyle.fontSize,weight:titleStyle.fontWeight,padding:style.padding,border:style.borderBottomWidth,titleX:titleRect.x,titleY:titleRect.y,buttons};
          }));
          for(const header of headers){
            assert.equal(header.height,48,`${base} ${key} height`);assert.equal(header.font,"17px");assert.equal(header.weight,"600");assert.equal(header.padding,"0px 12px 0px 16px");assert.equal(header.border,["skills","nodes"].includes(key)?"0px":"1px");
            assert.equal(header.bottom,metrics[0]?.bottom??header.bottom,`${base} ${key} divider position`);
            assert.equal(header.titleX,metrics[0]?.titleX??header.titleX,`${base} ${key} title x`);assert.ok(Math.abs((metrics[0]?.titleY??header.titleY)-header.titleY)<=0.5,`${base} ${key} title y`);
            for(const button of header.buttons){assert.equal(button.height,32,`${base} ${key} button height`);assert.equal(button.font,"13px");}
          }
          metrics.push({page:key,...headers[0]});
          if(["skills","nodes"].includes(key)){
            assert.equal(await page.locator(".detail-view > header").count(),0,`${base} ${key}: no repeated detail header`);
            assert.equal(await page.locator(".detail-title-row > h1").count(),1,`${base} ${key}: one detail title`);
          }
          await screenshot(`header-${key}`);
          if(desktop&&key==="nodes"){
            assert.equal(await page.locator(".work-directory-list").count(),0);
            assert.equal(await page.getByRole("button",{name:t("在设置中管理","Manage in Settings"),exact:true}).count(),0);
            const picker=page.locator('input[type="file"]');
            await page.locator(".node-title-row .node-more").click();
            await page.getByRole("button",{name:t("发送文件","Send file"),exact:true}).waitFor();
            await page.keyboard.press("Escape");
            await picker.setInputFiles({name:"quarterly-report.png",mimeType:"image/png",buffer:Buffer.alloc(1024*1024)});
            await page.locator(".transfer-card.connecting").waitFor();await page.locator(".transfer-card.connecting").scrollIntoViewIfNeeded();await screenshot("06-connecting");
            await page.locator(".transfer-card.transferring progress").waitFor();await page.locator(".transfer-card.transferring").getByText(/25%|50%|75%/).waitFor();await page.locator(".transfer-card.transferring").scrollIntoViewIfNeeded();await screenshot("07-progress");
            await page.locator(".transfer-card.completed").waitFor();await page.locator(".transfer-card.completed").scrollIntoViewIfNeeded();
            const sentToast=page.locator('.toast[data-tone="success"]').filter({hasText:"quarterly-report.png"});
            await sentToast.waitFor();await screenshot("08-completed");
            await sentToast.locator(".toast-close").click();
            // Synthetic read failure exercises the error presentation without making a real transfer.
            await page.evaluate(()=>{const original=File.prototype.slice;File.prototype.slice=function(...args){if(this.name==="failed-demo.png")throw Error("点对点直连失败，请检查双方网络环境后重试");return original.apply(this,args);};});
            await picker.setInputFiles({name:"failed-demo.png",mimeType:"image/png",buffer:Buffer.from("fixture")});
            await page.locator(".transfer-card.failed").waitFor();await page.locator(".transfer-card.failed").scrollIntoViewIfNeeded();await screenshot("09-failed");
            assert.ok(await page.locator(".transfer-card.failed").isVisible());
          }
        }
        if(desktop){
          await nav(t("设备","Devices"));await page.setViewportSize({width:390,height:844});await page.locator(".mobile-detail-header").waitFor();
          await page.locator(".mobile-detail-header .mobile-list-button").click();await page.locator("dialog[open] .context-sidebar").waitFor();await page.keyboard.press("Escape");
          await screenshot("11-mobile-node-return");
          await page.keyboard.press("Control+,");await dialog.waitFor();await dialog.getByRole("button",{name:t("本机设备","Local Device"),exact:true}).click();assert.equal(await dialog.getByText("/Volumes/WorkDisk",{exact:true}).count(),0);
          assert.ok(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth+1));
          await screenshot("10-mobile-device");
        }
        assert.deepEqual(errors,[],base);results.push({base,metrics});
        await context.close();
      }
    }
    writeFileSync(join(out,"header-metrics.json"),JSON.stringify(results,null,2));
    console.log(JSON.stringify(results,null,2));
  } finally {await browser.close();}
}
run().catch(e=>{console.error(e);process.exitCode=1;});

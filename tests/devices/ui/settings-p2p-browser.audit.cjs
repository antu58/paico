// Local Vite preview only. Header alignment belongs to layout-hierarchy-browser.audit.cjs.
const {chromium}=require("playwright");
const assert=require("node:assert/strict");
const {join}=require("node:path");
const {selectMatrix,previewDevices}=require("../../shared/browser.cjs");
const cases=selectMatrix(["settings","transfer","compact"],["light","dark"],["zh","en"]);
const url=new URL(process.env.SKIFF_QA_URL);
assert.equal(url.hostname,"127.0.0.1");

async function check(browser,scene,theme,lang){
  const t=(zh,en)=>lang==="zh"?zh:en;
  const page=await browser.newPage({viewport:{width:1152,height:880},colorScheme:theme,
    locale:t("zh-CN","en-US"),reducedMotion:"reduce",serviceWorkers:"block"});
  const errors=[];
  page.on("pageerror",error=>errors.push(error.message));
  page.setDefaultTimeout(5500);
  const loc=s=>page.locator(s);
  const button=(root,name)=>root.getByRole("button",{name,exact:true});
  const shot=name=>page.screenshot({path:join(process.env.SKIFF_QA_DIR,[scene,theme,lang,name].join("-")+".png"),animations:"disabled"});
  try {
    await page.addInitScript(({theme,lang})=>{
      localStorage.setItem("skiff.language",lang);
      localStorage.setItem("skiff.theme",theme);
      window.skiffDesktop={
        isDesktop:true,appVersion:"0.1.0",hostname:"MacBook Pro",
        windowChrome:{platform:"darwin",immersive:true,titleBarHeight:44,controlsSide:"left",insetLeft:80,insetRight:0},
        serverSettings:async()=>({baseUrl:location.origin,clientId:"fixture",proxyMode:"system",proxyUrl:""}),
        runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac",allowed_repos:["/Volumes/WorkDisk"]}),
        readAvatarCache:async()=>null,writeAvatarCache:async()=>true,setTitleBarTheme:async()=>{},
        powerSettings:async()=>({preventSleep:true}),onPowerSettingsChanged:()=>()=>{},
        receiveDir:async()=>"/Users/demo/Downloads"
      };
    },{theme,lang});
    await page.goto(url.href);
    await loc('[data-auth-state="signed-in"]').waitFor();
    const dialog=loc(".settings-dialog");
    if(scene==="settings"){
      await loc(".account-button").click();
      assert.deepEqual(await loc(".account-options button").allTextContents(),
        [t("账号中心","Account Center"),t("设置","Settings"),t("退出登录","Sign Out")]);
      await button(loc(".account-options"),t("设置","Settings")).click();
      await dialog.waitFor();
      await page.keyboard.press("Control+,");
      assert.equal(await dialog.count(),1);
      const box=await dialog.boundingBox();
      assert.ok(Math.abs(box.x+box.width/2-576)<1 && Math.abs(box.y+box.height/2-440)<1);
      assert.doesNotMatch(await dialog.innerText(),/应用图标|App Icon/i);
    }else{
      await previewDevices(page);
      await button(loc(".rail"),t("设备","Devices")).click();
      await loc(".context-sidebar:visible .device-node-card").filter({hasText:t("研发 Mac","Dev Mac")}).click();
      await loc(".node-title-row .node-more").waitFor();
      assert.equal(await loc(".work-directory-list").count(),0);
      assert.equal(await button(page,t("在设置中管理","Manage in Settings")).count(),0);
    }
    if(scene==="transfer"){
      const chooser=page.waitForEvent("filechooser");
      await loc(".node-title-row .node-more").click();
      await button(loc(".node-menu"),t("发送文件","Send file")).click();
      await (await chooser).setFiles({name:"quarterly-report.png",mimeType:"image/png",buffer:Buffer.alloc(1024*1024)});
      await loc(".transfer-card.connecting").waitFor();
      await loc(".transfer-card.transferring progress").waitFor();
      await loc(".transfer-card.transferring").getByText(/25%|50%|75%/).waitFor();
      await loc(".transfer-card.completed").waitFor();
      await loc(".transfer-card.completed").scrollIntoViewIfNeeded();
      const toast=loc('.toast[data-tone="success"]').filter({hasText:"quarterly-report.png"});
      await toast.waitFor();
      await shot("completed");
      await toast.locator(".toast-close").click();
      // The failure and cancellation paths have their own focused quota-group transfer case.
    }else{
      if(scene==="compact"){
        await page.setViewportSize({width:390,height:844});
        await loc(".mobile-detail-header .mobile-list-button").click();
        await loc(".context-sidebar:visible .device-node-card").filter({hasText:t("研发 Mac","Dev Mac")}).waitFor();
        assert.equal(await loc("dialog[open]").count(),0);
        await shot("return");
        await page.keyboard.press("Control+,");
      }
      await button(dialog,t("本机设备","Local Device")).click();
      assert.equal(await dialog.getByText("/Volumes/WorkDisk",{exact:true}).count(),0);
      await dialog.getByText("/Users/demo/Downloads",{exact:true}).waitFor();
      assert.ok(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth+1));
      await shot("device");
      if(scene==="settings"){
        await button(dialog,t("更新","Updates")).click();
        await dialog.getByText("0.1.0",{exact:true}).waitFor();
        await button(dialog,t("关于","About")).click();
        await button(dialog,t("隐私政策","Privacy Policy")).click();
        const privacy=page.getByRole("dialog",{name:t("隐私政策","Privacy Policy")});
        await privacy.waitFor();
        await shot("privacy");
        await page.keyboard.press("Escape");
        await privacy.waitFor({state:"detached"});
        assert.ok(await dialog.isVisible());
        await page.keyboard.press("Escape");
        await dialog.waitFor({state:"detached"});
      }
    }
    assert.deepEqual(errors,[]);
    console.log("PASS",scene,theme,lang);
  }finally{await page.close();}
}
(async()=>{
  const browser=await chromium.launch({channel:"chrome",executablePath:process.env.CHROME_PATH});
  try{for(const row of cases)await check(browser,...row);}
  finally{await browser.close();}
})().catch(error=>{console.error(error);process.exitCode=1;});

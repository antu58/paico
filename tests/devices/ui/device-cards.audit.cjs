// VITE_MODE=preview Vite server, built Electron main and NODE_PATH resolving Playwright.
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { chromium, _electron } = require("playwright");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../../apps/desktop/test/auth-session-harness.cjs");
const {selectMatrix,previewDevices} = require("../../shared/browser.cjs");
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4199/";
mkdirSync(out, {recursive:true});

async function review(page, platform, theme, lang) {
  const mobile = platform === "narrow";
  const t = (zh,en) => lang === "zh" ? zh : en;
  page.setDefaultTimeout(4500);
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  await page.evaluate(async ({theme,lang})=>{
    localStorage.setItem("skiff.theme", theme);
    localStorage.setItem("skiff.language", lang);
    const {previewSeed} = await import("/src/api/seed.ts");
    const state = previewSeed(lang);
    if (window.skiffDesktop) {
      const {node_id} = await window.skiffDesktop.runnerStatus();
      state.nodes.push({node_id:node_id||"local",name:"Mac Studio",type:"device",device_type:"desktop",
        agents:[],local:true,online:true,supports_agents:true});
    }
    state.workers = [{worker_id:"worker",node_id:"node-mac",status:"running",title:"Review",agent_id:"agent-mac-codex",bot_id:"bot-orange",progress:0,detail:""}];
    localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
  },{theme,lang});
  await page.reload();
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  await previewDevices(page);
  await page.locator(mobile?".mobile-nav":".rail").getByRole("button",{name:t("设备","Devices"),exact:true}).click();
  const rows = page.locator(".device-sidebar:visible .device-row");
  await rows.first().waitFor();
  const shot = async scene=>{
    await page.mouse.move(1,1);
    const prefix = [platform,theme,...(lang==="en"?[lang]:[]),scene].join("-");
    await page.screenshot({path:join(out,prefix+".png"),animations:"disabled"});
  };
  for (const label of [t("正在执行","Running"),t("在线","Online"),t("离线","Offline")])
    assert.ok(await rows.getByText(label,{exact:true}).count());
  assert.equal(await rows.locator(".status-dot").count(),await rows.count());
  if (platform==="electron") assert.equal(await rows.locator(".device-local").count(),1);
  const mac = rows.filter({hasText:"MacBook Pro"});
  const more = mac.locator(".node-quick");
  const before = await page.locator(".node-title-row h1").allTextContents();
  const menu = page.locator(".node-menu");
  for(const [device,scene] of [[rows.filter({hasText:"Linux Server"}),"offline"],[mac,"online"]]){
    await device.locator(".node-quick").click();
    await menu.waitFor();
    assert.deepEqual(await page.locator(".node-title-row h1").allTextContents(),before);
    assert.ok(await rows.first().isVisible());
    const expected = [t("重命名","Rename"),t("移除设备","Remove device")];
    if(scene==="online") expected.unshift(t("发文件","Send file"),t("打开 SSH","Open SSH"));
    assert.deepEqual(await menu.locator("button").allTextContents(),expected);
    assert.ok(await menu.evaluate(el=>{
      const b = el.getBoundingClientRect();
      return b.top >= 0 && b.left >= 0 && b.bottom <= innerHeight && b.right <= innerWidth;
    }));
    if(scene==="offline") {
      await shot(scene);
      await menu.getByText(t("重命名","Rename"),{exact:true}).click();
      const rename = page.getByRole("dialog");
      assert.equal(await rename.getByRole("textbox").getAttribute("placeholder"),"Linux Server");
      await rename.getByText(t("取消","Cancel"),{exact:true}).click();
      await device.locator(".node-quick").click();
      await menu.getByText(t("移除设备","Remove device")).click();
      const confirm = page.getByRole("dialog");
      assert.ok((await confirm.innerText()).includes("Linux Server"));
      await confirm.getByText(t("取消","Cancel"),{exact:true}).click();
    }
  }
  const [picker] = await Promise.all([page.waitForEvent("filechooser"), menu.getByText(t("发文件","Send file")).click()]);
  await picker.setFiles([]);
  await more.click();
  await menu.getByText(t("打开 SSH","Open SSH")).click();
  await page.locator(".device-terminal-dialog .xterm-rows").filter({hasText:"preview@skiff"}).waitFor();
  await shot("terminal");
  await page.locator(".device-terminal-dialog .modal-title button").click();
  await mac.locator(".device-node-card").click();
  await page.locator(".node-title-row h1").getByText("MacBook Pro").waitFor();
  console.log(platform, theme, lang, "OK");
}
async function run() {
  const cases = selectMatrix(["web","narrow","electron"],["light","dark"],["zh","en"]);
  const web = cases.filter(([platform])=>platform!=="electron");
  if(web.length){
    const browser = await chromium.launch({channel:"chrome",headless:true});
    try {
      for(const [platform,theme,lang] of web){
        const mobile = platform==="narrow";
        const page = await browser.newPage({viewport:mobile?{width:390,height:844}:{width:1360,height:900},hasTouch:mobile,locale:lang==="zh"?"zh-CN":"en-US"});
        await page.goto(url);
        await review(page,platform,theme,lang);
        await page.close();
      }
    } finally {await browser.close();}
  }
  const windows = cases.filter(([platform])=>platform==="electron");
  if(!windows.length) return;
  const profile = resolveDesktopTestUserData();
  const desktop = resolve(__dirname,"../../../apps/desktop");
  let app;
  try {
    app = await _electron.launch({executablePath:require(join(desktop,"node_modules/electron")),
      args:[desktop,"--user-data-dir="+profile.userData,"--use-mock-keychain","--disable-background-networking","--headless"],
      env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:1",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")}});
    await assertDesktopUserData(app,profile.userData);
    const page = await app.firstWindow();
    for(const row of windows) await review(page,...row);
  } finally {await app?.close();profile.cleanup();}
}
run().catch(error=>{console.error(error);process.exitCode=1;});

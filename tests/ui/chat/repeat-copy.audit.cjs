// VITE_MODE=preview. Never use the machine clipboard, including on fallback.
const assert = require("node:assert/strict");
const {join, resolve} = require("node:path");
const {chromium, _electron} = require("playwright");
const {resolveDesktopTestUserData, assertDesktopUserData} = require("../../../apps/desktop/test/auth-session-harness.cjs");
const [platform, theme] = process.argv.slice(2);
assert.ok(process.argv.length===4 && ["chrome","electron"].includes(platform) && ["light","dark"].includes(theme),
  "Expected: chrome|electron light|dark");
const url = new URL(process.env.SKIFF_QA_URL);
assert.equal(url.hostname, "127.0.0.1");

async function check(page, lang) {
  const zh = lang === "zh";
  const name = [platform, theme, lang].join("-");
  const snap = step => page.screenshot({path:join(process.env.SKIFF_QA_DIR, name, step+".png"), animations:"disabled"});
  page.setDefaultTimeout(8000);
  await page.addInitScript(({theme,lang})=>{
    localStorage.setItem("skiff.language",lang);
    localStorage.setItem("skiff.theme",theme);
    const memory = window.testClipboard = {value:"", writes:0};
    Object.defineProperty(navigator,"clipboard",{value:{async writeText(value){
      memory.writes++;
      if (memory.fail) throw new Error("Denied");
      memory.value=value;
    }}});
    document.execCommand = command => {
      if (command !== "copy" || !memory.legacy) return false;
      const clipboardData = new DataTransfer();
      const event = new ClipboardEvent("copy", {cancelable:true,clipboardData});
      document.dispatchEvent(event);
      memory.value=clipboardData.getData("text/plain");
      return event.defaultPrevented;
    };
  },{theme,lang});
  const toast = page.locator(".toast");
  async function repeat(button, value) {
    const before = await page.evaluate(()=>window.testClipboard.writes);
    const label = await button.innerText();
    for (let i=1;i<=3;i++) {
      if (i===2) await page.evaluate(()=>{window.testClipboard.value="B";});
      await button.click();
      const result = await page.evaluate(()=>window.testClipboard);
      assert.equal(result.value,value);
      assert.equal(result.writes,before+i);
    }
    assert.equal(await button.innerText(),label);
    assert.equal(await toast.count(),1);
    assert.equal(await toast.innerText(),zh?"已复制":"Copied");
    assert.equal((await toast.boundingBox()).y,64);
    assert.ok(await toast.evaluate(el=>{
      const box=el.getBoundingClientRect();
      return !el.contains(document.elementFromPoint(box.x+box.width/2,box.y+box.height/2));
    }));
  }
  const base = platform==="electron" ? new URL(page.url()).origin : url.origin;
  await page.route("**/*",r=>new URL(r.request().url()).origin===base?r.continue():r.abort());
  const nested = theme === "dark";
  await page.goto(base+"/?previewCloud="+(nested?"personal":"onboarding"));
  if (nested) {
    await page.locator("[data-auth-state=signed-in]").waitFor();
    if (await page.locator(".mobile-nav").isVisible()) await page.locator(".mobile-nav").getByRole("button",{name:"Me",exact:true}).click();
    else await page.locator(".account-button").click();
    await page.locator(".pai-engine-entry:visible").click();
  }
  await page.getByRole("button",{name:zh?"添加账号":"Add account",exact:true}).click();
  await page.getByRole("button",{name:"ChatGPT",exact:true}).click();
  const copy = page.locator(".cloud-device-code button");
  await copy.waitFor();
  await snap("device");
  await repeat(copy,"DEMO-CODE");
  if (platform==="chrome") {
    const other=await page.context().newPage();
    await other.bringToFront();
    await other.close();
    await page.bringToFront();
  } else await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
  await page.evaluate(()=>{window.testClipboard.fail=true;});
  await copy.click();
  await toast.getByRole("alert").waitFor();
  assert.equal(await page.locator(".cloud-error").count(),0);
  await page.evaluate(()=>{window.testClipboard.fail=false;});
  await repeat(copy,"DEMO-CODE");
  await snap("device-copied");
  assert.equal(await page.locator("dialog[open]").count(),nested?2:1);
  assert.equal(await page.locator("dialog.cloud-modal .toast").count(),1);
  await page.getByRole("button",{name:zh?"浏览器登录":"Browser sign-in",exact:true}).click();
  await page.locator(".cloud-callback-input").focus();
  assert.equal((await toast.boundingBox()).y,64);
  await snap("browser");
  if (nested) {
    await page.getByRole("button",{name:"Cancel",exact:true}).click();
    assert.equal(await page.locator(".pai-engine-dialog .toast").count(),1);
    assert.equal((await toast.boundingBox()).y,64);
  }
  await page.goto(base);
  await page.locator("[data-auth-state=signed-in]").waitFor();
  assert.equal(await page.evaluate(()=>!!window.skiffDesktop?.isDesktop),platform==="electron");
  const messages=["A · 计划", "A · **计划**\n\n```js\n42\n```"];
  await page.evaluate(async ({messages,lang})=>{
    const {previewSeed}=await import("/src/api/seed.ts");
    const state=previewSeed(lang);
    const session=state.sessions.find(s=>s.session_id==="session-preview-decision");
    session.messages=messages.map((content,i)=>({message_id:"copy-"+i,reply_kind:"message",role:i?"assistant":"user",content,created_at:new Date().toISOString()}));
    session.needs_you=false;
    session.last_message_at=new Date().toISOString();
    localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
  },{messages,lang});
  await page.reload();
  await page.locator("[data-auth-state=signed-in]").waitFor();
  if (!await page.locator(".context-sidebar:visible").count()) await page.locator(".mobile-list-button:visible").click();
  const target=page.locator(".context-sidebar:visible .session-row").filter({hasText:zh?"文档整理方案":"Document organization"});
  if (!await target.count()) {
    await page.locator(".context-sidebar:visible .sidebar-pai-main").filter({hasText:zh?"开发派派":"Dev Pai"}).click();
    if (!await target.isVisible()) await page.locator(".mobile-list-button:visible").click();
  }
  await target.click();
  for(const [i,value] of messages.entries()) await repeat(page.locator("#message-copy-"+i+" .message-copy"),value);
  await repeat(page.locator("#message-copy-1 .code-block button"),"42\n");
  await snap("chat");
  const user=page.locator("#message-copy-0 .message-copy");
  await page.evaluate(()=>{window.testClipboard.fail=true;});
  await user.click();
  assert.equal(await toast.count(),1);
  await toast.getByRole("alert").waitFor();
  assert.equal(await page.evaluate(()=>window.testClipboard.value),"42\n");
  await page.evaluate(()=>{
    window.testClipboard.legacy=true;
    getSelection().selectAllChildren(document.querySelector("#message-copy-0 .user-bubble"));
  });
  await user.press("Enter");
  await toast.getByRole("status").waitFor();
  assert.equal(await page.evaluate(()=>getSelection().toString()),messages[0]);
  assert.equal(await page.evaluate(()=>window.testClipboard.value),messages[0]);
  await page.evaluate(()=>{window.testClipboard.fail=false;});
  await page.locator("#message-copy-1 .message-reply").click();
  const input = page.locator(".composer textarea");
  await input.fill("draft");
  await repeat(user,messages[0]);
  assert.equal(await input.inputValue(),"draft");
  assert.equal(await page.locator(".composer-quote").count(),1);
  console.log("PASS",name);
}

async function run() {
  const desktop=platform==="electron";
  const width=theme==="light"?1320:desktop?1060:390;
  const profile=desktop && resolveDesktopTestUserData();
  let app;
  try {
    app=desktop ? await _electron.launch({
      executablePath:require("../../../apps/desktop/node_modules/electron"),
      args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile.userData],
      env:{...process.env,SKIFF_WEB_URL:url.href,SKIFF_GATEWAY_URL:"http://127.0.0.1:1",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")},
    }) : await chromium.launch({channel:"chrome"});
    if(desktop) await assertDesktopUserData(app,profile.userData);
    const page=desktop?await app.firstWindow():await (await app.newContext({viewport:{width,height:860},hasTouch:width===390})).newPage();
    if(desktop) {
      await app.evaluate(({BrowserWindow},w)=>BrowserWindow.getAllWindows()[0].setContentSize(w,860),width);
      await page.waitForURL("http://127.0.0.1:*/**");
    }
    await page.emulateMedia({reducedMotion:"reduce"});
    await check(page,theme==="light"?"zh":"en");
  } finally {
    await app?.close();
    if(profile)profile.cleanup();
  }
}
run().catch(error=>{console.error(error);process.exitCode=1;});

// Real Chrome and Electron matrix with disposable browser profiles.
// VITE_MODE=preview npm run build --prefix apps/web
// npm run preview --prefix apps/web -- --port 53172
// NODE_PATH=<playwright module directory> python3 tests/run.py ui/chat/session-switch-browser.audit.cjs chrome dark info
const { chromium, _electron } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { resolve, join } = require("node:path");
const desktopRoot = resolve(__dirname, "../../../apps/desktop");
const { resolveDesktopTestUserData, assertDesktopUserData } = require(join(desktopRoot, "test/auth-session-harness.cjs"));
const output = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:53172/";
const chrome = process.env.CHROME_PATH;
const args = process.argv.slice(2);
const all = args.length === 1 && args[0] === "--all";
const [selected, appearance, scene] = all ? [] : args;
assert(all || args.length === 3 && process.env.SKIFF_QA_TARGET === undefined &&
  ["chrome","mobile","electron"].includes(selected) && ["light","dark"].includes(appearance) &&
  ["chat","info","temporary-chat","device-model"].includes(scene), "Invalid session scene: use chrome dark info or --all");
const target = selected === "mobile" ? "chrome" : selected ?? process.env.SKIFF_QA_TARGET;
assert(target === undefined || ["chrome","electron"].includes(target));
const targets = target ? [target] : ["chrome", "electron"];

async function verify(page, platform, width, theme, lang) {
  const prefix = [platform, width, theme, lang].join("-");
  console.log("START "+prefix);
  const t = (zh, en) => lang === "zh" ? zh : en;
  const mobile = platform === "chrome" && width < 768;
  const loc = selector => page.locator(selector);
  const btn = (scope, name) => scope.getByRole("button", {name, exact: true});
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  page.setDefaultTimeout(10000);
  if (platform === "chrome") await page.goto(url);
  else await page.waitForLoadState("domcontentloaded");
  await loc('[data-auth-state="signed-in"]').waitFor();
  if (!(await page.evaluate(()=>localStorage.getItem("skiff.preview.v2")))) {
    if(mobile && !(await loc(".topbar-actions").count())) await loc(".context-sidebar:visible .sidebar-pai-main").first().click();
    const create=loc(mobile?".topbar-actions [aria-label=\"新建会话\"],.topbar-actions [aria-label=\"New chat\"]":".workspace-titlebar-actions [aria-label=\"新建会话\"],.workspace-titlebar-actions [aria-label=\"New chat\"]");
    await create.click();
    await page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
  }
  await page.evaluate(({theme,lang}) => {
    localStorage.setItem("skiff.theme",theme);
    localStorage.setItem("skiff.language",lang);
    const raw = JSON.parse(localStorage.getItem("skiff.preview.v2"));
    raw.nodes.find(n=>n.node_id==="node-mac").alias="MacBook Pro";
    const bot = raw.bots.find(b => b.bot_id === "bot-orange");
    bot.name = lang === "zh" ? "开发派派" : "Dev Pai";
    bot.chat_engine = "codex"; bot.chat_model = ""; bot.chat_thinking = "";
    const date = new Date().toISOString();
    raw.workers = [];
    raw.tasks = [];
    raw.sessions = ["Planning", "Review"].map((title,i) => ({
      session_id:"switch-audit-"+i, bot_id:bot.bot_id, title,
      chat_engine:"codex", chat_model:"", chat_thinking:"",
      updated_at:date,last_message_at:date,last_message_preview:"Ready",
      status:"idle",needs_you:false,has_unread:false,unread_count:0,
      messages:[
        {message_id:"user-"+i,role:"user",content:lang==="zh"?"请整理任务进度。":"Please summarize task progress.",created_at:date},
        {message_id:"old-switch-"+i,role:"system",content:"Historical engine switch",created_at:date,engine_switch:{from_engine:"codex",to_engine:"agy",to_model:"legacy"}},
        {message_id:"assistant-"+i,role:"assistant",content:lang==="zh"?"已整理当前进度，下一步核对交付结果。":"The current progress is ready. Next, we can verify the deliverables.",created_at:date}
      ],
    }));
    localStorage.setItem("skiff.preview.v2",JSON.stringify(raw));
  },{theme,lang});
  await page.reload();
  await loc('[data-auth-state="signed-in"]').waitFor();
  await loc(`html[data-theme="${theme}"]`).waitFor();
  const shot = async name => {
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.allSettled(document.getAnimations().filter(a=>a.effect?.getTiming().iterations!==Infinity).map(a=>a.finished));
    });
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1));
    await page.screenshot({path: join(output,prefix+"-"+name+".png"),animations:"disabled"});
  };
  if (scene !== "device-model") {
    if (mobile && !(await loc(".context-sidebar:visible").count())) await loc(".mobile-list-button").click();
    const owner = loc(".context-sidebar:visible .sidebar-pai-main").filter({hasText:t("开发派派","Dev Pai")});
    assert.equal(await owner.evaluate(el=>el.tagName),"BUTTON");
    await loc(".context-sidebar:visible .session-row").filter({hasText:"Planning"}).click();
    assert.equal(await loc(".bot-workspace").getAttribute("data-session-id"),"switch-audit-0");
    await loc(".composer textarea").waitFor();
    assert.equal(await loc('[data-testid="composer-model-status"]').count(),0);
    assert.equal(await loc('[data-message-id="old-switch-0"]').count(),0);
    assert.equal(await loc(".user-message").count(),1);
    assert.equal(await loc(".assistant-message").count(),1);
  }
  if (!scene || scene === "info") {
    const details = loc(".bot-panel:visible");
    const showInfo = async () => {
      if (!(await details.count())) {
        await btn(page,mobile?t("展开 派派详情","Expand Pai Details"):t("展开派派详情","Expand Pai Details")).click();
      }
      await btn(details,t("信息","Info")).click();
    };
    const closeInfo = async () => {
      if (mobile) await btn(details,t("返回","Back")).click();
      else if (platform==="electron" && width<1200) await details.locator(".panel-close").click();
      else await btn(page,t("收起派派详情","Collapse Pai Details")).click();
    };
    await showInfo();
    assert.equal(await details.locator(".member-profile input,.member-profile textarea").count(),0);
    assert.equal(await details.locator("select").count(),0);
    await shot("info");
    if (scene) { assert.deepEqual(errors,[]); console.log("PASS "+prefix+" info"); return; }
    const more = btn(details,t("派派更多操作","More Pai actions"));
    await more.click();
    const menu = loc(".agent-menu:visible");
    await btn(menu,t("删除","Delete")).waitFor();
    await shot("menu");
    await btn(menu,t("修改名称","Rename")).click();
    const edit = loc("dialog.modal[open]");
    await edit.locator("input").fill(t("交付助手","Delivery assistant"));
    await shot("rename");
    await btn(edit,t("保存","Save")).click();
    await edit.waitFor({state:"hidden"});
    await more.click();
    await btn(menu,t("编辑简介","Edit summary")).click();
    await edit.locator("textarea").fill(t("协调版本交付与验收","Coordinates delivery and acceptance."));
    await shot("summary");
    await btn(edit,t("保存","Save")).click();
    await edit.waitFor({state:"hidden"});
    await closeInfo();
    assert.equal(await loc('[data-testid="composer-model-status"]').count(),0);
    assert.equal(await loc('[data-message-id="old-switch-0"]').count(),0);
    assert.equal(await loc(".bot-workspace").getAttribute("data-session-id"),"switch-audit-0");
    assert.equal(await loc(".session-tab-select .avatar").count(),0);
  }
  if (!scene || scene === "chat") await shot("chat");
  if (!scene || scene === "temporary-chat") {
    const createDraft=btn(loc(mobile?".topbar-actions":".workspace-titlebar-actions"),t("新建会话","New chat"));
    const storedCount=await page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.length);
    await createDraft.click();
    const draftId=await loc(".bot-workspace").getAttribute("data-session-id");
    assert.match(draftId,/^[0-9a-f]{32}$/);
    assert.equal(await loc('[data-testid="composer-model-status"]').count(),0);
    await createDraft.click();
    assert.equal(await loc(".bot-workspace").getAttribute("data-session-id"),draftId);
    assert.equal(await page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.length),storedCount);
    await shot("temporary-chat");
    await btn(page,mobile?t("关闭会话","Close chat"):t("关闭会话 新会话","Close chat New chat")).click();
  }
  if (!scene || scene === "device-model") {
    const nav=loc(mobile?".mobile-nav":".rail");
    await btn(nav,t("设备","Devices")).click();
    await loc(".context-sidebar:visible .device-node-card").filter({hasText:"MacBook Pro"}).click();
    await loc(".agent-compact-row").first().waitFor();
    assert.equal(await loc(".agent-compact-row").count(),2);
    if (!scene) await shot("device");
    const agy=loc(".agent-compact-row").filter({has:loc(".agent-name").filter({hasText:/^Agy$/})});
    await agy.locator(".agent-more").click();
    await btn(loc(".agent-menu:visible"),t("模型设置","Model")).click();
    const model=loc("dialog.agent-model-modal");
    await model.waitFor();
    assert.ok(await model.getByLabel(t("模型","Model"),{exact:true}).count());
    assert.ok(await model.getByLabel(t("思考","Thinking"),{exact:true}).count());
    await shot("device-model");
  }
  assert.deepEqual(errors,[]);
  console.log("PASS "+prefix);
}

(async()=>{
  mkdirSync(output,{recursive:true});
  for(const platform of targets) {
    const browser = platform==="chrome" ? await chromium.launch({channel:"chrome",executablePath:chrome,headless:true}) : null;
    try {
      for(const [width,height] of platform==="chrome"?[[1440,900],[600,900],[390,844]]:[[1440,900],[960,840]]) {
        if(scene && width !== (selected === "mobile" ? 390 : 1440)) continue;
        for(const theme of appearance ? [appearance] : ["light","dark"]) for(const lang of scene ? ["zh"] : ["zh","en"]) {
          if(browser) {
            const context=await browser.newContext({viewport:{width,height},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US",hasTouch:width<768,reducedMotion:"reduce",serviceWorkers:"block"});
            try { await verify(await context.newPage(),platform,width,theme,lang); } finally { await context.close(); }
          } else {
            const profile=resolveDesktopTestUserData();
            let electron;
            try {
              electron=await _electron.launch({executablePath:require(join(desktopRoot,"node_modules/electron")),args:[desktopRoot,"--user-data-dir="+profile.userData,"--headless","--disable-gpu"],env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:9",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner-in-audit")}});
              await assertDesktopUserData(electron,profile.userData);
              await electron.evaluate(({BrowserWindow},size)=>BrowserWindow.getAllWindows()[0].setSize(...size),[width,height]);
              const page=await electron.firstWindow();
              await page.emulateMedia({colorScheme:theme,reducedMotion:"reduce"});
              await verify(page,platform,width,theme,lang);
            } finally { if(electron) await electron.close();profile.cleanup(); }
          }
        }
      }
    } finally { if(browser) await browser.close(); }
  }
})().catch(error=>{console.error(error);process.exitCode=1;});

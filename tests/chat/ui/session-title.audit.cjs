// Build both clients in remote mode. Exercise the actual network stack against a disposable loopback gateway.
const assert = require("node:assert/strict");
const {selectCases} = require("../../shared/browser.cjs");
const {once} = require("node:events");
const {createServer} = require("node:http");
const {join, resolve, sep} = require("node:path");
const {realpathSync} = require("node:fs");
const {chromium, _electron} = require("playwright");
const desktop = resolve(__dirname, "../../../apps/desktop");
const {createPageServer} = require(join(desktop, "dist/page-server"));
const {resolveDesktopTestUserData, assertDesktopUserData} = require(join(desktop, "test/auth-session-harness.cjs"));
const workspace = require("../../../packages/protocol/testdata/host-v1/http.json").complete.body;
const out = realpathSync(process.env.SKIFF_QA_DIR);
assert(out.startsWith(resolve(__dirname, "../../.runs") + sep));
assert.equal(process.argv.length, 2);

async function check(platform, width, theme, lang, chrome, historyOnly) {
  const app = platform === "electron", mobile = width < 768;
  const t = (zh, en) => lang === "zh" ? zh : en;
  const name = [platform, width, theme, lang].join("-");
  const first = t("本周计划", "Weekly plan"), second = historyOnly ? t(
    "秋季摄影作品整理与展陈记录，包含入选作品目录、场地分区、装裱尺寸、作者介绍、布展时间和现场灯光测试。各区域的照片按拍摄日期归档，另附志愿者排班、器材借用登记、展后回访记录和下次开放日的准备事项。",
    "Autumn photography collection and gallery layout with the full catalogue of prints and notes about lighting, framing and opening hours"
  ) : t("展览安排", "Exhibition");
  const draft = t("还没发出的消息", "Unsent notes");
  const planned = t("本周发布清单", "Weekly release checklist");
  const topics = t(["确认交付范围","核对文案","补充验收截图","检查移动端","同步进度","复核测试结果","整理发布说明","评估风险"],
    ["Confirm the scope","Review the copy","Capture screenshots","Check mobile layouts","Share progress","Verify tests","Write release notes","Assess risks"]);
  const sessions = [first, second].map((title, i) => {
    const date = new Date(Date.now() - i * 3600000).toISOString();
    return {id:i ? "d".repeat(32) : workspace.onboarding.first_session_id, bot_id:workspace.bots[0].id,
      title, user_id:"fixture", is_main:false, topic_status:"active", status:"idle", updated_at:date, last_message_at:date, unread_count:0,
      messages:(i ? [title] : topics).map((content, j) => ({id:"m-"+i+"-"+j, role:"user",
        content:(j+1)+". "+content, created_at:date}))};
  });
  const [active, other] = sessions;
  const main = {...active,id:"main",is_main:true,topic_status:null,title:"Main",messages:[]};
  const {bots,nodes} = structuredClone(workspace);
  if (historyOnly) {
    const source = {...bots[0], id:"e".repeat(32), kind:"member", name:t("城市影像档案馆志愿者工作小组与展陈设计团队","Photography archive and exhibition design team")};
    bots.push(source);
    nodes[0].host_bot_ids.push(source.id);
    other.source_bot_id = source.id;
    other.last_message_at = new Date(Date.now()-3*86400000).toISOString();
    sessions.push({...active, id:"f".repeat(32), title:"PhotoArchive".repeat(15), messages:[]},
      {...active, id:"a".repeat(32), title:t("设备清单","Equipment"), last_message_preview:t("三脚架与备用电池","Tripods and spare batteries"), messages:[]});
  }
  const clients = new Set(), unexpected = [];
  const server = createServer(async (req, res) => {
    const {pathname:path, searchParams} = new URL(req.url, "http://localhost");
    const send = (data, status = 200) => res.writeHead(status, {"Content-Type":"application/json", "Cache-Control":"no-store"}).end(JSON.stringify(data));
    if (path === "/oauth2/browser-session") return send({protocol_version:1, active:true});
    if (req.headers.authorization !== "Bearer synthetic") return send({}, 401);
    if (path === "/api/me") return send({subject:"fixture", user_id:"fixture"});
    if (path === "/notifications/stream") {
      clients.add(res);
      res.on("close", () => clients.delete(res));
      res.writeHead(200, {"Content-Type":"text/event-stream"});
      res.write('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n');
      return;
    }
    if (path === "/api/v1/bots/"+main.bot_id+"/topics")return send({main_session:main,items:sessions,has_more:false});
    if (path === "/api/v1/workspace/streams") return send({streams:[]});
    if (/^\/api\/v1\/(pc\/)?workspace(\/delta)?$/.test(path)) {
      if (searchParams.get("session_ids") === other.id)
        return send({host_schema_version:1, cursor:"next", session_ids:[other.id], sessions:[{...other, messages:[], changed_message_ids:[]}]});
      return send({...workspace, bots, nodes, sessions:[main,...sessions], tasks:[], skills:[], workers:[], schedules:[], connectors:[], notifications:[]});
    }
    if (req.method !== "GET" && /^\/api\/v1\/(sessions\/|bots\/.*\/chat)/.test(path) && !path.endsWith("/read")) {
      if (!server.emit("action", req, res, send)) unexpected.push(path);
      return;
    }
    send([]);
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const url = "http://127.0.0.1:" + server.address().port;
  const profile = app && resolveDesktopTestUserData();
  let browser, page, relay;
  try {
    if (app) {
      browser = await _electron.launch({executablePath:require(join(desktop,"node_modules/electron")),
        args:[desktop, "--user-data-dir="+profile.userData, "--use-mock-keychain"],
        env:{...process.env, SKIFF_WEB_URL:"", SKIFF_GATEWAY_URL:url, SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")}});
      await assertDesktopUserData(browser, profile.userData);
      page = await browser.firstWindow();
      await browser.evaluate(({BrowserWindow}, w) => BrowserWindow.getAllWindows()[0].setContentSize(w, 820), width);
      await page.waitForLoadState();
    } else {
      relay = createPageServer({webRoot:resolve(desktop,"../web/dist"), packaged:true, gateway:()=>url, proxyFor:async()=>undefined});
      browser = await chrome.newContext({viewport:{width,height:820}, hasTouch:mobile, serviceWorkers:"block"});
      page = await browser.newPage();
      await page.goto(await relay.pageURL());
    }
    page.setDefaultTimeout(5500);
    page.on("pageerror", error => unexpected.push(error.name));
    await page.emulateMedia({reducedMotion:"reduce"});
    await page.addInitScript(({theme,lang}) => {
      localStorage.setItem("skiff.theme",theme);
      localStorage.setItem("skiff.language",lang);
    }, {theme,lang});
    await page.evaluate(async app => {
      const login = {token:"synthetic", loginId:"fixture", email:"tester@example.test", expiresAt:Date.now()+900000};
      if (app) {
        const {baseUrl,clientId} = await window.skiffDesktop.serverSettings();
        await window.skiffDesktop.storeAuthSession({...login,gateway:baseUrl,clientId});
      } else localStorage.setItem("skiff.auth.session", JSON.stringify(login));
    }, app);
    await page.reload();
    const loc = selector => page.locator(selector);
    const button = (scope, label) => scope.getByRole("button", {name:label,exact:true});
    const dialog = loc("dialog.session-title-editor[open]");
    const edit = t("编辑话题标题","Edit topic title"), input = dialog.getByRole("textbox",{name:edit});
    const save = button(dialog,t("保存","Save")), generate = button(dialog,t("AI 生成标题","Generate with AI"));
    const stop = button(dialog,t("取消生成","Stop")), undo = button(dialog,t("撤销生成","Undo"));
    const row = title => loc('.sidebar-session-row[title="'+title+'"]');
    const tabs = loc(".session-tab-title"), composer = loc(".composer textarea");
    const heading = loc(".compact-chat-heading");
    const shot = async step => {
      assert(await page.evaluate(touch => [...document.querySelectorAll("dialog[open],dialog[open] button,.agent-menu,.edit-title-action")].every(el=>{
        const r = el.getBoundingClientRect();
        return !r.height || (r.left >= 0 && r.right <= innerWidth + 1 && r.top >= 0 && r.bottom <= innerHeight + 1 &&
          (!touch || el.tagName!=="BUTTON" || (r.width>=44 && r.height>=44)));
      }),mobile));
      if (historyOnly || process.env.SKIFF_QA_CASE==="all" || ["selected","conflict"].includes(step))
        await page.screenshot({path:join(out,name+"-"+step+".png"), animations:"disabled", scale:"css"});
    };
    async function request(click, session = active, title) {
      const [[req,res,send]] = await Promise.all([once(server,"action",{signal:AbortSignal.timeout(6500)}), click()]);
      assert.equal(req.url,"/api/v1/sessions/"+session.id+(title ? "/state" : "/title/generate"));
      assert.equal(req.method,title ? "PATCH" : "POST");
      assert.deepEqual(await new Response(req).json(), title ? {title} : {});
      return {send,res};
    }
    async function abort(action, step) {
      const {res} = await request(()=>generate.click());
      await stop.waitFor();
      assert(await save.isDisabled());
      if (step) await shot(step);
      await Promise.all([once(res,"close",{signal:AbortSignal.timeout(3000)}), action()]);
      assert(!res.writableEnded);
    }
    async function open(menu, title, photo) {
      await menu.click();
      await button(page,edit).waitFor();
      if (photo) await shot(photo);
      await button(page,edit).click();
      await input.waitFor();
      assert.equal(await input.inputValue(), title);
      assert(await input.evaluate(el=>document.activeElement===el && !el.selectionStart && el.selectionEnd===el.value.length));
      assert.equal(await input.evaluate(el=>getComputedStyle(el).borderWidth),"0px");
      assert(await save.isDisabled());
    }
    await loc('[data-auth-state="signed-in"]').waitFor();
    await loc(`html[data-theme="${theme}"]`).waitFor();
    assert.deepEqual(await page.evaluate(()=>[innerWidth,document.documentElement.dataset.theme,!!window.skiffDesktop?.isDesktop]),[width,theme,app]);
    if(!mobile)await row(second).click();
    await row(first).click();
    await composer.fill(draft);
    const details = loc(".bot-panel:visible");
    async function showTopics(){
      if(!await details.count())await button(page,t(mobile?"展开 派派详情":"展开派派详情","Expand Pai Details")).click();
      await button(details,t("话题","Topics")).click();
    }
    if (historyOnly) {
      await showTopics();
      const rows = details.locator(".all-session-row");
      const target = rows.filter({hasText:second}), more = target.locator(".topic-more");
      await target.locator(".session-source").waitFor();
      await rows.locator('.session-row[aria-current="true"] .draft-preview').waitFor();
      await page.mouse.move(0,0);
      await details.screenshot({path:join(out,name+"-history.png"),scale:"css"});
      const sizes = await rows.evaluateAll(items=>items.map(row=>{
        const el = sel=>row.querySelector(sel), rect = sel=>el(sel).getBoundingClientRect();
        const title = el("strong"), r = rect("strong"), icon = rect(".topic-more svg"), time = rect("time");
        return {height:row.offsetHeight, width:r.width, titleHeight:r.height, clipped:title.scrollWidth>title.clientWidth,
          ellipsis:getComputedStyle(title).textOverflow, offset:Math.abs(icon.y+icon.height/2-r.y-r.height/2),
          below:time.top>=r.bottom, fits:r.right<=rect(".topic-more").left && time.right<=row.getBoundingClientRect().right && time.width>=el("time").scrollWidth-1};
      }));
      console.log(name, await details.boundingBox(), sizes[1]);
      assert.deepEqual(sizes.map(s=>s.clipped),[false,true,true,false]);
      assert(sizes.every(s=>s.height===sizes[0].height && s.ellipsis==="ellipsis" && s.offset<=2 && s.below && s.fits));
      assert.deepEqual(await rows.locator("strong").allTextContents(),sessions.map(s=>s.title));
      const title = target.locator("strong");
      assert.equal(await title.getAttribute("title"),second);
      assert.equal(await target.locator("time").getAttribute("datetime"),other.last_message_at);
      assert.equal(await rows.nth(2).locator("small").count(),0);
      assert(await target.locator(".session-source").evaluate(el=>el.title===el.textContent && el.scrollWidth>el.clientWidth));
      await button(target,t("打开话题 ","Open topic ")+second).waitFor();
      if (mobile) {
        const box = await more.boundingBox();
        assert(box.width>=44 && box.height>=44);
        await more.tap();
      } else {
        await title.hover();
        assert(await title.evaluate(el=>el.matches(":hover")));
        await target.locator(".session-row").focus();
        await page.keyboard.press("Tab");
        assert(await more.evaluate(el=>el.matches(":focus-visible")));
        await page.keyboard.press("Enter");
      }
      await button(page,edit).waitFor();
      await shot("history-menu");
      await page.keyboard.press("Escape");
      await loc(".agent-menu").waitFor({state:"hidden"});
      assert.equal(await loc(".bot-workspace").getAttribute("data-session-id"),active.id);
      assert(await more.evaluate(el=>el===document.activeElement));
      if (mobile) await title.tap();
      else await title.click();
      await loc('.bot-workspace[data-session-id="'+other.id+'"]').waitFor();
      assert.deepEqual(unexpected,[]);
      console.log("PASS",name,"history");
      return;
    }
    const scroll = await loc(".chat-scroll").evaluate(el=>{el.scrollTop=65;return el.scrollTop;});
    assert(scroll>0);
    const checkReading=async()=>{
      await loc(".session-tab.active").filter({hasText:first}).waitFor();
      assert.equal(await composer.inputValue(),draft);
      assert.equal(await loc(".chat-scroll").evaluate(el=>el.scrollTop),scroll);
    };
    await tabs.first().click();
    await tabs.filter({hasText:first}).click();
    await checkReading();
    if(mobile){
      await page.setViewportSize({width:820,height:820});
      await loc(".rail").waitFor();
      await shot("expanded");
      await page.setViewportSize({width,height:820});
      await heading.waitFor();
      await checkReading();
      await loc(".session-tab.active .session-tab-select").click({button:"right"});
      await loc(".agent-menu .session-tab-close").tap();
      await loc(".mobile-list-button").tap();
      await row(first).tap();
      await checkReading();
      await shot("reopened");
    }
    async function hideTopics(){
      if(await details.locator(".panel-close").isVisible())await details.locator(".panel-close").click();
      else await button(page,t("收起派派详情","Collapse Pai Details")).click();
    }
    assert.equal(await heading.locator(".session-more").count(),0);
    await showTopics();
    const current = details.locator(".all-session-row.selected .topic-more");
    await open(current,first, lang==="zh" ? "menu" : null);
    if (lang==="zh") await shot("selected");
    await input.fill("👩‍💻".repeat(20)+"1");
    assert(await save.isDisabled());
    await input.fill("👩‍💻".repeat(20));
    assert(await save.isEnabled());
    await input.fill(first+" …");
    await abort(()=>page.keyboard.press("Escape"), lang==="en" ? "generating" : null);
    await abort(()=>stop.click());
    await abort(()=>input.fill(planned));
    assert.equal(await input.inputValue(), planned);
    await abort(()=>button(dialog,t("取消","Cancel")).click());
    await dialog.waitFor({state:"hidden"});
    await open(current,first);
    const candidate = t("本周发布计划","Release plan");
    (await request(()=>generate.click())).send({title:candidate});
    await undo.waitFor();
    assert.equal(await input.inputValue(),candidate);
    await input.fill(planned);
    (await request(()=>button(dialog,t("重新生成","Regenerate")).click())).send({title:candidate});
    await undo.waitFor();
    if (lang==="en") await shot("candidate");
    if (mobile) {
      // WebKit keyboards can pan the visual viewport without resizing the layout viewport.
      await page.evaluate(()=>{
        Object.defineProperties(visualViewport,{
          height:{configurable:true,value:320}, offsetTop:{configurable:true,value:36}
        });
        visualViewport.dispatchEvent(new Event("resize"));
      });
      assert(await dialog.evaluate(el=>{
        const rect=el.getBoundingClientRect();
        return rect.top>=36 && rect.bottom<=356 && el.scrollWidth===el.clientWidth && el.scrollHeight===el.clientHeight;
      }));
      await page.evaluate(()=>{
        delete visualViewport.height;
        delete visualViewport.offsetTop;
        visualViewport.dispatchEvent(new Event("resize"));
      });
    }
    await undo.click();
    assert.equal(await input.inputValue(),planned);
    (await request(()=>generate.click())).send({code:"INSUFFICIENT_CONTEXT",error:"private-diagnostic"},422);
    await dialog.getByText(/对话内容还不够|Not enough conversation/).waitFor();
    assert.equal(await input.inputValue(),planned);
    assert(!(await dialog.innerText()).includes("private-diagnostic"));
    if (lang==="zh") await shot("error");
    if (!mobile) assert.deepEqual(await tabs.allTextContents(),[t("主会话","Main"),first,second]);
    await input.fill("  "+planned+"  ");
    (await request(()=>save.click(),active,planned)).send({code:"SESSION_ACCESS_DENIED",error:"private-diagnostic"},403);
    await dialog.getByText(/无权编辑|permission to edit/).waitFor();
    assert.equal(await input.inputValue(),"  "+planned+"  ");
    await input.fill(planned+"!");
    assert(await generate.isDisabled() && await save.isDisabled());
    await page.keyboard.press("Escape");
    await open(current,first);
    await input.fill("  "+planned+"  ");
    const result = await request(()=>input.press("Enter"),active,planned);
    await input.press("Enter");
    result.send({...active,title:planned, updated_at:new Date().toISOString(),messages:[]});
    active.title=planned;
    await dialog.waitFor({state:"hidden"});
    await hideTopics();
    await tabs.filter({hasText:planned}).waitFor();
    assert.equal(await composer.inputValue(),draft);
    assert.equal(await loc(".user-message").count(),active.messages.length);
    assert.equal(await loc(".chat-scroll").evaluate(el=>el.scrollTop),scroll);
    if (mobile) await loc(".mobile-list-button").click();
    else {
      await tabs.filter({hasText:planned}).click({button:"right"});
      await button(page,edit).click();
      assert.equal(await input.inputValue(),planned);
      await page.keyboard.press("Escape");
    }
    const rowMenu=loc(".sidebar-session-entry").filter({has:row(second)}).locator(".session-more");
    if (mobile) {
      await row(second).waitFor();
      assert(!await rowMenu.isVisible());
      await row(planned).click();
    } else {
      await row(second).hover();
      await open(rowMenu,second,lang==="en" ? "menu" : null);
      await page.keyboard.press("Escape");
    }
    assert.equal(await loc(".bot-workspace").getAttribute("data-session-id"),active.id);
    await showTopics();
    const history = details.locator(".all-session-row").filter({hasText:second});
    await history.hover();
    await open(history.locator(".topic-more"),second,mobile && lang==="en" ? "menu" : null);
    await input.fill(candidate);
    const stale = await request(()=>save.click(),other,candidate);
    const receipt = {...other,title:candidate,updated_at:new Date().toISOString()};
    const changed = t("异地更新的标题","Changed elsewhere");
    other.title=changed;
    other.updated_at=new Date().toISOString();
    const event={type:"session.updated",event_id:"2",resource_type:"session",resource_id:other.id,user_id:"fixture",payload:{operation:"update",bot_id:other.bot_id}};
    const delta=page.waitForRequest(r=>r.url().includes("/workspace/delta?") && new URL(r.url()).searchParams.get("session_ids")===other.id);
    assert(clients.size);
    for (const client of clients) client.write("event: session.updated\ndata: "+JSON.stringify(event)+"\n\n");
    await delta;
    await dialog.getByText(changed,{exact:true}).waitFor();
    stale.send(receipt);
    const overwrite = button(dialog,t("覆盖","Overwrite"));
    await overwrite.waitFor();
    assert.equal(await input.inputValue(),candidate);
    assert((await dialog.innerText()).includes(changed));
    assert.doesNotMatch(await dialog.innerText(),/保存失败|Couldn.t save/);
    await input.press("Enter");
    await shot("conflict");
    const override = await request(()=>overwrite.click(),other,candidate);
    other.title=candidate;
    override.send({...other,updated_at:new Date().toISOString()});
    await dialog.waitFor({state:"hidden"});
    assert.deepEqual(await details.locator(".history-title strong").allTextContents(),[planned,candidate]);
    assert.equal(await loc(".bot-workspace").getAttribute("data-session-id"),active.id);
    await hideTopics();
    assert.deepEqual(await tabs.allTextContents(),[t("主会话","Main"),...(mobile?[candidate,planned]:[planned,candidate])]);
    if (!mobile) await row(candidate).waitFor();
    assert.equal(await composer.inputValue(),draft);
    assert.equal(await button(heading,t("新建会话","New chat")).count(),0);
    if (mobile) await loc(".mobile-list-button").click();
    await loc(".sidebar-pai-main").first().click();
    await loc('.bot-workspace[data-session-id="main"]').waitFor();
    assert.equal(await heading.locator(".session-more").count(),0);
    await tabs.filter({hasText:planned}).click();
    await showTopics();
    await open(current,planned);
    await abort(()=>page.evaluate(async ()=>{
      if (window.skiffDesktop) return window.skiffDesktop.clearAuthSession();
      const key="skiff.auth.session", oldValue=localStorage.getItem(key);
      localStorage.removeItem(key);
      window.dispatchEvent(new StorageEvent("storage",{key,oldValue}));
    }));
    await dialog.waitFor({state:"hidden"});
    await loc('[data-auth-state="signed-out"]').waitFor();
    assert.deepEqual(unexpected,[]);
    console.log("PASS", name);
  } catch (error) {
    await page?.screenshot({path:join(out,name+"-failed.png"), timeout:2000}).catch(()=>{});
    throw error;
  } finally {
    await browser?.close();
    relay?.close();
    if (profile) profile.cleanup();
    server.closeAllConnections();
    server.close();
  }
}

(async()=>{
  const cases = [
    ["chrome",1360,"light","zh"], ["chrome",1360,"dark","en"],
    ["chrome",360,"light","zh"], ["chrome",360,"dark","en"],
    ["electron",1360,"light","zh"], ["electron",1040,"dark","en"],
  ];
  const selected = selectCases([...cases, ...cases.map(row=>[...row,"history"])]);
  let chrome;
  try {
    for (const [platform,width,theme,lang,history] of selected) {
      if (platform==="chrome") chrome ??= await chromium.launch({channel:"chrome"});
      await check(platform,width,theme,lang,chrome,history);
    }
  } finally { await chrome?.close(); }
})().catch(error=>{console.error(error);process.exitCode=1;});

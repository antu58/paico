// Production web build and Electron preload. No external services, request traces or real credentials.
const assert = require("node:assert/strict");
const run = require("./local-setup.audit.cjs");
const { complete } = require("../../../packages/protocol/testdata/host-v1/http.json");
const { events } = require("../../../packages/protocol/testdata/host-v1/sse.json");

// Keep the synthetic write inside the renderer. Only verbs and pass/fail cross the test bridge.
function install(ready) {
  const request = window.fetch;
  const qa = window.qa = { calls: [], valid: true };
  let row;
  window.fetch = async (url, options = {}) => {
    const { origin, pathname, search } = new URL(url, location.href);
    if (pathname === "/notifications/stream") {
      return new Response(new ReadableStream({ start(stream) {
        const emit = (type, data) => stream.enqueue(new TextEncoder().encode("event: " + type + "\ndata: " + JSON.stringify(data) + "\n\n"));
        qa.update = () => emit("node.updated", { type:"node.updated", user_id:"a".repeat(32), event_id:crypto.randomUUID(), resource_id:"node-mac", payload:{} });
        emit("ready", ready);
      }}), { headers: { "Content-Type":"text/event-stream" } });
    }
    if (!pathname.includes("/secrets")) return request(url, options);
    const method = options.method || "GET";
    qa.calls.push(method);
    qa.valid &&= origin === location.origin && !search && options.redirect === "error" && options.cache === "no-store" &&
      new Headers(options.headers).has("Authorization") && pathname === "/api/v1/nodes/node-mac/secrets" + (method === "GET" ? "" : "/MY_API_KEY");
    if (method === "GET") return Response.json({node_id:"node-mac", online:true, secrets:row ? [row] : []});
    if (method === "DELETE") {
      row = undefined;
      return new Response(null, { status:204 });
    }
    const body = JSON.parse(options.body);
    qa.valid &&= method === "PUT" && Object.keys(body).sort().join() === (row ? "description,value" : "create_only,description,value") &&
      body.create_only === (row ? undefined : true) &&
      /^  invalid-[a-f0-9-]{36}  $/.test(body.value);
    if (qa.fail) return Response.json({message:"upstream-private"}, {status:503});
    row = {name:"MY_API_KEY", description:body.description, updated_at:new Date().toISOString()};
    return Response.json(row);
  };
}

async function audit({ page, open, shot }, platform, theme) {
  const lang = process.env.DEVICE_LANG || (theme === "light" ? "zh" : "en");
  assert(["zh","en"].includes(lang));
  const zh = lang === "zh";
  const mobile = platform === "phone";
  const width = {chrome:1280, phone:375, tablet:920, electron:1200}[platform];
  const t = (a,b) => zh ? a : b;
  const label = [lang,theme,width].join("-");
  let mac, state;
  await page.route("**/sessions/*/messages?*",route=>route.fulfill({json:{items:[],has_more:false}}));
  await page.route("**/bots/*/connectors",route=>route.fulfill({json:[]}));
  await page.addInitScript(install,events[0].data);
  await open("a".repeat(32),"history",lang,width,theme,(node,workspace) => {
    mac = node;
    state = workspace;
    const id = node.node_id;
    Object.assign(node,complete.body.nodes[0],{node_id:id, name:t("书房电脑","Studio Mac")});
    Object.assign(state,{cursor:complete.body.cursor,host_schema_version:1,bots:[{...complete.body.bots[0],host_node_id:id}],
      onboarding:{...complete.body.onboarding,setup_host_node_id:id,configured_host_node_ids:[id],ready_host_node_ids:[id]}});
    Object.assign(state.sessions[0],{id:state.onboarding.first_session_id,bot_id:state.onboarding.first_bot_id});
  });
  const nav = page.locator(".rail:visible,.mobile-nav:visible");
  const button = (root,name) => root.getByRole("button",{name,exact:true});
  const photo = async name => {
    if (!await page.locator("dialog[open]").count() && await page.locator(".device-secrets").count())
      await page.locator(".device-secrets").scrollIntoViewIfNeeded();
    await page.mouse.move(1,1);
    await page.locator(".toast-close").evaluateAll(items=>items.forEach(el=>el.click()));
    await page.evaluate(()=>Promise.all(document.getAnimations().filter(a=>a.effect?.getComputedTiming().endTime<1000)
      .map(a=>a.finished.catch(()=>{}))));
    assert(await page.evaluate(()=> !/invalid-|upstream-private/.test([document.body.innerHTML,location.href,
      JSON.stringify(localStorage),JSON.stringify(sessionStorage)].join()) &&
      [...document.querySelectorAll("dialog[open],.device-secrets")].every(el=>{
        const r=el.getBoundingClientRect();
        return r.left>=-1 && r.right<=innerWidth+1 && el.scrollWidth<=el.clientWidth+1 &&
          (!el.open || r.top>=-1 && r.bottom<=innerHeight+1);
      })));
    if(process.env.DEVICE_CASE==="all" || ["masked","delete"].includes(name)) await shot(label+"-"+name);
  };
  const calls = () => page.evaluate(()=>window.qa.calls);
  if (mobile) {
    await button(nav,t("我的","Me")).click();
    assert.deepEqual(await page.locator(".profile-link").allInnerTexts(),t(["技能","MCP 服务"],["Skills","MCP servers"]));
    await photo("profile");
  } else {
    await page.locator(".account-button").click();
    assert.deepEqual(await page.locator(".account-options button").allTextContents(),
      t(["账号中心","设置","退出登录"],["Account Center","Settings","Sign out"]));
    await photo("account");
    await page.keyboard.press("Escape");
  }
  await page.route("**/api/v1/mcp-servers",route=>route.fulfill({json:[]}));
  await button(page,t("MCP 服务","MCP servers")).click();
  const mcp = page.locator("dialog.mcp-dialog");
  await button(page,t("添加服务","Add server")).click();
  await button(mcp,t("添加认证头","Add header")).click();
  await mcp.locator("input[type=password]").waitFor();
  await page.keyboard.press("Escape");
  await mcp.waitFor({state:"hidden"});
  assert.deepEqual(await calls(),[]);
  await button(nav,t("设备","Devices")).click();
  await page.locator(".device-node-card:visible").first().click();
  const section = page.locator(".device-secrets");
  const add = button(section,t("添加环境变量","Add environment variable"));
  const help = button(section,t("环境变量使用说明","About environment variables"));
  const dialog = page.locator("dialog[open]");
  const confirm = button(dialog,/^(确认|Confirm)/);
  const password = dialog.locator("input[type=password]");
  const fill = () => password.evaluate(el=>{
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value").set.call(el,"  invalid-"+crypto.randomUUID()+"  ");
    el.dispatchEvent(new Event("input",{bubbles:true}));
  });
  const variable = dialog.getByPlaceholder("MY_API_KEY");
  const key = section.getByText("MY_API_KEY",{exact:true});
  async function compact() {
    await add.waitFor();
    assert(await add.isEnabled());
    assert.equal(await add.innerText(),"");
    assert.equal(await add.locator("svg").count(),1);
    assert.equal(await section.getByRole("button").count(),2);
    assert.equal(await section.locator(":scope > :not(.section-heading)").count(),0);
    const [group,info,action]=await Promise.all([section,help,add].map(el=>el.boundingBox()));
    assert(group.height<=46 && action.width>=44 && action.height>=44);
    assert(info.x+info.width<=action.x && Math.abs(info.y+info.height/2-action.y-action.height/2)<1);
    if (mobile || platform==="tablet") assert(info.width>=44 && info.height>=44);
    assert(await section.evaluate(el=>getComputedStyle(el).borderBottomWidth==="0px" && getComputedStyle(el).borderTopWidth==="1px"));
    console.log("compact",platform,label,group);
  }
  async function holdGrant() {
    let release;
    const held = new Promise(done=>{release=done;});
    await page.route("**/workspace/delta?*",async route=>{await held;await route.fallback();},{times:1});
    const response=page.waitForResponse(r=>r.url().includes("/workspace/delta"));
    await Promise.all([page.waitForRequest(r=>r.url().includes("/workspace/delta")),page.evaluate(()=>window.qa.update())]);
    return async()=>{release();await response;await page.waitForTimeout(120);};
  }
  await compact();
  if (mobile) {
    const release=await holdGrant();
    await compact();
    const box=await add.boundingBox();
    await page.touchscreen.tap(box.x+box.width/2,box.y+box.height/2);
    assert.equal(await dialog.count(),0);
    await photo("pending-empty");
    await release();
    await compact();
  }
  assert.equal(await section.locator("h3").innerText(),t("环境变量","Environment Variables"));
  assert.doesNotMatch(await section.innerText(),/API Key|API keys/);
  await help.click();
  await page.getByText(t("可添加 API Key、令牌等。值仅在这台设备上加密保存，执行任务时安全注入，不在云端存储。",
    "Add API keys or tokens. Values are encrypted on this device, injected securely when tasks run, and never stored in the cloud."),{exact:true}).waitFor();
  assert.equal(await password.count(),0);
  const popup=await page.locator(".agent-help-popup").boundingBox();
  assert(popup.x>=0 && popup.y>=0 && popup.x+popup.width<=width && popup.y+popup.height<=page.viewportSize().height);
  await photo("help");
  await page.keyboard.press("Escape");
  await page.locator(".agent-help-popup").waitFor({state:"hidden"});
  await photo("empty");
  await add.press("Enter");
  await variable.waitFor();
  assert.equal(await page.locator(".agent-help-popup").count(),0);
  await photo("add");
  await button(dialog,t("取消","Cancel")).click();
  await dialog.waitFor({state:"hidden"});
  assert.deepEqual(await calls(),["GET"]);
  await add.click();
  await variable.fill("1BAD");
  await fill();
  assert(await confirm.isDisabled());
  await variable.fill("MY_API_KEY");
  const description = t("同步开发资料","Sync development files");
  await dialog.locator("input:not([type=password]):not([placeholder=MY_API_KEY])").fill(description);
  assert(await password.evaluate(el=>el.autocomplete==="new-password" || el.autocomplete==="off"));
  assert((await dialog.innerText()).includes(mac.name));
  await photo("masked");
  await confirm.dblclick();
  await key.waitFor();
  assert.equal(await add.innerText(),"");
  await section.getByText(description).waitFor();
  assert.deepEqual(await calls(),["GET","PUT"]);
  await photo("list");
  // Pending host confirmation keeps metadata visible, but grants no live access.
  const y = (await key.boundingBox()).y;
  await add.click();
  await variable.fill("STAGED");
  await fill();
  const resume=await holdGrant();
  assert.equal(await section.locator("button:disabled").count(),0);
  assert(Math.abs((await key.boundingBox()).y-y)<=1,"metadata moved during confirmation");
  assert(await confirm.isEnabled());
  await confirm.click();
  assert.deepEqual(await calls(),["GET","PUT"]);
  await resume();
  assert(await confirm.isEnabled());
  await page.keyboard.press("Escape");
  assert.deepEqual(await calls(),["GET","PUT"]);
  await add.click();
  await variable.fill("MY_API_KEY");
  await fill();
  assert(await confirm.isDisabled());
  await page.keyboard.press("Escape");
  const update = button(section,/更新|Update/);
  await update.click();
  assert(await password.evaluate(el=>!el.value));
  await password.fill("   ");
  assert(await confirm.isDisabled());
  await fill();
  await page.evaluate(()=>window.qa.fail=true);
  await confirm.click();
  await page.locator('[role=alert]').first().waitFor();
  assert(await page.evaluate(()=> !document.querySelector("input[type=password]")?.value && !document.body.innerText.includes("upstream-private")));
  await page.keyboard.press("Escape");
  await page.evaluate(()=>window.qa.fail=false);
  await update.click();
  await fill();
  await dialog.locator("input:not([type=password]):enabled").fill("LongText".repeat(12));
  await confirm.click();
  await section.getByText("LongText".repeat(12)).waitFor();
  await photo("long");
  const remove = button(section,/删除|Delete/);
  await remove.click();
  assert((await dialog.innerText()).includes(mac.name) && (await dialog.innerText()).includes("MY_API_KEY"));
  await photo("delete");
  await page.keyboard.press("Escape");
  assert.deepEqual(await calls(),["GET","PUT","PUT","PUT"]);
  await remove.click();
  await confirm.click();
  await key.waitFor({state:"hidden"});
  assert.deepEqual(await calls(),["GET","PUT","PUT","PUT","DELETE"]);
  await compact();
  await photo("deleted");
  await add.click();
  await fill();
  Object.assign(mac,{online:false,host_ready:false});
  state.onboarding.ready_host_node_ids=[];
  Object.assign(state.bots[0],{online:false,host_online:false,availability:"host_offline",effective_chat:null});
  await page.evaluate(()=>window.qa.update());
  await page.locator(".device-notice").filter({hasText:t("这台设备已离线","This device is offline")}).waitFor();
  assert.equal(await section.count(),0);
  assert.deepEqual(await calls(),["GET","PUT","PUT","PUT","DELETE"]);
  assert.equal(await password.count(),0);
  assert(await page.evaluate(()=>window.qa.valid));
  await photo("offline");
  console.log("PASS",platform,label);
}

(async()=>{
  const cases = ["chrome","phone","tablet","electron"].flatMap(platform=>["light","dark"].map(theme=>platform+"-"+theme));
  const selected = process.env.DEVICE_CASE;
  assert(selected==="all" || cases.includes(selected),"Select DEVICE_CASE=phone-dark or all");
  for (const name of selected==="all" ? cases : [selected]) {
    const [platform,theme] = name.split("-");
    await run(platform,false,ctx=>audit(ctx,platform,theme),platform==="phone"||platform==="tablet");
  }
})().catch(error=>{console.error(error);process.exitCode=1;});

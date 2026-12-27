// One panel action on the isolated preview. Manage uses Web, the native rendering checks use Electron.
const full=process.env.SKIFF_QA_CASE==="all";
const cases=require("../../shared/browser.cjs").selectCases(
  [["web",1440],["web",1024],["darwin",1440],["win32",1440]].flatMap(([platform,width])=>
    ["light","dark"].flatMap(theme=>(full?["all"]:platform==="web"?["topics","manage"]:["topics"])
      .map(scene=>({platform,width,theme,scene})))),
  x=>[x.platform,x.width,x.theme].join("-")+"/"+x.scene);
module.exports = async (page) => {
  const url = page.url(), output = process.env.SKIFF_QA_DIR;
  const results = [], errors = [];
  const assert = (ok, message) => { if (!ok) throw Error(message); };
  const button = (scope, name) => scope.getByRole("button", {name, exact:true});
  const panel = p => p.locator(".bot-workspace > .bot-panel");
  const shell = p => p.locator(".app-shell");
  const settle = p => p.evaluate(async () => {
    await document.fonts.ready;
    await Promise.allSettled(document.getAnimations()
      .filter(a => a.effect?.getTiming().iterations !== Infinity).map(a => a.finished));
  });
  const chatGeometry = p => p.evaluate(() => {
    const rect = selector => {
      const {x,y,width,height} = document.querySelector(selector).getBoundingClientRect();
      return {x,y,width,height};
    };
    return {chat:rect(".chat-area"), inner:rect(".chat-inner"), composer:rect(".composer")};
  });
  const sameChat = async (p, before) => {
    const after = await chatGeometry(p);
    assert(JSON.stringify(before) === JSON.stringify(after), "Chat geometry changed: " + JSON.stringify({before,after}));
  };
  const shot = async (p, name) => {
    await settle(p);
    assert(await p.evaluate(() => document.documentElement.scrollWidth === innerWidth), "Horizontal overflow");
    await p.mouse.move(500, 100);
    await p.screenshot({path:output + "/" + name + ".png"});
  };
  async function fixture(p, platform, theme) {
    await p.addInitScript(({platform,theme}) => {
      localStorage.setItem("skiff.language", "zh");
      localStorage.setItem("skiff.theme", theme);
      if (platform !== "web") {
        const left = platform === "darwin";
        window.skiffDesktop = {
          isDesktop:true, hostname:"Fixture",
          windowChrome:{platform,immersive:true,controlsSide:left?"left":"right",titleBarHeight:44,insetLeft:left?80:0,insetRight:0,customWindowControls:!left},
          serverSettings:async()=>({baseUrl:location.origin,clientId:"panel-audit",proxyMode:"direct",proxyUrl:""}),
          runnerStatus:async()=>({running:false,configured:false}),
          setTitleBarTheme:async()=>{}, isWindowMaximized:async()=>false,
        };
      }
    }, {platform,theme});
    p.setDefaultTimeout(5000);
    await p.goto(url);
    await p.waitForFunction(() => localStorage.getItem("skiff.preview.v2"));
    await p.evaluate(() => {
      const state = JSON.parse(localStorage.getItem("skiff.preview.v2")), date = new Date().toISOString();
      state.workers = [];
      state.sessions = ["接口联调", "方案确认", "项目计划", "测试报告"].map((title,i) => ({
        session_id:"panel-audit-"+i, bot_id:"bot-orange", title,
        updated_at:date,last_message_at:date,last_message_preview:"进度已同步。",
        status:i===1?"running":"idle",needs_you:i===2,has_unread:false,unread_count:0,
        messages:[
          {message_id:"user-"+i,role:"user",content:"请同步一下"+title+"的进度。",created_at:date},
          {message_id:"assistant-"+i,role:"assistant",content:"已经整理好当前进度。\n\n- 接口字段已确认\n- 正在补充测试覆盖\n- 下一步提交验收结果",created_at:date},
        ],
      }));
      localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    });
    await p.reload();
    await p.locator(".sidebar-pai-main").filter({hasText:"开发派派"}).click();
    await p.locator('.session-row[title="接口联调"]').click();
    await p.locator(".composer").waitFor();
  }
  for (const {platform,width,theme,scene} of cases) {
    const name = theme+"-"+platform+"-"+width, height = 900;
    const context = await page.context().browser().newContext({viewport:{width,height},serviceWorkers:"block"});
    const p = await context.newPage();
    p.on("pageerror", e => errors.push(name+": "+e.message));
    p.on("console", m => {if (m.type()==="error") errors.push(name+": "+m.text());});
    try {
      await fixture(p,platform,theme);
      const web = platform === "web", details = panel(p);
      const toggle = name => button(shell(p), name + "派派详情").click();
      assert(await details.isVisible() === !web, "Wrong initial panel state");
      if (!web) await toggle("收起");
      await settle(p);
      const before = await chatGeometry(p);
      if(full)await shot(p,name+"-closed");
      await toggle("展开");
      await details.waitFor();
      await settle(p);
      const bounds = await details.boundingBox(), inset = web ? 16 : 20;
      const {chat,composer} = await chatGeometry(p);
      assert(bounds.y === (web ? 16 : 44) && bounds.x + bounds.width === width-inset &&
        bounds.y + bounds.height === height-inset, "Inline panel bounds: "+JSON.stringify(bounds));
      assert(chat.width + bounds.width + inset === before.chat.width && chat.x + chat.width === bounds.x &&
        composer.x + composer.width <= bounds.x, "Details overlap chat or composer");
      assert(!await p.locator("dialog[open],html[data-modal-open],.bot-panel .panel-close").count(), "Modal details");
      if(scene!=="manage"){
        await button(details,"话题").click();
        await shot(p,name+"-sessions");
        await details.locator(".all-session-row").nth(3).waitFor();
        assert(await details.locator(".all-session-row").count()===4,"Missing history rows");
        assert(await details.locator(".topic-more").count()===4,"Missing topic controls");
        await p.locator(".composer textarea").click();
        await p.keyboard.press("Escape");
        assert(await details.isVisible(), "Chat interaction dismissed details");
        await toggle("收起");
        await details.waitFor({state:"detached"});
        await sameChat(p,before);
        await toggle("展开");
        assert(await button(details,"信息").getAttribute("aria-pressed")==="true","Reopen should select Info");
      }
      const title = details.locator(".member-profile-heading strong");
      assert(await title.innerText()==="开发派派", "Wrong member");
      if(scene!=="manage")await shot(p,name+"-info");
      if (web && scene!=="topics") {
        async function onTop(modal) {
          await modal.waitFor(); await settle(p);
          assert(await modal.evaluate(el=>{
            const r=el.getBoundingClientRect();
            return el.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2));
          }), "Nested modal is not topmost");
        }
        await button(details,"添加技能").click();
        const skills = p.locator("dialog.skill-picker-modal[open]");
        await onTop(skills);
        await shot(p,name+"-skills");
        await p.keyboard.press("Escape");
        await skills.waitFor({state:"detached"});
        assert(await details.isVisible(), "Escape closed details");
        const more = button(details,"派派更多操作");
        await more.click();
        await button(p.locator(".agent-menu"),"删除").click();
        const deletion = p.locator("dialog.member-delete-modal[open]");
        await onTop(deletion);
        assert(await button(deletion,"删除").isDisabled(), "Deletion lacks confirmation");
        await shot(p,name+"-delete");
        await button(deletion,"取消").click();
        assert(await details.isVisible(), "Details lost after cancelling deletion");
        await more.click();
        await button(p.locator(".agent-menu"),"修改名称").click();
        const rename = p.getByRole("dialog",{name:"修改名称"});
        await rename.getByRole("textbox").fill("开发派派-验收");
        await button(rename,"保存").click();
        await title.filter({hasText:"开发派派-验收"}).waitFor();
      }
      results.push(name+": PASS, inline panel "+bounds.width+"px, chat "+before.chat.width+"→"+chat.width+"px");
    } finally { await context.close(); }
  }
  assert(errors.length===0,"Browser errors: "+errors.join(" | "));
  return results.join("\n")+"\nPASS: "+await page.evaluate(()=>navigator.userAgent);
}

// Run against an isolated, production preview in real Headless Chrome:
// VITE_MODE=preview npm run build && npm run preview -- --port 49387


// SKIFF_QA_URL=<loopback preview> python3 tests/run.py ui/members/web-member-drawer.audit.js
module.exports = async (page) => {
  const url = page.url(), output = process.env.SKIFF_QA_DIR;
  const results = [], errors = [];
  const assert = (ok, message) => { if (!ok) throw Error(message); };
  const button = (scope, name) => scope.getByRole("button", {name, exact:true});
  const panel = p => p.locator(".bot-panel");
  const drawer = p => p.locator("dialog.web-member-drawer[open]");
  const titlebar = p => p.locator(".workspace-titlebar");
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
          windowChrome:{platform,immersive:true,controlsSide:left?"left":"right",titleBarHeight:42,insetLeft:left?80:0,insetRight:0,customWindowControls:!left},
          serverSettings:async()=>({baseUrl:location.origin,clientId:"drawer-audit",proxyMode:"direct",proxyUrl:""}),
          runnerStatus:async()=>({running:false,configured:false}),
          setTitleBarTheme:async()=>{}, isWindowMaximized:async()=>false,
        };
      }
    }, {platform,theme});
    await p.goto(url);
    await button(titlebar(p), "新建会话").click();
    await p.waitForFunction(() => localStorage.getItem("skiff.preview.v2"));
    await p.evaluate(() => {
      const state = JSON.parse(localStorage.getItem("skiff.preview.v2")), date = new Date().toISOString();
      state.workers = [];
      state.sessions = ["接口联调", "方案确认", "项目计划", "测试报告"].map((title,i) => ({
        session_id:"drawer-audit-"+i, bot_id:"bot-orange", title,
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
  for (const theme of ["light","dark"]) for (const [platform,width] of [["web",1440],["web",1024],["darwin",1440],["win32",1440]]) {
    const name = theme+"-"+platform+"-"+width, height = 900;
    const context = await page.context().browser().newContext({viewport:{width,height},serviceWorkers:"block"});
    const p = await context.newPage();
    p.on("pageerror", e => errors.push(name+": "+e.message));
    p.on("console", m => {if (m.type()==="error") errors.push(name+": "+m.text());});
    try {
      await fixture(p,platform,theme);
      if (platform === "web") {
        assert(await panel(p).count()===0, "Member drawer initially open");
        const before = await chatGeometry(p);
        const trigger = button(titlebar(p), "展开派派详情");
        await shot(p,name+"-closed");
        const triggerBox = await trigger.boundingBox();
        assert(triggerBox, "Missing titlebar trigger");
        const open = async () => {
          await trigger.click();
          await drawer(p).waitFor();
          await settle(p);
          const g = await drawer(p).evaluate(el => {
            const r=el.getBoundingClientRect(), s=getComputedStyle(el);
            return {x:r.x,y:r.y,right:r.right,bottom:r.bottom,width:r.width,
              border:s.borderLeftWidth,shadow:s.boxShadow,backdrop:getComputedStyle(el,"::backdrop").backgroundColor};
          });
          assert(g.y===0&&g.right===width&&g.bottom===height&&g.width>0&&g.border==="1px"&&g.shadow!=="none", "Drawer bounds or finish: "+JSON.stringify(g));
          assert(await p.locator(".bot-workspace > .bot-panel").count()===0, "Drawer inside chat row");
          await sameChat(p,before);
          return g;
        };
        const closed = async () => {
          await drawer(p).waitFor({state:"detached"});
          await sameChat(p,before);
          assert(await p.locator("html").getAttribute("data-modal-open")===null, "Stale scroll lock");
        };
        const g = await open();
        await button(panel(p),"会话记录").click();
        await shot(p,name+"-sessions");
        assert(await panel(p).locator(".all-session-row").count()===4,"Missing history rows");
        assert(await panel(p).locator(".session-delete svg.lucide-trash2").count()===4,"Missing row delete controls");
        await p.mouse.click(100,300); await closed();
        await open(); await p.keyboard.press("Escape"); await closed();
        await open(); await button(panel(p),"折叠派派详情").click(); await closed();
        await open();
        // The drawer close control replaces the covered opener at the exact
        // same screen location; clicking the original target again closes it.
        await p.mouse.click(triggerBox.x+triggerBox.width/2,triggerBox.y+triggerBox.height/2); await closed();
        await open();
        await button(panel(p),"信息").click();
        assert(await panel(p).locator(".member-avatar-field input").inputValue()==="开发派派","Wrong member");
        await shot(p,name+"-info");
        await button(panel(p),"添加技能").click();
        const skills = p.locator("dialog.skill-picker-modal[open]");
        await skills.waitFor(); await settle(p);
        async function onTop(modal) {
          assert(await modal.evaluate(el=>{
            const r=el.getBoundingClientRect(), target=document.elementFromPoint(r.x+r.width/2,r.y+r.height/2);
            const drawer=document.querySelector(".web-member-drawer");
            const d=drawer.getBoundingClientRect();
            return el.contains(target) && !drawer.contains(document.elementFromPoint(d.x+d.width/2,30));
          }), "Nested modal is not topmost");
        }
        await onTop(skills);
        await shot(p,name+"-skills");
        await p.keyboard.press("Escape");
        await skills.waitFor({state:"detached"});
        assert(await drawer(p).count()===1, "Escape closed both dialogs");
        await button(panel(p),"删除派派").click();
        const deletion = p.locator("dialog.member-delete-modal[open]");
        await deletion.waitFor(); await settle(p); await onTop(deletion);
        assert(await button(deletion,"删除").isDisabled(), "Deletion lacks confirmation");
        await shot(p,name+"-delete");
        await button(deletion,"取消").click();
        assert(await drawer(p).count()===1, "Drawer lost after cancelling deletion");
        // Escape also commits the focused, blur-saved profile field.
        await panel(p).locator(".member-avatar-field input").fill("开发派派-验收");
        await p.keyboard.press("Escape"); await closed();
        await p.waitForFunction(() => JSON.parse(localStorage.getItem("skiff.preview.v2")).bots.find(b=>b.bot_id==="bot-orange").name==="开发派派-验收");
        results.push(name+": PASS, chat width "+before.chat.width+"px, delta 0px; drawer "+JSON.stringify(g));
      } else {
        assert(await panel(p).count()===1, "Desktop panel initially closed");
        const inline = p.locator(".bot-workspace > .bot-panel");
        const expanded = await chatGeometry(p), bounds = await inline.boundingBox();
        const header = await titlebar(p).boundingBox();
        assert(bounds.y===header.y+header.height&&bounds.x+bounds.width===width&&bounds.y+bounds.height===height,"Desktop inline bounds");
        assert(await p.locator("dialog[open]").count()===0&&await inline.locator(".panel-close").count()===0,"Desktop has a modal or drawer close control");
        await shot(p,name+"-info");
        await button(inline,"会话记录").click(); await shot(p,name+"-sessions");
        await button(titlebar(p),"收起派派详情").click();
        assert(await panel(p).count()===0,"Desktop collapse failed");
        const collapsed = await chatGeometry(p);
        assert(collapsed.chat.width-expanded.chat.width===bounds.width,"Desktop panel no longer consumes its own width");
        await shot(p,name+"-closed");
        await button(titlebar(p),"展开派派详情").click();
        assert(await inline.count()===1&&await p.locator("dialog[open]").count()===0,"Desktop re-open is not inline");
        assert(await button(inline,"信息").getAttribute("aria-pressed")==="true","Reopen should select Info");
        results.push(name+": PASS, inline panel "+bounds.width+"px, top "+bounds.y+"px, chat width delta "+bounds.width+"px");
      }
    } finally { await context.close(); }
  }
  assert(errors.length===0,"Browser errors: "+errors.join(" | "));
  return results.join("\n")+"\nPASS: "+await page.evaluate(()=>navigator.userAgent);
}

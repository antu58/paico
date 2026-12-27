// VITE_MODE=preview npm run build && npm run preview -- --host 127.0.0.1 --port 49379
// SKIFF_QA_CASE=catalog-web-1440-light-zh NODE_PATH=/path/to/playwright/node_modules python3 tests/run.py ui/skills/skills-browser.audit.cjs
// Every matrix case uses a new, isolated headless Chrome context.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:49379/";
mkdirSync(out,{recursive:true});

async function run() {
  const {selectMatrix} = require("../../shared/browser.cjs");
  const scenes = process.env.SKIFF_QA_CASE==="all" ? ["all"] : ["catalog","copy","custom","member"];
  const cases = selectMatrix(scenes, [["web",1440],["web",390],["desktop",1440]], ["dark","light"], ["zh","en"]);
  const browser = await chromium.launch({
    channel: "chrome",
    executablePath:process.env.CHROME_PATH,
    headless:true,
  });
  const results=[];
  try {
    for (const [scene,platform,width,theme,lang] of cases) {
      const mobile=width===390, t=(zh,en)=>lang==="zh"?zh:en;
      const designName=t("PaiCo设计风格","PaiCo Design Style");
      const prefix=[platform,theme,lang,width].join("-");
      const context=await browser.newContext({viewport:{width,height:mobile?844:1000},locale:t("zh-CN","en-US"),colorScheme:theme,hasTouch:mobile,reducedMotion:"reduce",serviceWorkers:"block"});
      await context.addInitScript(({theme,lang,platform})=>{
        localStorage.setItem("skiff.theme",theme);
        localStorage.setItem("skiff.language",lang);
        if(platform==="desktop") window.skiffDesktop={
          isDesktop:true,appVersion:"0.1.0",hostname:"Fixture",
          windowChrome:{platform:"darwin",immersive:true,titleBarHeight:42,controlsSide:"left",insetLeft:80,insetRight:0},
          runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac"}),
          serverSettings:async()=>({baseUrl:location.origin,clientId:"fixture",proxyMode:"system",proxyUrl:""}),
          setTitleBarTheme:async()=>{},readAvatarCache:async()=>null,writeAvatarCache:async()=>true,
        };
      },{theme,lang,platform});
      const page=await context.newPage();
      page.setDefaultTimeout(8000);
      const errors=[];
      page.on("pageerror",e=>errors.push(e.message));
      const done = () => {
        assert.deepEqual(errors,[],prefix);
        results.push({prefix,scene,passed:true});
        console.log(prefix,scene,"passed");
      };
      const shot=async name=>{
        await page.evaluate(()=>document.fonts.ready);
        assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),"Document overflow");
        for(const dialog of await page.locator("dialog[open]").all()){
          const r=await dialog.boundingBox();
          assert.ok(r && r.x>=-1 && r.y>=-1 && r.x+r.width<=width+1 && r.y+r.height<=(mobile?844:1000)+1,`Dialog overflow ${JSON.stringify(r)}`);
        }
        if (scene==="all" || {catalog:["catalog","catalog-bottom"],copy:["copied","references"],
            custom:["custom-markdown","custom"],member:["member-picker","member-mounted"]}[scene].includes(name))
          await page.screenshot({path:join(out,`${prefix}-${name}.png`),animations:"disabled"});
      };
      const nav=name=>page.locator(mobile?".mobile-nav":".rail").getByRole("button",{name,exact:true}).click();
      const add=()=>page.locator(".add-skill-modal[open]");
      const row=slug=>add().locator(".recommended-row").filter({has:page.getByRole("button",{name:slug,exact:true})});
      const close=dialog=>dialog.locator(".modal-title .icon-button").click();
      const openAdd=async()=>{if(mobile)await page.getByRole("button",{name:t("展开列表","Open list"),exact:true}).click();await page.locator(".sidebar-head.workspace-page-header:visible").getByRole("button",{name:t("添加技能","Add skill"),exact:true}).click();};
      const stored=()=>page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")));
      try {
        await page.goto(url);
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        if (!await page.evaluate(()=>!!localStorage.getItem("skiff.preview.v2"))) {
          await page.locator(mobile?".topbar-actions":".workspace-titlebar-actions").getByRole("button",{name:mobile?"新建会话":t("新建会话","New chat"),exact:true}).click();
          await page.waitForFunction(()=>!!localStorage.getItem("skiff.preview.v2"));
        }
        // Simulate old local cache with six internal skills and binding IDs,
        // but no personal skills. Never touch an actual desktop profile.
        await page.evaluate(()=>{
          const state=JSON.parse(localStorage.getItem("skiff.preview.v2"));
          const internal=["development","design","product","quality-assurance","operations","growth"];
          state.skills=internal.map(name=>({skill_id:"legacy-"+name,name,description:"Internal",content:"# Internal",version:"1",source_type:"manual",source_ref:"",builtin:true}));
          state.bots.forEach(b=>b.skill_ids=state.skills.map(s=>s.skill_id));
          state.recommended_skill_installs={};
          localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
        });
        await page.reload();
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        if(mobile){
          await nav(t("我的","Me"));
          await page.locator(".profile-link").filter({hasText:t("技能","Skills")}).click();
          await page.locator(".context-sidebar:visible").waitFor();
          assert.equal(await page.locator(".context-sidebar .list-row").count(),0);
          await shot("empty-sidebar");
          await page.locator(".context-sidebar .mobile-close").click();
        } else await nav(t("技能","Skills"));
        await page.locator(".recommended-library h1").getByText(t("平台推荐技能","Recommended skills"),{exact:true}).waitFor();
        assert.equal(await page.locator(".context-sidebar .list-row").count(),0);
        await shot("empty");
        await openAdd();
        await row(designName).waitFor();
        assert.equal(await add().locator(".recommended-row").count(),6);
        assert.equal(await add().locator(".recommended-installed").count(),0);
        await shot("catalog");
        if(mobile){
          await row("flow-closure-audit").scrollIntoViewIfNeeded();
          await shot("catalog-bottom");
        }
        const search=add().getByRole("searchbox");
        await search.fill("UI");
        assert.equal(await add().locator(".recommended-row").count(),2);
        await search.fill("自动化");
        assert.equal(await row("ui-auto-test").count(),1);
        assert.equal(await add().locator(".recommended-row").count(),1);
        await search.fill(t("可追溯","traceable"));
        assert.equal(await add().locator(".recommended-row").count(),1);
        assert.equal(await row("okf-generate").count(),1);
        await search.fill("not-found-123");
        await add().getByText(t("未找到匹配的技能","No matching skills"),{exact:true}).waitFor();
        await search.fill("paico-design");
        assert.equal(await add().locator(".recommended-row").count(),1);
        await row(designName).locator(".recommended-name").click();
        await row(designName).locator(".recommended-preview .markdown").waitFor();
        assert.equal(await row(designName).locator(".skill-reference-list li").count(),2);
        await shot("preview");
        if (scene==="catalog") { done(); continue; }
        await row(designName).locator(".recommended-add").click();
        await row(designName).locator(".recommended-installed").waitFor();
        await page.locator(".toast").getByText(t(`已添加「${designName}」`,`Added “${designName}”`),{exact:true}).waitFor();
        const first=(await stored()).skills[0].skill_id;
        assert.equal((await stored()).skills.length,1);
        if(!mobile) await page.locator(".context-sidebar .list-row").filter({hasText:designName}).waitFor({state:"attached"});
        await shot("copied");
        await close(add());
        await page.locator(".detail-title-row h1").getByText(designName,{exact:true}).waitFor();
        if(mobile) {
          await page.locator(".mobile-detail-header .mobile-list-button").click();
          await page.locator(".context-sidebar .list-row").filter({hasText:designName}).waitFor();
          await page.locator(".context-sidebar .mobile-close").click();
        }
        const references=page.locator(".detail-inner .skill-reference-list");
        assert.equal(await references.locator("li").count(),2);
        assert.equal(await page.locator(".skill-detail input,.skill-detail textarea").count(),0);
        assert.equal(await page.locator(".skill-tag").count(),3);
        await references.scrollIntoViewIfNeeded();
        await references.locator("button").first().click();
        await references.locator(".skill-reference-content .markdown").waitFor();
        await shot("references");
        if (scene==="copy") { done(); continue; }
        await page.locator(".detail-title-row").getByRole("button",{name:t("技能更多操作","More skill actions"),exact:true}).click();
        await page.locator(".skill-menu").getByRole("button",{name:t("删除","Delete"),exact:true}).click();
        await page.locator("dialog[open] .danger").click();
        await page.locator(".recommended-library").waitFor();
        await openAdd();
        await row(designName).locator(".recommended-add").waitFor();
        await row(designName).locator(".recommended-add").click();
        await row(designName).locator(".recommended-installed").waitFor();
        assert.notEqual((await stored()).skills[0].skill_id,first);
        await add().getByRole("tab",{name:t("自定义创建","Create custom")}).click();
        await add().getByRole("textbox",{name:t("正文","Content"),exact:true}).waitFor();
        await shot("custom-markdown");
        await add().getByRole("button",{name:t("链接导入","Import link"),exact:true}).click();
        await add().getByRole("textbox",{name:t("来源链接","Source URL"),exact:true}).waitFor();
        await shot("custom");
        if (scene==="custom") { done(); continue; }
        await close(add());
        await nav(t("对话","Chats"));
        const panel=page.locator(".bot-panel:visible");
        if (mobile && !await page.locator(".compact-chat-heading").isVisible())
          await page.locator(".sidebar-pai-main:visible").first().click();
        if(!await panel.count()){
          await page.locator(mobile?".topbar-actions:visible":".workspace-titlebar-actions:visible").getByRole("button",{name:mobile?t("展开 派派详情","Expand Pai Details"):t("展开派派详情","Expand Pai Details"),exact:true}).click();
        }
        await panel.getByRole("button",{name:t("信息","Info"),exact:true}).click();
        assert.equal(await panel.locator(".compact-row").count(),0);
        await panel.getByRole("button",{name:t("添加技能","Add skills"),exact:true}).click();
        const picker=page.locator(".skill-picker-modal[open]");
        await picker.getByRole("checkbox",{name:designName,exact:true}).waitFor();
        assert.equal(await picker.getByRole("checkbox").count(),1);
        assert.equal(await picker.getByRole("checkbox",{name:designName,exact:true}).isEnabled(),true);
        await shot("member-picker");
        await picker.getByRole("checkbox",{name:designName,exact:true}).check();
        await picker.getByRole("button",{name:t("保存","Save"),exact:true}).click();
        await panel.locator(".compact-row").filter({hasText:designName}).waitFor();
        assert.equal(await panel.locator(".compact-row").count(),1);
        await shot("member-mounted");
        assert.equal(await page.locator(".rail").getByRole("button",{name:/admin|管理后台|运维控制台/i}).count(),0);
        done();
      } catch(error){
        await page.screenshot({path:join(out,`${prefix}-failure.png`)});
        throw error;
      } finally {await context.close();}
    }
  } finally {
    writeFileSync(join(out,"results.json"),JSON.stringify(results,null,2));
    await browser.close();
  }
}
run().catch(error=>{console.error(error);process.exitCode=1;});

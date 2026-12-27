// Run against VITE_MODE=preview npm run dev -- --port 49385.
// NODE_PATH must resolve Playwright; real Chrome runs in isolated contexts.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:49385/";
mkdirSync(out,{recursive:true});

async function run() {
  const {selectMatrix,previewDevices}=require("../../shared/browser.cjs");
  const scenes=process.env.SKIFF_QA_CASE==="all"?["all"]:["catalog","decision","device"];
  const cases=selectMatrix(scenes,[["web",1440],["web",390],["desktop",1440]],["light","dark"],["zh","en"]);
  const browser = await chromium.launch({
    channel: "chrome",
    executablePath:process.env.CHROME_PATH,
    headless:true,
  });
  const results=[];
  try {
    for (const [scene,platform,width,theme,lang] of cases) {
      const mobile=width===390, height=mobile?844:1000, t=(zh,en)=>lang==="zh"?zh:en;
      const prefix=[scene,platform,width,theme,lang].join("-");
      const context=await browser.newContext({viewport:{width,height},colorScheme:theme,locale:t("zh-CN","en-US"),hasTouch:mobile,reducedMotion:"reduce",serviceWorkers:"block"});
      await context.addInitScript(({theme,lang,platform})=>{
        localStorage.setItem("skiff.theme",theme);
        localStorage.setItem("skiff.language",lang);
        if(platform==="desktop") window.skiffDesktop={
          isDesktop:true,appVersion:"0.1.0",hostname:"MacBook Pro",
          windowChrome:{platform:"darwin",immersive:true,titleBarHeight:44,controlsSide:"left",insetLeft:80,insetRight:0},
          runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac",allowed_repos:["/legacy/private/path"]}),
          serverSettings:async()=>({baseUrl:location.origin,clientId:"fixture",proxyMode:"system",proxyUrl:""}),
          setTitleBarTheme:async()=>{},readAvatarCache:async()=>null,writeAvatarCache:async()=>true,
        };
      },{theme,lang,platform});
      const page=await context.newPage();
      page.setDefaultTimeout(8000);
      const errors=[];
      page.on("pageerror",e=>errors.push(e.message));
      const stored=()=>page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")));
      const nav=name=>page.locator(mobile?".mobile-nav":".rail").getByRole("button",{name,exact:true}).click();
      const close=dialog=>dialog.locator(".modal-title .icon-button").click();
      const bounds=async locator=>{
        const box=await locator.boundingBox();
        assert.ok(box&&box.x>=-1&&box.y>=-1&&box.x+box.width<=width+1&&box.y+box.height<=height+1,JSON.stringify(box));
        assert.ok(await locator.evaluate(el=>el.scrollWidth<=el.clientWidth+1),"Horizontal overflow");
      };
      const shot=async (name,locator)=>{
        if(locator){await locator.scrollIntoViewIfNeeded();await bounds(locator);}
        assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),"Document overflow");
        await page.screenshot({path:join(out,`${prefix}-${name}.png`),animations:"disabled"});
      };
      try {
        await page.goto(url);
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        if(scene!=="device"){
          await page.evaluate(async ({lang,scene})=>{
            const {previewSeed,previewRecommendedSkills}=await import("/src/api/seed.ts");
            const state=previewSeed(lang);
            if(scene!=="decision") state.skills=[{...state.skills[0],name:previewRecommendedSkills(lang).find(s=>s.slug==="paico-design").name,content:"# Personal skill"}];
            if(scene!=="catalog"){
              const first=state.sessions.find(s=>s.session_id==="session-preview-permission");
              const second=state.sessions.find(s=>s.session_id==="session-preview-decision");
              const message=second.messages[1], decision=message.question_card.worker_decision;
              decision.options=decision.options.filter(o=>o.id!=="cancel");
              first.messages.push(message);
              state.workers.find(w=>w.worker_id===decision.worker_id).session_id=first.session_id;
              state.sessions=state.sessions.filter(s=>s!==second);
            }
            localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
          },{lang,scene});
          await page.reload();
          await page.locator('[data-auth-state="signed-in"]').waitFor();
        }
        if(scene==="all"||scene==="catalog"){
          // The self-created namesake must not hide the recommendation.
          if(mobile) {
            await nav(t("我的","Me"));
            await page.locator(".profile-link").filter({hasText:t("技能","Skills")}).click();
          } else await nav(t("技能","Skills"));
          await page.locator(".sidebar-head.workspace-page-header:visible").getByRole("button",{name:t("添加技能","Add skill"),exact:true}).click();
          const catalog=page.locator(".add-skill-modal[open]");
          const row=catalog.locator(".recommended-row").filter({has:page.getByRole("button",{name:t("PaiCo设计风格","PaiCo Design Style"),exact:true})});
          const add=row.locator(".recommended-add");
          await add.waitFor();
          assert.equal(await row.locator(".recommended-installed").count(),0);
          await shot("same-name-catalog",catalog);
          await add.click();
          await row.locator(".recommended-installed").waitFor();
          assert.equal((await stored()).skills.length,2);
          assert.equal((await stored()).skills[1].recommended_skill_id,"recommended-paico-design");
          await close(catalog);
        }
        if(scene==="all"||scene==="decision"){
          // Both questions are independently actionable; the absent cancellation is synthesized.
          await nav(t("对话","Chats"));
          if(mobile && !await page.locator(".context-sidebar:visible").count()) await page.locator(".mobile-list-button:visible").click();
          const target=page.locator(".context-sidebar:visible .session-row").filter({hasText:t("文档访问权限","Document access")});
          if(!await target.count()){
            await page.locator(".context-sidebar:visible .sidebar-pai-main").filter({hasText:t("开发派派","Dev Pai")}).click();
            if(mobile && !await target.isVisible()) await page.locator(".mobile-list-button:visible").click();
          }
          await target.click();
          const cards=page.locator(".worker-decision-card");
          await cards.nth(1).waitFor();
          assert.equal(await cards.count(),2);
          const confirm=cards.first().locator("button.primary");
          assert.ok(await confirm.isDisabled());
          await cards.first().locator(".decision-option").first().click();
          assert.ok(await confirm.isEnabled());
          assert.ok(await cards.nth(1).locator("button.primary").isDisabled());
          await shot("earlier-pending",cards.first());
          const cancel=cards.nth(1).getByRole("button",{name:t("取消任务","Cancel task"),exact:true});
          assert.ok(await cancel.isEnabled());
          assert.equal(await cancel.evaluate(el=>el.classList.contains("worker-decision-cancel")),true);
          const read=async()=> (await stored()).sessions.find(s=>s.session_id==="session-preview-permission");
          await confirm.click();
          await cards.first().getByText(t("已完成决策","Decision submitted"),{exact:true}).waitFor();
          assert.ok((await read()).needs_you);
          await shot("fallback-cancel",cards.nth(1));
          assert.ok(await cancel.isEnabled());
          await cancel.click();
          await cards.nth(1).getByText(t("已取消","Canceled"),{exact:true}).waitFor();
          const session=await read();
          assert.equal(session.needs_you,false);
          assert.deepEqual(session.messages.filter(m=>m.question_card).map(m=>m.card_status),["confirmed","canceled"]);
        }
        if(scene==="all"||scene==="device"){
          // Disabled external agent disappears from details but is kept in management.
          await previewDevices(page);
          await nav(t("设备","Devices"));
          await page.locator(".context-sidebar:visible .device-node-card").filter({hasText:t("研发 Mac","Dev Mac")}).click();
          const codex=page.locator(".agent-compact-row").filter({has:page.locator(".agent-name",{hasText:"Codex"})});
          await codex.waitFor();
          await page.getByRole("button",{name:t("管理智能体","Manage agents"),exact:true}).click();
          const manager=page.locator(".manage-agents-modal[open]");
          const toggle=manager.getByRole("switch",{name:"Codex",exact:true});
          await toggle.waitFor();
          assert.equal(await toggle.getAttribute("aria-checked"),"true");
          await toggle.click();
          await codex.waitFor({state:"detached"});
          assert.equal(await toggle.getAttribute("aria-checked"),"false");
          await shot("disabled-agent-management",manager);
          await close(manager);
          assert.equal(await codex.count(),0);
          assert.ok(await page.locator(".agent-compact-row").count()>0);
          assert.equal(await page.getByText("/legacy/private/path",{exact:true}).count(),0);
          await shot("disabled-agent-detail",page.locator(".agent-compact-row").first());
          await page.getByRole("button",{name:t("管理智能体","Manage agents"),exact:true}).click();
          await toggle.click();
          await codex.waitFor();
          assert.equal(await toggle.getAttribute("aria-checked"),"true");
          await close(manager);
        }
        assert.deepEqual(errors,[],prefix);
        results.push({prefix,passed:true});
        console.log(prefix,"passed");
      } catch(error) {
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

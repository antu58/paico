// Run against VITE_MODE=preview npm run dev -- --host 127.0.0.1 --port 49517.
// NODE_PATH must resolve Playwright. All fixtures use disposable Chrome contexts.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");

const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:49517/";
mkdirSync(out, { recursive: true });

// Measure the painted content, not a full-height placeholder's outer box.
async function textBox(locator) {
  return locator.evaluate(el => {
    const range = document.createRange();
    range.selectNodeContents(el);
    const {x,y,width,height} = range.getBoundingClientRect();
    return {x,y,width,height};
  });
}
async function contentBox(locators) {
  const boxes = await Promise.all(locators.map(locator => locator.boundingBox()));
  assert.ok(boxes.length && boxes.every(Boolean), "Empty content is not visible");
  const x = Math.min(...boxes.map(b => b.x)), y = Math.min(...boxes.map(b => b.y));
  return {x,y,width:Math.max(...boxes.map(b => b.x+b.width))-x,height:Math.max(...boxes.map(b => b.y+b.height))-y};
}
const center = box => ({x:box.x+box.width/2,y:box.y+box.height/2});

async function run() {
  const browser = await chromium.launch({
    channel: "chrome",
    executablePath: process.env.CHROME_PATH,
    headless: true,
  });
  const results = [];
  try {
    for (const platform of ["web","desktop"]) for (const theme of ["light","dark"])
      for (const lang of ["zh","en"]) for (const [width,height] of platform==="web"?[[1440,900],[1024,768],[390,844]]:[[1440,900],[1024,768]]) {
        const prefix = [platform,theme,lang,width].join("-");
        if (process.env.SKIFF_QA_CASE !== undefined && prefix !== process.env.SKIFF_QA_CASE) continue;
        const mobile = width < 768, t = (zh,en) => lang==="zh"?zh:en;
        const context = await browser.newContext({viewport:{width,height},locale:t("zh-CN","en-US"),colorScheme:theme,hasTouch:mobile,reducedMotion:"reduce",serviceWorkers:"block"});
        await context.addInitScript(({theme,lang,platform}) => {
          localStorage.setItem("skiff.theme",theme);
          localStorage.setItem("skiff.language",lang);
          if (platform==="desktop") window.skiffDesktop={
            isDesktop:true,appVersion:"0.1.0",hostname:"Fixture",
            windowChrome:{platform:"darwin",immersive:true,titleBarHeight:42,controlsSide:"left",insetLeft:80,insetRight:0},
            runnerStatus:async()=>({running:false,configured:false}),
            serverSettings:async()=>({baseUrl:location.origin,clientId:"fixture",proxyMode:"system",proxyUrl:""}),
            setTitleBarTheme:async()=>{},readAvatarCache:async()=>null,writeAvatarCache:async()=>true,
          };
        },{theme,lang,platform});
        const page=await context.newPage();
        page.setDefaultTimeout(8000);
        const errors=[];
        page.on("pageerror",e=>errors.push(e.message));
        const loc=s=>page.locator(s);
        const nav=name=>loc(mobile?".mobile-nav":".rail").getByRole("button",{name,exact:true}).click();
        const closeList=()=>loc(".context-sidebar:visible .mobile-close").click();
        const signedIn=()=>loc('[data-auth-state="signed-in"]').waitFor();
        const shot=async name=>{
          await page.evaluate(()=>document.fonts.ready);
          assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),prefix+"-"+name+" horizontal overflow");
          await page.screenshot({path:join(out,prefix+"-"+name+".png"),animations:"disabled"});
        };
        const check=async (name,container,content,children=false,noShot=false)=>{
          const panel=loc(container), target=loc(content);
          await target.waitFor();
          await page.evaluate(()=>document.fonts.ready);
          const viewport=await panel.boundingBox();
          const painted=children ? await contentBox(await target.locator(":scope > *").all()) :
            (await target.locator(":scope > *").count()) ? await target.boundingBox() : await textBox(target);
          assert.ok(viewport&&painted&&painted.width>0&&painted.height>0,prefix+"-"+name+" missing geometry");
          const v=center(viewport), p=center(painted), dx=Math.abs(v.x-p.x),dy=Math.abs(v.y-p.y);
          const evidence={case:prefix,name,dx,dy,viewport,painted};
          results.push(evidence);
          assert.ok(dx<=2&&dy<=2,"Not centered: "+JSON.stringify(evidence));
          assert.ok(painted.x>=viewport.x-1&&painted.y>=viewport.y-1&&painted.x+painted.width<=viewport.x+viewport.width+1&&painted.y+painted.height<=viewport.y+viewport.height+1,"Content outside pane: "+JSON.stringify(evidence));
          if(!noShot) await shot(name);
        };
        const chat=async name=>{
          await check(name,".chat-scroll",".chat-scroll .empty",true);
          const centerX=center(await loc(".chat-scroll").boundingBox()).x;
          for(const child of await loc(".chat-scroll .empty > *").all()) {
            assert.ok(Math.abs(center(await child.boundingBox()).x-centerX)<=2,prefix+"-"+name+" guide not on one axis");
          }
        };
        const mainEmpty=async (name,scene)=>{
          const main=await loc(".main-area").boundingBox();
          const selector=`.main-area .river-empty[data-scene="${scene}"]`;
          const guide=await loc(selector).boundingBox();
          const header=loc(".mobile-empty-header");
          const inset=await header.count()?(await header.boundingBox()).height:0;
          if(mobile && scene==="crossing") {
            const [left,top,right,bottom]=await loc(".device-sidebar .sidebar-scroll").evaluate(el=>{
              const s=getComputedStyle(el);
              return [s.paddingLeft,s.paddingTop,s.paddingRight,s.paddingBottom].map(parseFloat);
            });
            main.x+=left; main.y+=top; main.width-=left+right; main.height-=top+bottom;
          }
          assert.ok(Math.abs(guide.x-main.x)<=1&&Math.abs(guide.y-main.y-inset)<=1&&Math.abs(guide.width-main.width)<=1&&Math.abs(guide.height-main.height+inset)<=1,
            "Guide does not fill available main pane: "+JSON.stringify({main,guide,inset}));
          await check(name,selector,selector+" .river-content");
        };
        const patch=async (changes)=>{
          await page.evaluate(changes=>{
            const state=JSON.parse(localStorage.getItem("skiff.preview.v2"));
            localStorage.setItem("skiff.preview.v2",JSON.stringify({...state,...changes}));
          },changes);
          await page.reload(); await signedIn();
        };
        try {
          await page.goto(url); await signedIn();
          await page.evaluate(async lang=>{
            const {previewSeed}=await import("/src/api/seed.ts");
            const state=previewSeed(lang);
            state.bots=state.bots.filter(b=>b.kind==="secretary").map(b=>({...b,skill_ids:[],connectors:[]}));
            Object.assign(state,{sessions:[],workers:[],tasks:[],task_history:[],skills:[],nodes:[],schedules:[],notifications:[]});
            localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
          },lang);
          await page.reload(); await signedIn();
          await chat("chat-guide");
          assert.equal(await loc(".chat-scroll .empty .primary").count(),1);
          if(mobile) assert.equal(await loc(".session-select option[value='']").textContent(),t("空白新会话","New chat"));
          // In Electron wide mode the inline details pane is already open.
          if(!await loc(".bot-panel:visible").count()) await loc(mobile?".topbar-actions":".workspace-titlebar-actions").getByRole("button",{name:mobile?t("展开 派派详情","Expand Pai Details"):t("展开派派详情","Expand Pai Details"),exact:true}).click();
          await loc(".bot-panel").getByRole("button",{name:t("会话记录","Chat history"),exact:true}).click();
          await check("history",".bot-panel .panel-scroll",".sessions-empty");
          await loc(".bot-panel").getByRole("button",{name:t("信息","Info"),exact:true}).click();
          if(mobile) {
            await loc(".bot-panel").getByRole("button",{name:t("添加连接器","Add connector")}).waitFor();
            assert.equal(await loc(".bot-panel .member-connectors > *").count(),0);
            assert.equal(await loc(".bot-panel .section-empty").count(),0);
          } else await loc(".bot-panel .section-empty").filter({hasText:t("暂无连接器","No connectors")}).waitFor();
          for(const section of await loc(".bot-panel .section-empty").all()) {
            const row=await section.boundingBox(), text=await textBox(section);
            assert.ok(Math.abs(center(row).x-center(text).x)<=2 && Math.abs(center(row).y-center(text).y)<=2);
          }
          await shot("member-info");
          if(mobile) await loc(".phone-pai").getByRole("button",{name:t("返回","Back"),exact:true}).click();
          else if(platform==="web") await loc(".workspace-titlebar").getByRole("button",{name:t("收起派派详情","Collapse Pai Details"),exact:true}).click();
          else if(width<1200) await loc("dialog.drawer-right .panel-close").click();
          // Extremely short windows must keep all guide content reachable.
          if(width===1440) {
            await page.setViewportSize({width,height:160});
            const scroll=loc(".chat-scroll");
            assert.ok(await scroll.evaluate(el=>el.scrollHeight>el.clientHeight),"Expected short-window scroll");
            const title=loc(".chat-scroll .empty h3");
            await title.scrollIntoViewIfNeeded();
            assert.ok((await title.boundingBox()).y>=(await scroll.boundingBox()).y-1,"Guide title clipped in a short window");
            const button=loc(".chat-scroll .empty .primary");
            await button.scrollIntoViewIfNeeded();
            const b=await button.boundingBox(), s=await scroll.boundingBox();
            assert.ok(b.y>=s.y-1&&b.y+b.height<=s.y+s.height+1,"Guide CTA clipped in a short window");
            await shot("short-window");
            await page.setViewportSize({width,height});
            await scroll.evaluate(el=>el.scrollTop=0);
          }
          await loc(".chat-scroll .empty .primary").click();
          await loc(".composer").waitFor();
          await loc(".toast").waitFor({state:"hidden"});
          await chat("new-chat");
          assert.equal(await loc(".chat-scroll .empty .primary").count(),0);
          if(!mobile) {
            await loc(".session-tab.active .session-tab-close").click();
            await loc(".chat-scroll .empty .primary").waitFor();
            if(await loc(".bot-panel:visible").count()) {
              await loc(".bot-panel").getByRole("button",{name:t("会话记录","Chat history"),exact:true}).click();
              // Closing a never-sent draft should leave the history empty.
              await loc(".sessions-empty").waitFor();
              assert.equal(await loc(".all-session-row").count(),0);
              assert.equal(await loc(".sessions-empty").textContent(),t("暂无会话","No conversations"));
            }
            await chat("closed-chat-guide");
          }

          const openLibrary=async (zh,en)=>{
            if(mobile) {
              await nav(t("我的","Me"));
              await loc(".profile-page").getByRole("button",{name:t(zh,en),exact:true}).click();
            } else await nav(t(zh,en));
          };
          await openLibrary("技能","Skills");
          await check("skill-sidebar",".sidebar-scroll",".library-list-empty",true,!mobile);
          if(mobile) await closeList();
          await loc(".recommended-library .recommended-row").first().waitFor();
          await loc(".recommended-library input[type=search]").fill("no-matching-skill-fixture");
          await check("recommended-empty",".recommended-library .recommended-list",".recommended-library .recommended-empty");
          if(mobile) await loc(".mobile-empty-header .icon-button").first().click();
          await loc(".sidebar-head.workspace-page-header:visible").getByRole("button",{name:t("添加技能","Add skill"),exact:true}).click();
          const dialog=loc(".add-skill-modal[open]");
          await dialog.locator(".recommended-row").first().waitFor();
          await dialog.getByRole("searchbox").fill("no-matching-skill-fixture");
          await check("recommended-modal",".add-skill-modal .recommended-list",".add-skill-modal .recommended-empty");
          await dialog.locator(".modal-title .icon-button").click();
          if(mobile) await closeList();

          await openLibrary("任务","Tasks");
          await check("tasks",".workspace-tasks .river-empty",".workspace-tasks .river-content");
          await loc(".task-schedules").click();
          await check("schedules",".schedules-scroll",".schedules-empty",true);

          // Desktop preview seeds a synthetic local device on first load. Apply
          // an empty snapshot via the same storage event as a companion tab.
          if(platform==="desktop") await page.evaluate(()=>{
            const key="skiff.preview.v2",state=JSON.parse(localStorage.getItem(key));
            const oldValue=localStorage.getItem(key),newValue=JSON.stringify({...state,nodes:[]});
            localStorage.setItem(key,newValue);
            dispatchEvent(new StorageEvent("storage",{key,oldValue,newValue}));
          });
          await nav(t("设备","Devices"));
          assert.equal(await loc(".context-sidebar .sidebar-empty").count(),0);
          if(mobile) assert.equal(await loc(".main-area .device-sidebar:visible").count(),1);
          await mainEmpty("nodes","crossing");
          assert.equal(await page.getByText(t("暂无设备","No devices yet"),{exact:true}).count(),1);
          assert.equal(await loc(".main-area .river-empty, .context-sidebar .sidebar-head").getByRole("button",{name:/刷新|筛选|搜索|Refresh|Filter|Search/}).count(),0);
          // An empty member selection with the mobile header above it must also center.
          // Keep a historical session so first-time Host setup does not replace the workspace.
          const previous=await page.evaluate(async()=> (await import("/src/api/seed.ts")).previewSeed().sessions[0]);
          await patch({bots:[],sessions:[previous]});
          await mainEmpty("no-members","call");

          // Remove only the synthetic preview token, in this memory-only fixture.
          await page.evaluate(async()=>{
            const {previewAccount}=await import("/src/api/account.ts");
            const account=JSON.parse(localStorage.getItem("skiff.preview.v2")).account;
            const request=previewAccount(account);
            await request("/api/reauth","POST",{verification_code:"123456"});
            await request("/api/me/personal-access-tokens/preview-pat","DELETE");
          });
          if(mobile) await nav(t("我的","Me"));
          else await loc(".rail .account-button").click();
          await page.getByRole("button",{name:mobile?t("账号中心","Account Center"):t("账号","Account"),exact:true}).click();
          const account=loc(".account-center-modal[open]");
          await account.getByText(t("暂无访问令牌","No access tokens"),{exact:true}).waitFor();
          await check("account-tokens",".account-empty",".account-empty");
          assert.deepEqual(errors,[],prefix);
          console.log(prefix,"passed");
        } finally {
          writeFileSync(join(out,"geometry.json"),JSON.stringify(results,null,2));
          await context.close();
        }
      }
    assert(results.length > 0, "No matching SKIFF_QA_CASE");
  } finally { await browser.close(); }
}
run().catch(error=>{console.error(error);process.exitCode=1;});

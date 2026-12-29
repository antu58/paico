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
  const {selectCases} = require("../../shared/browser.cjs");
  const cases = [];
  for (const platform of ["web","desktop"]) for (const theme of ["light","dark"])
    for (const lang of ["zh","en"]) for (const width of platform==="web"?[1440,1024,390]:[1440,1024])
      cases.push([platform,theme,lang,width]);
  const [variant, scene, ...extra] = (process.env.SKIFF_QA_CASE ?? "").split("/");
  const selected = selectCases(cases,undefined,variant);
  const scenes = ["chat","topics","info","skills","recommended","add","tasks","schedules","nodes","no-members","account"];
  assert(!extra.length && (scene===undefined || scenes.includes(scene) && variant!=="all"),"No matching SKIFF_QA_CASE scene: "+scenes.join(", "));
  const want = (...names) => !scene || names.includes(scene);
  assert(["localhost","127.0.0.1","[::1]"].includes(new URL(url).hostname));
  const browser = await chromium.launch({
    channel: "chrome",
    executablePath: process.env.CHROME_PATH,
    headless: true,
  });
  const results = [];
  try {
      for (const [platform,theme,lang,width] of selected) {
        const height = width===390 ? 844 : width===1024 ? 768 : 900;
        const prefix = [platform,theme,lang,width].join("-");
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
        const nav=async name=>{
          if(mobile && !await loc(".mobile-nav").isVisible()) await loc(".mobile-list-button").click();
          await loc(mobile?".mobile-nav":".rail").getByRole("button",{name,exact:true}).click();
        };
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
          if (name==="topics") {
            // Measure the content area, excluding panel insets.
            const [top,bottom]=await panel.evaluate(el=>{
              const s=getComputedStyle(el);
              return [parseFloat(s.paddingTop),parseFloat(s.paddingBottom)];
            });
            viewport.y+=top;
            viewport.height-=top+bottom;
          }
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
          await check(name,".chat-scroll .river-empty",".chat-scroll .river-content");
          const centerX=center(await loc(".chat-scroll").boundingBox()).x;
          for(const child of await loc(".chat-scroll .river-content > :visible").all()) {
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
          if (want("chat","topics","info")) {
            if (mobile && await loc(".sidebar-pai-main:visible").count()) await loc(".sidebar-pai-main:visible").first().click();
            await loc(".chat-scroll .river-content h3").waitFor();
            if (want("chat")) {
              await chat("chat-guide");
              assert.equal(await loc(".chat-scroll .river-content .primary, .session-select").count(),0);
              if(width===1440) {
                // Match the minimum height of the workspace window (apps/desktop/src/main.ts).
                await page.setViewportSize({width,height:560});
                const scroll=loc(".chat-scroll"), guide=scroll.locator(".river-content h3");
                await guide.scrollIntoViewIfNeeded();
                const b=await guide.boundingBox(), s=await scroll.boundingBox();
                assert.ok(b.y>=s.y-1&&b.y+b.height<=s.y+s.height+1,"Guide clipped in a short window: "+JSON.stringify({b,s}));
                await shot("short-window");
                await page.setViewportSize({width,height});
              }
            }
            if (want("topics","info")) {
              if(!await loc(".bot-panel:visible").count()) await page.getByRole("button",{name:/展开 ?派派详情|Expand Pai Details/}).click();
              const panel=loc(".bot-panel:visible");
              if (want("topics")) {
                await panel.getByRole("button",{name:t("话题","Topics"),exact:true}).click();
                await panel.getByText(t("暂无进行中的话题","No active topics"),{exact:true}).waitFor();
                await check("topics",".bot-panel .panel-scroll",".sessions-empty");
              }
              if (want("info")) {
                await panel.getByRole("button",{name:t("信息","Info"),exact:true}).click();
                await panel.getByRole("button",{name:t("添加连接器","Add connector")}).waitFor();
                assert.equal(await panel.locator(".member-connector").count(),0);
                await shot("member-info");
              }
              if(mobile) await panel.locator(".panel-close").click();
              else if(await loc("dialog.drawer-right .panel-close").isVisible()) await loc("dialog.drawer-right .panel-close").click();
            }
          }

          const openLibrary=async (zh,en)=>{
            if(mobile) {
              await nav(t("我的","Me"));
              await loc(".profile-page").getByRole("button",{name:t(zh,en),exact:true}).click();
            } else await nav(t(zh,en));
          };
          if(want("skills","recommended","add")) {
            await openLibrary("技能","Skills");
            if(want("skills")) await check("skill-sidebar",".sidebar-scroll .river-empty",".sidebar-scroll .river-content",false,!mobile&&!scene);
            if(want("recommended")) {
              if(mobile) await closeList();
              await loc(".recommended-library .recommended-row").first().waitFor();
              await loc(".recommended-library input[type=search]").fill("no-matching-skill-fixture");
              await check("recommended-empty",".recommended-library .recommended-list",".recommended-library .recommended-empty");
              if(mobile) await loc(".mobile-empty-header .icon-button").first().click();
            }
            if(want("add")) {
              await loc(".sidebar-head.workspace-page-header:visible").getByRole("button",{name:t("添加技能","Add skill"),exact:true}).click();
              const dialog=loc(".add-skill-modal[open]");
              await dialog.locator(".recommended-row").first().waitFor();
              await dialog.getByRole("searchbox").fill("no-matching-skill-fixture");
              await check("recommended-modal",".add-skill-modal .recommended-list",".add-skill-modal .recommended-empty");
              await dialog.locator(".modal-title .icon-button").click();
              if(mobile) await closeList();
            }
          }
          if(want("tasks","schedules")) {
            await openLibrary("任务","Tasks");
            if(want("tasks")) await check("tasks",".workspace-tasks .river-empty",".workspace-tasks .river-content");
            if(want("schedules")) {
              await loc(".task-schedules").click();
              await check("schedules",".workspace-tasks .tasks-scroll",".schedules-empty",true);
            }
          }

          if (want("nodes")) {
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
          }
          if (want("no-members")) {
            // An empty member selection with the mobile header above it must also center.
            // Keep a historical session so first-time Host setup does not replace the workspace.
            const previous=await page.evaluate(async()=> (await import("/src/api/seed.ts")).previewSeed().sessions[0]);
            await patch({bots:[],sessions:[previous]});
            await loc('.main-area .river-empty[data-scene="call"]').waitFor();
            assert.equal(await loc(".river-empty:visible").count(),mobile?1:2);
            if(mobile) await check("no-members",".chat-sidebar .river-empty",".chat-sidebar .river-content");
            else await mainEmpty("no-members","call");
          }
          if (want("account")) {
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
          }
          assert.deepEqual(errors,[],prefix);
          console.log(prefix,scene ?? "all","passed");
        } finally {
          await context.close();
        }
      }
    assert(results.length > 0 || scene==="info", "No matching SKIFF_QA_CASE");
  } finally {
    await browser.close();
    writeFileSync(join(out,"geometry.json"),JSON.stringify(results,null,2));
  }
}
run().catch(error=>{console.error(error);process.exitCode=1;});

// Run against the Web production build. Chrome contexts and IPC fixtures are
// isolated from the desktop's real credentials and user data.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");

const out=process.env.SKIFF_QA_DIR||"/tmp/skiff-desktop-boot-web";
const url=process.env.SKIFF_QA_URL||"http://127.0.0.1:4197/";
const executablePath=process.env.CHROME_PATH||"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
mkdirSync(out,{recursive:true});

async function run(){
  const browser=await chromium.launch({executablePath,headless:true});
  try{
    for(const theme of ["light","dark"])for(const lang of ["zh","en"])for(const width of [1440,390]){
      const height=width===390?844:900;
      const context=await browser.newContext({viewport:{width,height},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US"});
      try{
        await context.addInitScript(({theme,lang})=>{
          localStorage.setItem("skiff.theme",theme);
          localStorage.setItem("skiff.language",lang);
          const session={token:"fixture-only",email:"fixture@example.test",name:"Fixture",loginId:"fixture-login",expiresAt:Date.now()+900000};
          const restoring={status:"restoring",session:null,email:session.email,name:session.name,loginId:session.loginId};
          const runner={running:false,configured:true,node_id:"fixture-node",name:"MacBook Pro",os_version:"macOS 15.4",agents:[{kind:"codex",enabled:true}]};
          window.fixtureOnline=false;
          Object.defineProperty(navigator,"onLine",{get:()=>window.fixtureOnline});
          window.skiffDesktop={
            isDesktop:true,hostname:"Fixture",
            serverSettings:async()=>({baseUrl:"http://127.0.0.1:4197",clientId:"fixture",proxyMode:"system",proxyUrl:""}),
            authSession:async()=>null,
            authState:async()=>restoring,
            retryAuthRestore:async()=>window.fixtureOnline?{status:"authenticated",session,email:session.email,loginId:session.loginId}:restoring,
            onAuthState:()=>()=>{},
            onAuthSession:()=>()=>{},
            runnerStatus:async()=>runner,
            configureRunner:async()=>runner,
            startRunner:async()=>({...runner,running:true}),
            probeLocalAgents:async({localOnly}={})=>localOnly?[{engine:"codex",found:true,runnable:true,available:true,version:"1.0",models:[{id:"fixture/model"}]}]:[],
            readAvatarCache:async()=>null,writeAvatarCache:async()=>true,
          };
          window.sawLogin=false;
          new MutationObserver(()=>{
            if(document.querySelector(".login-screen"))window.sawLogin=true;
          }).observe(document,{childList:true,subtree:true});
        },{theme,lang});
        const page=await context.newPage();
        const errors=[];
        page.on("pageerror",error=>errors.push(error.message));
        let networkReady=false,workspaceRequests=0,streamRequests=0;
        // Only fixture traffic is allowed. The renderer starts with no network,
        // then a synthetic online event restores its real remote API path.
        await page.route("**/api/**",route=>{
          if(!networkReady)return route.abort();
          const path=new URL(route.request().url()).pathname;
          if(path==="/api/me")return route.fulfill({json:{user_id:"fixture-user",subject:"fixture-user"}});
          if(path==="/api/v1/workspace"){
            workspaceRequests++;
            return route.fulfill({json:{bots:[{id:"fixture-bot",kind:"secretary",name:"Fixture assistant",avatar:""}],projects:[],groups:[],skills:[],nodes:[{node_id:"fixture-node",name:"MacBook Pro",device_type:"desktop",owned:true,online:true,supports_agents:true}],items:[],workers:[],connectors:[],sessions:[]}});
          }
          return route.fulfill({json:[]});
        });
        await page.route("**/notifications/stream",route=>{
          streamRequests++;
          return networkReady?route.fulfill({contentType:"text/event-stream",body:"event: ready\ndata: {}\n\n"}):route.abort();
        });
        await page.goto(url);
        const screen=page.locator('[data-auth-state="signed-in"][data-connection-state="offline"]');
        await screen.waitFor();
        assert.equal(await page.locator(".login-screen").count(),0);
        assert.equal(await page.evaluate(()=>window.sawLogin),false);
        await screen.getByRole("button",{name:lang==="zh"?"立即重试":"Retry now"}).waitFor();
        assert.equal(workspaceRequests,0);
        assert.equal(await page.evaluate(()=>document.documentElement.dataset.theme),theme);
        const bounds=await screen.locator(".offline-connection").boundingBox();
        assert.ok(bounds.x>=0&&bounds.x+bounds.width<=width&&bounds.y>=0&&bounds.y+bounds.height<=height);
        const file=join(out,`offline-${theme}-${lang}-${width}.png`);
        await page.screenshot({path:file,animations:"disabled"});
        console.log(file);
        if(width===1440){
          await screen.locator(".rail").getByRole("button",{name:lang==="zh"?"设备":"Devices",exact:true}).click();
          await screen.locator(".device-node-card").getByText("MacBook Pro",{exact:true}).waitFor();
          await screen.getByRole("button",{name:lang==="zh"?"管理智能体":"Manage agents"}).click();
          await page.getByRole("dialog").getByText("1.0",{exact:true}).waitFor();
          const scanFile=join(out,`offline-scan-${theme}-${lang}-${width}.png`);
          await page.screenshot({path:scanFile,animations:"disabled"});
          console.log(scanFile);
          await page.getByRole("dialog").getByRole("button",{name:lang==="zh"?"完成":"Done",exact:true}).click();
        }
        networkReady=true;
        await page.evaluate(()=>{window.fixtureOnline=true;window.dispatchEvent(new Event("online"));});
        await page.locator('[data-auth-state="signed-in"][data-connection-state="online"]').waitFor();
        await page.waitForRequest(request=>request.url().endsWith("/notifications/stream")).catch(()=>{});
        assert.ok(workspaceRequests>=1);
        assert.ok(streamRequests>=1);
        assert.equal(await page.locator(".offline-connection").count(),0);
        assert.equal(await page.evaluate(()=>window.sawLogin),false);
        assert.ok(errors.length===0,errors.join("\n"));
      }finally{await context.close();}
    }
  }finally{await browser.close();}
}

run().catch(error=>{console.error(error);process.exitCode=1;});

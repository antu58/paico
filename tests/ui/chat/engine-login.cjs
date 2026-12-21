const assert = require("node:assert/strict");
const {chromium}=require("playwright");

// Wrap only the preview service, never the app's login component or network client.
async function fixture(personal) {
  const module=performance.getEntriesByType("resource").find(item=>new URL(item.name).pathname==="/src/api/index.ts");
  const {api:cloud}=await import(module.name);
  if (cloud.mode!=="preview") throw Error("Preview required");
  const api={...cloud};
  const test = window.engine = {starts:[], cancels:0, saves:0};
  // Keep pending until the test browser explicitly approves this challenge.
  cloud.startCloudLogin = async (id,method) => {
    test.starts.push(method);
    if (test.failStart) throw Error("offline");
    const value = await api.startCloudLogin(id,method);
    test.current = {...value,auth_url:"https://example.invalid/authorization/"+test.starts.length};
    if (method==="device_code" && test.starts.length>1) test.current.user_code="DEMO-"+String(test.starts.length).padStart(4,"0");
    return test.current;
  };
  cloud.getCloudLogin = async (id,signal) => {
    if (test.offline) throw Error("offline");
    const terminal = status=>({session_id:id,expires_at:test.current.expires_at,status});
    if (test.hold) return new Promise(resolve=>{test.release=()=>resolve(terminal("completed"));});
    if (test.expire) return terminal("expired");
    if (!test.approved) return test.current;
    // Existing device preview finishes on its third read, updating the catalog.
    await api.getCloudLogin(id,signal);
    await api.getCloudLogin(id,signal);
    return api.getCloudLogin(id,signal);
  };
  cloud.cancelCloudLogin = id=>{test.cancels++; return api.cancelCloudLogin(id);};
  if (personal) {
    const short="Studio", long="International production design review team · Studio East";
    const keys = [short,long].map((name,i)=>({name,id:"key_"+i,provider:"openai-completions",status:"ready"}));
    const selected = {chat:{account_id:"key_0",model:"preview-chat"},exec:{account_id:"key_0",model:"preview-fast"}};
    cloud.listCloudAgents = async signal=>{
      const catalog=await api.listCloudAgents(signal);
      const accounts=catalog.accounts.map(a=>a.id==="oauth_google" ? {...a,quota:{scope:"user",
        windows:[{name:"5小时窗口",used_percent:22},{name:"7天窗口",used_percent:100}]}} : a);
      return {...catalog,...selected,accounts:[...accounts,...keys]};
    };
    cloud.cloudModels = async (id,signal)=>id.startsWith("key_")?
      {id,models:[{id:"preview-chat"},{id:"preview-fast"}]}:api.cloudModels(id,signal);
    cloud.updateCloudPreferences = async value=>{test.saves++;Object.assign(selected,value);};
  }
}

async function isolate(page, app, base) {
  const context=page.context();
  await context.route("**/*", r=>new URL(r.request().url()).origin===base?r.continue():r.abort());
  if (app) {
    await app.evaluate(({shell,BrowserWindow})=>{
      BrowserWindow.getAllWindows()[0].webContents.setWindowOpenHandler(()=>({action:"deny"}));
      globalThis.openRequests=0;
      shell.openExternal = async url=>{
        globalThis.openRequests++;
        if (new URL(url).hostname!=="example.invalid"||globalThis.blockOpen) throw Error("blocked");
      };
    });
  } else {
    await page.addInitScript(()=>{
      const open=window.open;
      window.open=(...args)=>window.blockOpen?null:open(...args);
    });
    await context.route("https://example.invalid/**",r=>r.fulfill({contentType:"text/html",body:"Preview"}));
  }
}

async function checkEngine(page,app,zh,snap) {
  if (app) {
    for (const bad of ["http://example.invalid","https://fixture@example.invalid"]) {
      assert.equal(await page.evaluate(url=>window.skiffDesktop.openCloudAuthorization(url),bad),false);
    }
    assert.equal(await app.evaluate(()=>globalThis.openRequests),0);
  }
  const panel=page.locator(".pai-engine-dialog");
  const defaults=panel.locator(".cloud-default");
  const [chat,exec]=[defaults.nth(0),defaults.nth(1)];
  const dialog=page.locator(".cloud-modal");
  const button=name=>dialog.getByRole("button",{name,exact:true});
  const add=panel.getByRole("button",{name:zh?"添加账号":"Add account",exact:true});
  const tool=panel.locator(".device-tool");
  const summary=async (card,name,model)=>{
    await card.getByText(name,{exact:true}).waitFor();
    await card.getByText(model,{exact:true}).waitFor();
  };
  await summary(chat,"Studio","preview-chat");
  await summary(exec,"Studio","preview-fast");
  const sections=[".cloud-storage",".cloud-default",".cloud-account-row",".cloud-key",".device-tool"];
  assert.deepEqual(await panel.locator(sections.join(",")).evaluateAll((els,selectors)=>
    els.map(el=>selectors.findLast(sel=>el.matches(sel))),sections),[
      ".cloud-storage",".cloud-default",".cloud-default",".cloud-account-row",".cloud-key",".cloud-key",".device-tool"
    ]);
  assert.equal(await panel.locator(".service-mark[aria-hidden=true]").count(),2);
  await snap("engine");
  const account=dialog.getByLabel(zh?"账号":"Account",{exact:true});
  const model=dialog.getByLabel(zh?"模型":"Model",{exact:true});
  await chat.click();
  await account.selectOption("key_1");
  await button(zh?"取消":"Cancel").click();
  await summary(chat,"Studio","preview-chat");
  assert.equal(await page.evaluate(()=>engine.saves),0);
  await exec.click();
  assert.equal(await model.inputValue(),"preview-fast");
  await account.selectOption("key_1");
  await model.selectOption("preview-chat");
  await snap("picker");
  await button(zh?"保存":"Save").click();
  await dialog.waitFor({state:"hidden"});
  await summary(exec,"International production design review team · Studio East","preview-chat");
  await summary(chat,"Studio","preview-chat");
  assert.equal(await page.evaluate(()=>engine.saves),1);
  const quota=panel.locator(".cloud-account-row .quota-window");
  assert.equal(await quota.count(),2);
  assert.deepEqual(await quota.locator(".quota-percent").allTextContents(),["78%","0%"]);
  await quota.last().scrollIntoViewIfNeeded();
  await snap("saved");
  if (!app) {
    const old=page.viewportSize();
    await page.setViewportSize({width:360,height:740});
    assert.ok(await exec.evaluate(el=>{
      const range=document.createRange();
      range.selectNodeContents(el.querySelector("span > span").firstChild);
      return range.getClientRects().length===1;
    }),"Account label wrapped");
    await snap("narrow");
    await page.setViewportSize(old);
  }
  await tool.scrollIntoViewIfNeeded();
  await tool.locator(".device-tool-account[title^='@fixture-']").waitFor();
  assert.ok(await panel.locator(".node-detail-scroll,.cloud-key,.device-tool").evaluateAll(els=>
    els.every(el=>el.scrollWidth<=el.clientWidth)));
  await snap("tools");
  const accountBox=await tool.locator(".device-tool-account").boundingBox();
  const disconnect=await tool.locator("button").boundingBox();
  assert.ok(accountBox.x+accountBox.width<=disconnect.x,"Tool account overlaps Disconnect");

  const code=button(zh?"复制设备码":"Copy code");
  const help=dialog.locator(".chatgpt-help");
  const primary=dialog.locator(".primary");
  const back=button(zh?"返回":"Back");
  const change=values=>page.evaluate(values=>{Object.assign(engine,values);},values);
  const resume=()=>page.evaluate(()=>window.dispatchEvent(new Event("focus")));
  const block=()=>app ? app.evaluate(()=>{globalThis.blockOpen=true;}) : page.evaluate(()=>{window.blockOpen=true;});
  const open=async ()=>{
    await add.click();
    await button("ChatGPT").click();
  };
  await change({failStart:true});
  await add.click();
  await snap("providers");
  await button("ChatGPT").click();
  await button(zh?"重试":"Retry").waitFor();
  await snap("retry");
  await change({failStart:false});
  await button(zh?"重试":"Retry").click();
  await code.waitFor();
  await snap("login");
  if (app) {
    const zoom=factor=>app.evaluate(({BrowserWindow},factor)=>BrowserWindow.getAllWindows()[0].webContents.setZoomFactor(factor),factor);
    const width=await page.evaluate(()=>innerWidth);
    await zoom(1.25);
    await page.waitForFunction(previous=>innerWidth<previous,width);
    await button(zh?"关闭":"Close").click({trial:true});
    await snap("large");
    await zoom(1);
  } else {
    const zoom=await page.addStyleTag({content:"html{zoom:1.25}"});
    await snap("large");
    await zoom.evaluate(el=>el.remove());
  }
  assert.deepEqual(await page.evaluate(()=>engine.starts),["device_code","device_code"]);

  await page.evaluate(()=>{testClipboard.fail=true;});
  await primary.click();
  await dialog.getByText(zh?"设备码未能复制":"Couldn’t copy device code").waitFor();
  await snap("denied");
  await page.evaluate(()=>{testClipboard.fail=false;});
  await code.press("Enter");
  const copy=()=>page.evaluate(()=>testClipboard.value);
  assert.equal(await copy(),"DEMO-0002");
  const visit=async ()=>{
    if (app) await primary.click();
    else {
      const popup=page.waitForEvent("popup");
      await primary.click();
      const tab=await popup;
      await tab.waitForURL("https://example.invalid/authorization/2");
      assert.equal(await tab.evaluate(()=>window.opener===null),true);
      await tab.close();
      await page.bringToFront();
    }
  };
  await visit();
  await dialog.getByText(zh?"等待 ChatGPT 确认":"Waiting for ChatGPT").waitFor();
  await snap("waiting");
  await page.evaluate(()=>{testClipboard.value="B";});
  await visit();
  assert.equal(await copy(),"DEMO-0002");
  await change({offline:true});
  await resume();
  await button(zh?"重新检查":"Check again").waitFor();
  await snap("offline");
  await change({offline:false});
  await button(zh?"重新检查":"Check again").click();
  await dialog.getByText(zh?"等待 ChatGPT 确认":"Waiting for ChatGPT").waitFor();
  await change({offline:true});
  await resume();
  await button(zh?"重新检查":"Check again").waitFor();
  await page.evaluate(()=>{engine.offline=false;window.dispatchEvent(new Event("online"));});
  await dialog.getByText(zh?"等待 ChatGPT 确认":"Waiting for ChatGPT").waitFor();
  assert.equal(await page.evaluate(()=>engine.starts.length),2);
  await change({expire:true});
  await resume();
  const renew=button(zh?"获取新设备码":"Get a new code");
  await renew.waitFor();
  assert.equal(await code.count(),0);
  await snap("expired");
  await change({expire:false,hold:true});
  await renew.click();
  await page.waitForFunction(()=>!!engine.release);
  await button(zh?"关闭":"Close").click();
  assert.equal(await page.evaluate(()=>engine.cancels),1);
  await change({hold:false});
  await open();
  await code.waitFor();
  await page.evaluate(()=>engine.release());
  await help.click();
  await snap("help");
  await dialog.getByRole("button",{name:zh?/^网页没打开/:/^Page didn’t open/}).click();
  await snap("address");
  await page.evaluate(()=>{testClipboard.delay=true;});
  await primary.click();
  await back.click();
  await page.evaluate(()=>{testClipboard.delay=false;testClipboard.resolve();});
  assert.equal(await page.getByText(zh?"授权网址已复制":"Authorization URL copied").count(),0);
  await block();
  await primary.click();
  const url=button(zh?"复制授权网址":"Copy authorization URL");
  await url.waitFor();
  await snap("blocked");
  if (app) assert.equal(await app.evaluate(()=>globalThis.openRequests),3);
  await button(zh?"重新打开网页":"Reopen page").click();
  await url.click();
  const address=await copy();
  assert.equal(address,"https://example.invalid/authorization/4");
  await code.click();
  assert.equal(await copy(),"DEMO-0004");
  assert.equal(await page.evaluate(()=>engine.starts.length),4);
  // Simulate another browser authorizing the same code while our popup failed.
  const browser=await chromium.launch({channel:"chrome"});
  try {
    const other=await browser.newPage();
    await other.route("**/*",r=>r.request().url()===address?r.fulfill({contentType:"text/html",body:"<input><button>Approve</button>"}):r.abort());
    await other.goto(address);
    await other.exposeFunction("approve",value=>page.evaluate(code=>{
      engine.approved=engine.current.user_code===code;
    },value));
    await other.evaluate(()=>{document.querySelector("button").onclick=()=>approve(document.querySelector("input").value);});
    await other.locator("input").fill(await copy());
    await other.locator("button").click();
    await page.waitForFunction(()=>engine.approved);
  } finally {await browser.close();}
  await resume();
  await panel.locator(".cloud-account-row").getByText("ChatGPT",{exact:true}).waitFor();
  assert.equal(await page.evaluate(()=>engine.starts.length),4);
  await snap("connected");
  await page.locator(".toast").first().waitFor({state:"hidden"});
  if (!app) {
    // Additional full-length capture. Ordinary viewport shots above keep the height cap.
    const viewport=page.viewportSize();
    await page.mouse.move(0,0);
    const height=await panel.evaluate(el=>{
      const scroll=el.querySelector(".node-detail-scroll");
      scroll.scrollTop=0;
      return el.offsetHeight+scroll.scrollHeight-scroll.clientHeight+2;
    });
    await page.setViewportSize({width:page.viewportSize().width,height:height+44});
    await panel.evaluate((el,height)=>{el.style.height=height+"px";},height);
    assert.ok(await panel.locator(".node-detail-scroll").evaluate(el=>el.scrollHeight<=el.clientHeight));
    await snap("long");
    await panel.evaluate(el=>el.style.removeProperty("height"));
    await page.setViewportSize(viewport);
  }
  await chat.click();
  if (await page.evaluate(()=>CSS.supports("appearance: base-select"))) {
    await account.click();
    await page.waitForFunction(()=>document.querySelector("select:open"));
    await snap("accounts-menu");
    assert.ok(await account.locator("option").evaluateAll(options=>options.every(option=>{
      const rect=option.getBoundingClientRect();
      return rect.left>=0&&rect.right<=innerWidth&&option.scrollWidth<=option.clientWidth;
    })),"Account menu exceeds the viewport");
    assert.equal(await account.locator("option[data-mark=google],option[data-mark=chatgpt]").count(),2);
    assert.equal(await account.locator("option[value^='key_'][data-mark]").count(),0);
    await page.keyboard.press("Escape");
  }
  await account.selectOption("oauth_google");
  await model.selectOption("gemini-pro");
  await button(zh?"保存":"Save").click();
  await dialog.waitFor({state:"hidden"});
  await summary(chat,"Google","gemini-pro");
  await chat.click();
  await dialog.locator(".service-mark[data-mark=google]").waitFor();
  assert.equal(await account.inputValue(),"oauth_google");
  await snap("google");
}
module.exports={fixture,isolate,checkEngine};

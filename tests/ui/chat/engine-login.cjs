const assert=require("node:assert/strict");

// Only the identity/provider transport is simulated. Operations uses its real
// sign-in component and a synthetic challenge with no external destination.
async function operations(page,base,zh,snap,repeat) {
  const root="/api/v1/admin/cloud-providers";
  const chat={account_id:"oauth_google",model:"gemini-pro"};
  const accounts=[
    {provider:"google",id:"oauth_google",name:"Google",added:true,status:"ready",methods:["browser"]},
    {provider:"openai-codex",id:"oauth_openai-codex",methods:["browser","device_code"],status:"disconnected"},
    {provider:"openai-completions",id:"key_studio",name:"Studio",status:"ready"},
  ];
  const catalog={accounts,chat};
  const challenge={session_id:"a".repeat(32),status:"pending",flow:"device_code",user_code:"DEMO-1234",
    auth_url:"https://example.invalid/approve",expires_at:new Date(Date.now()+600000).toISOString()};
  let phase="pending",starts=0;
  await page.route(base+"/**",route=>{
    const req=route.request(),url=new URL(req.url()),path=url.pathname;
    const send=json=>route.fulfill({json});
    if(path==="/oauth2/authorize")return route.fulfill({status:302,headers:{Location:base+"/operations/?code=fixture&state="+url.searchParams.get("state")}});
    if(path==="/oauth2/token")return send({access_token:"preview-only"});
    if(path==="/identity-api/api/me")return send({is_admin:true});
    if(!path.startsWith(root))return route.fallback();
    const id=url.searchParams.get("account_id");
    if(id)return send({id,models:[
      {id:"gemini-pro",thinking:["low","high","off"],exec_thinking:{state:"auto",value:"off"}},
      {id:"fixed",exec_thinking:{state:"unsupported"}},
      {id:"unknown",exec_thinking:{state:"unknown"}},
    ]});
    if(path===root&&req.method()==="GET")return send(catalog);
    if(path===root+"/defaults"){
      Object.assign(catalog,req.postDataJSON());
      return route.fulfill({status:204});
    }
    if(path.endsWith("login/start")){
      assert.equal(req.postDataJSON().method,"device_code");
      starts++;
      return send(challenge);
    }
    if(path===root+"/login/"+challenge.session_id){
      if(phase==="offline")return route.abort();
      if(phase==="pending")return send(challenge);
      Object.assign(accounts[1],{added:true,status:"ready",quota:{scope:"user",windows:[{name:"5h",used_percent:22}]}});
      return send({...challenge,status:"completed"});
    }
    return route.abort();
  });
  await page.goto(base+"/operations/#skiff-cloud-agents-panel");
  const btn=name=>page.getByRole("button",{name,exact:true});
  const dialog=page.locator("dialog[open]").last();
  const save=()=>btn(zh?"保存":"Save").click();
  await page.locator(".ops-provider-defaults .cloud-default").last().click();
  await dialog.locator("select").first().selectOption("oauth_google");
  const model=dialog.locator("select").nth(1),levels=dialog.locator('input[name=thinking]');
  await model.selectOption("gemini-pro");
  assert.deepEqual(await levels.evaluateAll(rows=>rows.map(row=>row.value)),["low","high","off"]);
  assert.ok(await dialog.locator('input[value=off]').isChecked());
  await dialog.locator('input[value=high]').check();
  await snap("admin-default");
  await save();
  await dialog.waitFor({state:"hidden"});
  assert.deepEqual(catalog.exec,{...chat,thinking:"high"});
  await page.locator(".ops-provider-defaults .cloud-default").last().click();
  await dialog.locator('input[value=high]:checked').waitFor({state:"attached"});
  await model.selectOption("unknown");
  assert.ok(await btn(zh?"保存":"Save").isDisabled());
  await dialog.locator(".cloud-error button").waitFor();
  await model.selectOption("fixed");
  assert.equal(await levels.count(),0);
  assert.ok(await dialog.locator("fieldset.ops-effort").evaluate(el=>el.disabled));
  assert.equal(await dialog.locator(".ops-effort span").innerText(),zh?"不可调节":"Not adjustable");
  await save();
  await dialog.waitFor({state:"hidden"});
  assert.deepEqual(catalog.exec,{account_id:chat.account_id,model:"fixed"});
  await btn(zh?"添加 API Key":"Add API key").click();
  await dialog.locator('input[type=password]').waitFor();
  await snap("admin-key");
  await page.keyboard.press("Escape");
  await btn(zh?"登录账号":"Sign in").click();
  await dialog.getByText("ChatGPT",{exact:true}).click();
  const copy=page.locator(".chatgpt-code");
  await copy.waitFor();
  assert.equal(await dialog.locator("button.primary").count(),1);
  await snap("admin-login");
  await page.locator(".toast:not([data-passive])").waitFor({state:"hidden"});
  await repeat(copy,challenge.user_code,zh?"设备码已复制":"Device code copied");
  await snap("admin-copy");
  phase="offline";
  await page.waitForTimeout(3000);
  assert.equal(await copy.locator("code").textContent(),challenge.user_code);
  await snap("admin-offline");
  phase="approved";
  const retry=dialog.getByRole("button",{name:zh?"重试":"Retry",exact:true});
  if(await retry.isVisible())await retry.click();
  await dialog.waitFor({state:"hidden",timeout:16000});
  assert.equal(starts,1);
  await page.locator(".ops-table").getByText("ChatGPT",{exact:true}).first().waitFor();
  await page.locator(".ops-table .quota-percent").first().waitFor();
  await snap("admin-pool");
}

exports.checkEngine=async function(page,app,zh,snap,base,repeat) {
  const start=async()=>{
    await page.goto(base+"/?previewCloud=pool");
    await page.locator("[data-auth-state=signed-in]").waitFor();
  };
  await start();
  const mobile=await page.locator(".mobile-nav").isVisible();
  await page.locator(mobile?".mobile-nav":".rail").getByRole("button",{name:zh?"设备":"Devices",exact:true}).click();
  await page.locator(".device-node-card").filter({hasText:zh?"云电脑":"Cloud Computer"}).click();
  const panel=page.locator(".cloud-computer");
  const cards=panel.locator(".cloud-agent-edit");
  await cards.filter({hasText:"gemini-fast"}).waitFor();
  assert.equal(await cards.count(),6);
  assert.equal(await panel.locator(".cloud-account-row,.cloud-key,input[type=password],.quota-percent,.quota-track").count(),0);
  assert.match(await cards.first().innerText(),/Google/);
  await snap("defaults");
  await panel.locator(".device-tool").last().scrollIntoViewIfNeeded();
  await snap("tools");
  const modal=page.locator("dialog.user-model");
  const choose=async()=>{
    await modal.getByRole("searchbox").fill("gemini-pro");
    await modal.getByRole("button",{name:"gemini-pro",exact:true}).click();
    await modal.getByRole("button",{name:zh?"高":"High",exact:true}).click();
  };
  const save=async()=>{
    await modal.getByRole("button",{name:zh?"保存":"Save",exact:true}).click();
    await modal.waitFor({state:"hidden"});
  };
  await cards.first().click();await choose();await snap("exec");await save();
  await cards.filter({hasText:"gemini-pro"}).waitFor();
  if(!app&&mobile)await page.setViewportSize({width:1140,height:850});
  await start();
  await snap("workspace");
  if (!await page.locator(".bot-panel").isVisible())await page.getByRole("button",{name:zh?/展开\s*派派详情/:/Expand Pai Details/}).first().click();
  const info=page.locator(".bot-panel");
  await info.getByRole("button",{name:zh?"信息":"Info",exact:true}).click();
  const bot=info.locator(".cloud-choice");
  await bot.filter({hasText:"gemini-pro"}).waitFor();
  assert.match(await bot.innerText(),zh?/中/:/Medium/);
  await bot.click();
  await modal.locator(".user-source").click();
  await page.getByRole("menuitemradio",{name:"OpenAI"}).waitFor();
  await snap("pai-sources");
  await page.keyboard.press("Escape");
  await page.locator(".user-sources").waitFor({state:"hidden"});
  await choose();await snap("pai-model");await save();
  await bot.filter({hasText:zh?"高":"High"}).waitFor();
  await snap("pai");
  await page.keyboard.press("Control+,");
  await page.locator(".settings-dialog").getByText(zh?"Token 统计":"Token Usage",{exact:true}).click();
  await snap("usage");
  if(!app){
    if(mobile)await page.setViewportSize({width:390,height:850});
    await operations(page,base,zh,snap,repeat);
  }
};

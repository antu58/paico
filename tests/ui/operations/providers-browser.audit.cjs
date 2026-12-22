// npm --prefix apps/web run build, then run with NODE_PATH for Playwright and SKIFF_QA_DIR.
const assert = require("node:assert/strict");
const {resolve, join} = require("node:path");
const {chromium} = require("playwright");
const dist = resolve(__dirname, "../../../apps/web/dist");
const origin = "https://paico.example.test";
const providers = "/api/v1/admin/cloud-providers";

async function audit(browser, lang, theme) {
  const page = await browser.newPage({viewport:{width:1320,height:840}, colorScheme:theme, locale:lang, serviceWorkers:"block", reducedMotion:"reduce"});
  page.setDefaultTimeout(4000);
  const shot = (name, target = page) => target.screenshot({path:join(process.env.SKIFF_QA_DIR, [lang,theme,name].join("-")+".png")});
  const errors = [], writes = [];
  const account_id = "oauth_openai-codex", model = "gpt-5.2", long = "research-".repeat(12)+"v2";
  const accounts = [
    {id:account_id,provider:"openai-codex",added:true,status:"ready",quota:{windows:[{name:"7d",used_percent:25,resets_at:new Date(Date.now()+400000000).toISOString()}]}},
    {id:"oauth_google",provider:"google",added:true,status:"ready"},
    {id:"key_test",provider:"openai-completions",name:"Qwen Plan",status:"ready"},
    {id:"oauth_github-copilot",provider:"github-copilot",status:"disconnected"},
  ];
  const catalog = {accounts,chat:{account_id,model,thinking:"medium"},exec:{account_id,model,thinking:"high"}};
  page.on("pageerror",e=>errors.push(e.message));
  await page.route("**/*",route=>{
    const request=route.request(), url=new URL(request.url()), path=url.pathname;
    const send=json=>route.fulfill({json});
    assert.equal(url.origin,origin);
    if(path==="/oauth2/authorize")return route.fulfill({status:302,headers:{Location:origin+"/operations/?code=sample&state="+url.searchParams.get("state")}});
    if(path==="/oauth2/token")return send({access_token:"fixture"});
    if(path==="/identity-api/api/me")return send({is_admin:true});
    if(path===providers){
      const id=url.searchParams.get("account_id");
      return send(id?{id,models:[{id:id==="key_test"?long:model,thinking:["low","medium","high"]},{id:"fixed"}]}:catalog);
    }
    if(path===providers+"/defaults"&&request.method()==="PATCH"){
      writes.push(request.postDataJSON());
      Object.assign(catalog,writes.at(-1));
      return route.fulfill({status:204});
    }
    if(["/operations/","/theme-init.js","/icon-light.svg","/icon-dark.svg"].includes(path)||path.startsWith("/assets/"))return route.fulfill({path:join(dist,path==="/operations/"?"index.html":path)});
    errors.push(path);
    return route.abort();
  });
  await page.goto(origin+"/operations/#skiff-cloud-agents-panel");
  const cards=page.locator(".cloud-default"), dialog=page.locator("dialog[open]");
  const selects=dialog.getByRole("combobox"), account=selects.first(), models=selects.nth(1);
  const radio=value=>dialog.locator('input[name=thinking][value='+value+']');
  const layout=async()=>assert.deepEqual(await page.locator("main,aside,.ops-table,dialog,.modal-body").evaluateAll(nodes=>
    nodes.filter(n=>n.scrollWidth>n.clientWidth+1).map(n=>n.className)),[]);
  await cards.last().waitFor();
  assert.equal(await page.locator("aside button").count(),1);
  assert.equal(await page.locator("aside > a,.ops-brand button").count(),0);
  assert.equal(await page.locator(".ops-provider small").last().innerText(),"API Key");
  assert.equal(await page.locator(".ops-provider > svg").count(),1);
  assert.equal((await cards.first().boundingBox()).width,(await cards.last().boundingBox()).width);
  await layout();
  const testButtons=await page.locator("tbody .ops-actions button:first-child").evaluateAll(nodes=>nodes.map(n=>n.getBoundingClientRect().x));
  assert.equal(new Set(testButtons).size,1);
  await shot("page");
  await page.getByRole("button",{name:/^(登录账号|Sign in)$/}).click();
  await dialog.getByText("GitHub Copilot").waitFor();
  await page.keyboard.press("Escape");
  await page.getByRole("button",{name:/^(添加 API Key|Add API key)$/}).click();
  await dialog.locator("input[type=password]").waitFor();
  await page.keyboard.press("Escape");
  await cards.last().click();
  await radio("high").waitFor();
  assert.equal(await selects.count(),2);
  for(const select of [account,models]){
    const [box,arrow]=await Promise.all([select.boundingBox(),select.locator("..").locator("svg").boundingBox()]);
    const inset=box.x+box.width-arrow.x-arrow.width;
    assert.ok(inset>=12&&inset<=16&&Math.abs(box.y+box.height/2-arrow.y-arrow.height/2)<1);
    assert.ok(await select.evaluate(s=>parseFloat(getComputedStyle(s).paddingRight)>=36));
  }
  await models.click();
  await shot("expanded",dialog);
  await models.getByRole("option",{name:model,exact:true}).click();
  assert.ok(await models.evaluate(n=>getComputedStyle(n).outlineStyle==="none"));
  await page.mouse.move(0,0);
  await shot("click",dialog);
  await page.keyboard.press("Shift+Tab");
  await page.keyboard.press("Tab");
  assert.ok(await models.evaluate(n=>n.matches(":focus-visible")&&getComputedStyle(n).outlineColor===getComputedStyle(n.parentElement.querySelector("svg")).color));
  await shot("keyboard",dialog);
  if(lang==="zh"&&theme==="light"){
    await page.emulateMedia({forcedColors:"active"});
    await shot("contrast",dialog);
    await page.emulateMedia({forcedColors:"none"});
  }
  await page.keyboard.press("Tab");
  await page.keyboard.press("ArrowLeft");
  assert.ok(await radio("medium").isChecked());
  await dialog.locator(".ops-clear").click();
  assert.equal(await dialog.getByRole("radio").count(),0);
  await dialog.getByRole("button",{name:/^(取消|Cancel)$/}).click();
  assert.deepEqual(writes,[]);
  await cards.first().click();
  assert.ok(await radio("medium").isChecked());
  await shot("chat",dialog);
  await models.selectOption("fixed");
  if(lang==="zh"&&theme==="light")await shot("fixed",dialog);
  assert.equal(await dialog.getByRole("radio").count(),0);
  await dialog.locator(".modal-title button").click();
  assert.deepEqual(writes,[]);
  for(const action of [".toggle",".text-button"]){
    await page.locator("tbody tr").last().locator(action).click();
    await dialog.locator(".danger").waitFor();
    await page.keyboard.press("Escape");
  }
  await cards.first().click();
  await account.selectOption("key_test");
  assert.equal(await account.locator("option:checked").innerText(),"Qwen Plan");
  if(lang==="zh"&&theme==="light"){
    await models.selectOption(long);
    await shot("custom-name",dialog);
  }
  await page.keyboard.press("Escape");
  accounts[2].name=long;
  accounts.push({id:"key_test2",name:"Archive",provider:"google",status:"disabled"},{id:"oauth_anthropic",provider:"anthropic",added:true,status:"reauth"});
  await page.locator(".ops-refresh").click();
  await page.locator(".ops-provider bdi").getByText(long).waitFor();
  await page.mouse.move(0,0);
  await page.setViewportSize({width:1121,height:800});
  await layout();
  await shot("statuses");
  await cards.last().click();
  await account.selectOption("key_test");
  await models.selectOption(long);
  await radio("low").check();
  await page.setViewportSize({width:390,height:844});
  await layout();
  await shot("long",dialog);
  assert.ok(await selects.evaluateAll(nodes=>nodes.every(n=>n.scrollWidth<=n.clientWidth+1)));
  await dialog.locator(".modal-footer .primary").click();
  await dialog.waitFor({state:"hidden"});
  assert.deepEqual(writes,[{exec:{account_id:"key_test",model:long,thinking:"low"}}]);
  await page.locator(".toast").waitFor({state:"hidden",timeout:6000});
  await layout();
  await page.mouse.move(0,0);
  await shot("narrow");
  await page.setViewportSize({width:320,height:540});
  await layout();
  await cards.last().click();
  await radio("low").waitFor();
  await layout();
  if(lang==="en"&&theme==="dark")await shot("compact",dialog);
  await page.keyboard.press("Escape");
  await page.locator(".ops-theme").click();
  await page.reload();
  await cards.last().waitFor();
  assert.equal(await page.locator("html").getAttribute("data-theme"),theme==="light"?"dark":"light");
  assert.ok((await cards.last().textContent()).includes(long));
  assert.deepEqual(errors,[]);
  await page.close();
  console.log("PASS",lang,theme);
}

(async()=>{
  const browser=await chromium.launch({channel:"chrome"});
  try{
    console.log(browser.version());
    for(const lang of ["zh","en"])for(const theme of ["light","dark"])await audit(browser,lang,theme);
  }finally{await browser.close();}
})();

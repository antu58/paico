// Run with NODE_PATH resolving Playwright after a remote build using VITE_BASE_PATH=/skiff/.
// Isolated local fixtures. Intercept every request, including the initial navigation.
const assert=require("node:assert/strict");
const {chromium}=require("playwright");
const {mkdirSync,writeFileSync}=require("node:fs");
const {join,resolve}=require("node:path");
const origin="https://paico.example.test";
const dist=resolve(__dirname,process.env.SKIFF_QA_WEB_DIST||"../../../apps/web/dist"),out=process.env.SKIFF_QA_DIR;
mkdirSync(out,{recursive:true});
const results=[];

async function audit(browser,scene,width,height,lang,theme){
  const page=await browser.newPage({viewport:{width,height},locale:lang==="zh"?"zh-CN":"en-US",colorScheme:theme,serviceWorkers:"block",reducedMotion:"reduce"});
  const t=(zh,en)=>lang==="zh"?zh:en,prefix=["ops",scene,theme,lang,width].join("-");
  const loc=s=>page.locator(s);
  const button=(scope,name)=>scope.getByRole("button",{name,exact:true});
  const errors=[],writes=[];
  const result={prefix,errors};
  const skill={id:"example",name:t("发布检查","Release check"),slug:"release-check",scope:"both",content:"# Checklist",sort_order:20,
    description:t("整理发布前的检查项。","Review a release before publishing."),enabled:true,files:[{path:"references/check.md",content:"Checklist"}]};
  const push="/push/v1/admin/apps/skiff/channels",skills="/api/v1/admin/recommended-skills";
  const contact=lang==="zh"?"a***@example.test":"12******0000";
  let policy={registration_mode:"open",user_invite_quota:0};
  const registration={policies:0,created:0,revoked:0};
  const personal={id:"member",code_hint:"••••GH78",creator_type:"user",creator_user_id:"user-203",
    effective_max_uses:2,used_count:1,remaining_uses:1,active:true,status:"active"};
  const invites=[personal];
  let sends=0,changes=0,attempts=0;
  page.setDefaultTimeout(5000);
  page.on("pageerror",e=>errors.push(e.message));
  await page.clock.install();
  await page.addInitScript(({theme,lang})=>{
    localStorage.setItem("skiff.theme",theme);
    localStorage.setItem("skiff.language",lang);
    sessionStorage.setItem("paico.operations.pending",JSON.stringify({state:"sample",verifier:"sample",created:Date.now()}));
  },{theme,lang});
  await page.route("**/*",async route=>{
    const req=route.request(),url=new URL(req.url()),path=url.pathname;
    assert.equal(url.origin,origin);
    const json=(body,status=200)=>route.fulfill({json:body,status});
    if(path==="/oauth2/token")return json({access_token:"sample"});
    if(path==="/identity-api/api/me")return json({id:"me",is_admin:true});
    if(path==="/admin/users")return json({users:[{id:"sample",name:t("示例用户","Demo user")}],total:1,offset:0});
    if(path==="/admin/registration-policy") {
      if(req.method()==="PUT") {policy=req.postDataJSON(); registration.policies++;}
      return json(policy);
    }
    if(path==="/admin/invite-codes"){
      if(req.method()==="POST"){
        const {max_uses,note}=req.postDataJSON();
        const created={id:"team",code:"SAMP7E2345",code_hint:"••••2345",creator_type:"admin",creator_user_id:"me",
          effective_max_uses:max_uses,used_count:0,remaining_uses:max_uses,active:true,status:"active",note};
        registration.created++;
        invites.unshift(created);
        return json(created,201);
      }
      const rows=invites.filter(row=>["status","creator_type"].every(key=>!url.searchParams.get(key)||url.searchParams.get(key)===row[key]));
      return json({invite_codes:rows,offset:0,total:rows.length});
    }
    if(path==="/admin/invite-codes/member/uses"||path==="/admin/invite-codes/long/uses")return json({uses:[{invited_user_id:"a1a2b3c4-d5e6-42b5-8765-bb4567a8abcd",used_at:"2026-01-01T10:00:00Z"}],offset:0,total:1});
    if(path==="/admin/invite-codes/team/revoke"&&req.method()==="POST"){
      registration.revoked++;
      Object.assign(invites[0],{active:false,status:"revoked",code:undefined,remaining_uses:0});
      return json({id:"team",status:"revoked"});
    }
    if(path==="/admin/users/sample"){
      changes++;
      return changes===1?json({error:"reauthentication_required"},428):json({});
    }
    if(path==="/api/reauth/verification-codes"){
      sends++;
      return sends===2?json({},429):json({status:"sent",identifier:contact});
    }
    if(path==="/api/reauth")return ++attempts===1?json({error:"reauthentication_failed"},401):json({});
    if(path===push)return json({channels:[{channel:"apns",environment:"production",enabled:true,credentials_configured:true,
      public_config:{bundle_id:"com.paico.app",sandbox_key_id:"",other:"keep"}}]});
    if([push+"/apns",skills,skills+"/example"].includes(path) && req.method()!=="GET"){
      writes.push(req.postDataJSON());
      return json({});
    }
    if(path===skills)return json({skills:[skill]});
    if(path===skills+"/example")return json(skill);
    if(path.startsWith("/skiff/")){
      const file=resolve(dist,path==="/skiff/operations/"?"index.html":path.slice(7));
      assert.ok(file.startsWith(dist+"/"));
      return route.fulfill({path:file});
    }
    errors.push("Unexpected route "+path);
    return route.abort();
  });
  const shot=async scene=>{
    await page.mouse.move(1,1);
    await page.screenshot({path:join(out,prefix+"-"+scene+".png"),animations:"disabled"});
  };
  const panel=id=>loc('a[href="#'+id+'"]').click();
  const closeToast=async()=>{
    await loc(".toast-close").first().click();
    // Independent saves have the same success label. Advance past duplicate suppression.
    await page.clock.fastForward(5000);
  };
  const modal=loc("dialog.ops-modal[open]:visible");
  try {
    await page.goto(origin+"/skiff/operations/?code=sample&state=sample");
    if(scene==="verify"||scene==="all"){
      await loc("tbody [aria-haspopup=menu]").click();
      await page.getByRole("menuitem",{name:t("禁用账号","Disable account")}).click();
      await modal.locator("button.danger").click();
      const verify=loc(".ops-verify");
      await verify.waitFor();
      assert.equal(await modal.count(),1);
      assert.ok((await verify.innerText()).includes(contact));
      const resend=verify.locator(".text-button"),code=verify.locator("input");
      assert.ok(await resend.isDisabled());
      await shot("verify");
      await code.fill("000000");
      await verify.locator(".primary").click();
      await verify.locator("[role=alert]").waitFor();
      assert.equal(changes,1);
      await page.clock.fastForward(61000);
      await code.clear();
      await shot("verify-retry");
      await resend.click();
      await verify.getByText(t("请求频繁，请稍后重试","Too many requests. Try again later.")).waitFor();
      await resend.click();
      await page.waitForFunction(()=>document.querySelector(".ops-verify .text-button").textContent.includes("s)"));
      assert.equal(await code.inputValue(),"");
      await code.fill("000000");
      await verify.locator(".primary").click();
      await closeToast();
      assert.deepEqual([sends,changes,attempts],[3,2,2]);
    }
    if(scene.startsWith("skill-")||scene==="all"){
      await panel("skiff-skills-panel");
      for(const edit of scene==="all"?[false,true]:[scene==="skill-edit"]){
        if(edit) await button(page,t("编辑","Edit")).click();
        else await button(page,t("新建推荐技能","New skill")).click();
        const editor=loc(".ops-skill-editor");
        await editor.waitFor();
        if(!edit){
          await editor.locator(".form-grid input").first().fill(t("界面验收","UI review"));
          await editor.locator('[placeholder="skill-name"]').fill("ui-review");
          await editor.locator(".code-textarea").fill("# Review");
          await editor.locator(".ops-skill-scroll").evaluate(el=>el.scrollTop=0);
          await shot("skill");
        }
        await editor.locator(".task-filters button").last().click();
        await button(editor,t("新增文件","Add file")).click();
        const path=editor.locator(".ops-file-editor input");
        await path.waitFor();
        assert.ok(await path.evaluate(el=>el===document.activeElement));
        await path.fill("references/guide.md");
        await editor.locator(".code-textarea").fill(t("检查浅色、深色主题和常用屏幕尺寸。","Check both themes and common screen sizes."));
        const gap=await editor.evaluate(el=>{
          const footer=el.querySelector("footer").getBoundingClientRect();
          const content=el.querySelector(".code-textarea").getBoundingClientRect();
          const path=el.querySelector(".ops-file-editor input").getBoundingClientRect();
          const body=el.querySelector(".ops-skill-scroll");
          if(body.scrollWidth>body.clientWidth || body.parentElement.scrollWidth>body.parentElement.clientWidth) return -1;
          const scroll=body.getBoundingClientRect();
          return Math.round(Math.min(footer.top-content.bottom,scroll.bottom-content.bottom,path.top-scroll.top,innerHeight-footer.bottom));
        });
        assert.ok(gap>=0,String(gap));
        result[edit?"editGap":"newGap"]=gap;
        await shot(edit?"skill-edit-file":"skill-new-file");
        await editor.locator(".task-filters button").first().click();
        await editor.locator(".modal-footer .primary").click();
        await closeToast();
        const saved=writes.at(-1);
        assert.equal(saved.files.length,1);
        assert.equal(saved.files[0].path,"references/guide.md");
        assert.equal(saved.content,edit?skill.content:"# Review");
      }
    }
    if(scene==="registration"||scene==="all"){
      await panel("registration-panel");
      await page.evaluate(()=>Object.defineProperty(navigator,"clipboard",{value:{writeText:text=>{window.copied=text;}}}));
      await loc('input[value="invite_only"]').check();
      const quota=loc('[name="user_invite_quota"]');
      assert.equal(await quota.inputValue(),"0");
      await quota.fill("2");
      await loc('main button[type="submit"]').click();
      await closeToast();
      assert.deepEqual(policy,{registration_mode:"invite_only",user_invite_quota:2});
      const capture=async name=>{
        assert.ok(await page.evaluate(()=>[...document.querySelectorAll("main,nav,.ops-table,dialog,.modal-body,.modal-footer")].every(el=>
          el.scrollWidth<=el.clientWidth+1&&el.getBoundingClientRect().right<=innerWidth+1&&el.getBoundingClientRect().left>=-1)));
        await shot(name);
      };
      await loc(".ops-heading .primary").click();
      await modal.locator('[name="max_uses"]').fill("5");
      await modal.locator('[name="note"]').fill(t("设计团队","Design team"));
      await capture("create");
      await modal.locator('[type="submit"]').click();
      await modal.locator(".account-secret button").click();
      assert.ok(await page.evaluate(()=>window.copied===document.querySelector("dialog code").textContent));
      await loc('.toast[data-passive][data-tone="success"]').waitFor();
      await capture("created");
      await page.clock.fastForward(5000);
      await page.keyboard.press("Escape");
      await loc("tbody tr").nth(1).waitFor();
      assert.equal(invites[0].effective_max_uses,5);
      await capture("list");
      await loc('[name="creator_type"]').selectOption("user");
      await loc("tbody tr").nth(1).waitFor({state:"detached"});
      await loc("tbody tr button").first().click();
      await modal.getByText(/^a1a2b3c4/).waitFor();
      await capture("uses");
      await page.keyboard.press("Escape");
      await loc('[name="creator_type"]').selectOption("admin");
      const revoke=loc("tbody tr").filter({hasText:"2345"}).locator(".danger-text");
      await revoke.click();
      await capture("revoke");
      await page.keyboard.press("Escape");
      assert.ok(await revoke.evaluate(el=>el===document.activeElement));
      assert.equal(invites[0].status,"active");
      await revoke.click();
      await modal.locator("button.danger").click();
      await closeToast();
      await loc("tbody").getByText(t("已作废","Revoked")).waitFor();
      assert.ok(!(await loc("tbody").innerText()).includes("SAMP7E"));
      assert.equal(await revoke.count(),0);
      assert.equal(invites[0].status,"revoked");
      assert.deepEqual(registration,{policies:1,created:1,revoked:1});
      result.registration=registration;
      if(scene==="registration" && width>1000) {
        const note="x".repeat(500);
        invites.push({id:"long",creator_type:"admin",creator_user_id:"another",code_hint:"••••5678",note,
          effective_max_uses:2147483647,used_count:1000000000,remaining_uses:1147483647,
          expires_at:"2099-10-10T15:05:05Z",active:true,status:"active"});
        await page.setViewportSize({width:872,height});
        await loc('[name="status"]').selectOption("active");
        const count=loc("tbody").getByText("1147483647",{exact:true});
        await count.waitFor();
        assert.ok(await count.evaluate(cell=>{
          const value=document.createRange();
          value.selectNodeContents(cell);
          const table=cell.closest(".ops-table");
          return value.getClientRects().length===1 && table.scrollWidth<=table.clientWidth+1;
        }));
        await loc("tbody tr button").first().click();
        await modal.getByText(note,{exact:true}).waitFor();
        await page.keyboard.press("Escape");
      }
    }
    if(scene==="push"||scene==="all"){
      await panel("push-panel");
      await button(page,t("配置","Configure")).first().click();
      const switchTo=env=>button(modal,env).click();
      const field=name=>modal.locator('[name="'+name+'"]');
      await field("key_id").waitFor();
      assert.ok(!await field("sandbox_key_id").isVisible());
      await shot("production");
      await switchTo(t("沙箱环境","Sandbox"));
      assert.ok(!await field("key_id").isVisible());
      await shot("sandbox");
      // Use distinct disposable strings only after capturing empty credential fields.
      await field("sandbox_key_id").fill("second");
      await field("sandbox_private_key_p8").fill("sample B");
      await switchTo(t("生产环境","Production"));
      await field("key_id").fill("first");
      await field("private_key_p8").fill("sample A");
      await switchTo(t("沙箱环境","Sandbox"));
      assert.equal(await field("sandbox_key_id").inputValue(),"second");
      await modal.locator(".modal-footer .primary").click();
      await closeToast();
      const saved=writes.at(-1);
      assert.equal(saved.environment,"sandbox");
      assert.equal(saved.public_config.other,"keep");
      assert.equal(saved.public_config.key_id,"first");
      assert.equal(saved.public_config.sandbox_key_id,"second");
      assert.equal(saved.credentials.private_key_p8,"sample A");
      assert.equal(saved.credentials.sandbox_private_key_p8,"sample B");
    }
    assert.deepEqual(errors,[]);
    results.push({...result,changes,sends,attempts});
    console.log("PASS",prefix);
  }finally{await page.close();}
}

(async()=>{
  const {selectMatrix}=require("../../shared/browser.cjs");
  // A full audit reuses the signed-in page for all form paths.
  const scenes=process.env.SKIFF_QA_CASE==="all"?["all"]:["verify","skill-new","skill-edit","push","registration"];
  const cases=selectMatrix(scenes,[[1440,900,"zh"],[1280,800,"en"],[390,844,"zh"],[390,844,"en"]],["light","dark"]);
  const browser=await chromium.launch({channel:"chrome"});
  try{
    for(const row of cases) await audit(browser,...row);
  }finally{
    writeFileSync(join(out,"operations.json"),JSON.stringify(results,null,2));
    await browser.close();
  }
})().catch(e=>{console.error(e);process.exitCode=1;});

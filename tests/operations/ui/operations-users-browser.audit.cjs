// Run against the public build and a test-only entry. No server, real session or live requests.
const assert = require("node:assert/strict");
const {mkdirSync, mkdtempSync, readFileSync, rmSync} = require("node:fs");
const {join, resolve} = require("node:path");
const {chromium} = require("playwright");
const web = resolve(__dirname, "../../../apps/web");
const out = process.env.SKIFF_QA_DIR;
const dist = resolve(web, process.env.SKIFF_QA_WEB_DIST || "dist");
const origin = "https://ops.example.test";
mkdirSync(out, {recursive:true});

async function fixtureBuild(dir) {
  const {build} = await import(require.resolve("vite", {paths:[web]}));
  await build({root:web, base:"/skiff/", logLevel:"error", build:{outDir:dir, copyPublicDir:false},
    plugins:[{name:"fixture", enforce:"pre", load(id) {
      if (id === join(web,"src/main.tsx")) return `
        import {createRoot} from "react-dom/client";
        import {Box, Folder} from "lucide-react";
        import "./styles.css";
        import {HostSync} from "./api/hostSync";
        import {IdentityPage} from "./operations/IdentityPage";
        import sample from "../../../packages/protocol/testdata/host-v1/http.json";
        const sync = new HostSync(), body = sample.managed.body;
        window.grant = enabled => {
          sync.connection(enabled);
          if (!enabled) return;
          const batch = sync.begin();
          batch.publish(batch.decode({...body,onboarding:{...body.onboarding,extensions:{operations_panels:true}}},false));
        };
        window.grant(true);
        const registered = {
          "operations.panels":[["reports",Box,"报表","Reports"],["files",Folder,"文件","Files"]].map(([id,icon,zh,en]) =>
            ({id, icon, label:{zh,en}, Panel:({lang})=><h1>{lang==="zh"?zh:en}</h1>})),
          "operations.userRowActions":[{id:"view",label:{zh:"查看资料",en:"View details"},
            Dialog:({subject,close})=><button autoFocus data-subject={subject} onClick={close}>OK</button>}]
        };
        createRoot(document.getElementById("root")).render(<IdentityPage extensions={{sync,registered}} login={false}/>);
      `;
    }}]});
}

async function audit(browser, dir, width, lang, theme, extended, desktop=false) {
  const page = await browser.newPage({viewport:{width,height:width<500?800:880},colorScheme:theme,
    reducedMotion:"reduce",serviceWorkers:"block"});
  page.setDefaultTimeout(4500);
  const zh = lang==="zh";
  const users = ["Ari","Robin","Dana","Lee"].map((name,i)=>({id:String(i),name,sub:"id-"+i,
    is_admin:i===0||i===2,disabled:i===3,email:name.toLowerCase()+"@example.test"}));
  const writes = [], errors = [];
  let deny = false, roles = [];
  page.on("pageerror", e=>errors.push(e.message));
  await page.addInitScript(({lang,extended,desktop})=>{
    if(desktop) window.skiffDesktop={};
    localStorage.setItem("skiff.language",lang);
    sessionStorage.setItem("paico.operations.pending",JSON.stringify({state:"sample",verifier:"sample",created:Date.now(),
      panel:extended||desktop?"#files":"#users-panel"}));
  },{lang,extended,desktop});
  await page.route("**/*", route=>{
    const req=route.request(), url=new URL(req.url()), path=url.pathname;
    const json=(json,status=200)=>route.fulfill({json,status});
    if(url.origin!==origin) return route.abort();
    if(path==="/oauth2/token") return json({access_token:"fixture"});
    if(path==="/identity-api/api/me") return json(users[0]);
    if(path==="/admin/users") return deny ? json({},403) : json({users,total:users.length,offset:0});
    if(path==="/admin/users/1/roles") {
      if(req.method()==="PUT") roles=req.postDataJSON().roles;
      return json({roles});
    }
    if(path==="/admin/users/2" && req.method()==="PATCH") {
      writes.push(req.postDataJSON());
      if(writes.length===1) return json({},409);
      return json(Object.assign(users[2],writes.at(-1)));
    }
    if(path==="/api/v1/admin/recommended-skills") return json({skills:[{id:"guide",name:zh?"整理文档":"Organize documents",
      slug:"organize",description:zh?"按主题归类文档":"Group documents by topic",scope:"both",enabled:true,source_type:"manual",sort_order:1}]});
    if(path==="/push/v1/admin/apps/skiff/channels") return json({channels:[{channel:"apns",enabled:true,credentials_configured:true,environment:"sandbox"}]});
    if(path.startsWith("/skiff/")) {
      const file=path==="/skiff/operations/"?"index.html":path.slice(7);
      const base=file.startsWith("assets/")||file==="index.html"?dir:dist;
      assert.ok(resolve(base,file).startsWith(base+"/"));
      return route.fulfill({path:join(base,file)});
    }
    errors.push(path);
    return route.abort();
  });
  const loc = selector=>page.locator(selector);
  const key = name=>page.keyboard.press(name);
  const row = loc("tbody tr").nth(2), more = row.locator("[aria-haspopup=menu]");
  const menu = page.getByRole("menu");
  const prefix=[width,theme,lang].join("-");
  const shot = async name=>{
    assert.ok(await page.evaluate(()=>[...document.querySelectorAll("main,nav,.ops-table,dialog,.popover")].every(el=>
      el.scrollWidth<=el.clientWidth+1 && el.getBoundingClientRect().right<=innerWidth+1)));
    if(name==="roles" || name==="menu" || (name==="confirm" ? theme==="light" : extended && process.env.SKIFF_QA_CASE==="all")) {
      await page.mouse.move(0,0);
      await page.screenshot({path:join(out,prefix+"-"+name+".png"),animations:"disabled"});
    }
  };
  try {
    await page.goto(origin+"/skiff/operations/?code=sample&state=sample");
    await loc("nav a").first().waitFor();
    assert.equal(await loc("nav a").count(),extended?6:4);
    if(desktop) {
      await more.click();
      assert.equal(await menu.getByRole("menuitem").count(),3);
      assert.equal(new URL(page.url()).hash,"#users-panel");
      assert.deepEqual(errors,[]);
      console.log("PASS desktop flag");
      return;
    }
    const panel = async id=>{
      await loc('nav a[href="#'+id+'"]').click();
      await loc("main#"+id).waitFor();
      assert.equal(await loc("dialog").count(),0);
    };
    if(extended) {
      await loc("main#files").waitFor();
      await panel("reports");
      if(width>500 && zh) await shot("extension");
      await page.evaluate(()=>window.grant(false));
      await loc("main#users-panel").waitFor();
      assert.equal(await loc("nav a").count(),4);
      await page.evaluate(()=>window.grant(true));
    }
    await more.waitFor();
    assert.ok(await loc("main").evaluate(el=>parseFloat(getComputedStyle(el).paddingLeft)<=28));
    assert.equal(await loc("tbody td mark").count(),0);
    assert.equal(await row.locator("button").count(),1);
    const search=loc("input[type=search]");
    await search.fill("ROBIN");
    assert.equal(await loc("tbody tr").count(),1);
    await search.clear();
    await loc("tbody tr").first().locator("button").click();
    assert.equal(await menu.locator("button:disabled").count(),2);
    await key("Escape");
    await more.focus();
    await key("Enter");
    await menu.waitFor();
    await shot("menu");
    await key("ArrowDown");
    if(extended) {
      await key("Enter");
      await loc('main > [data-subject="id-2"]').waitFor();
      assert.equal(await menu.count(),0);
      await page.evaluate(()=>window.grant(false));
      await loc("[data-subject]").waitFor({state:"detached"});
      await more.and(loc(":focus")).waitFor({timeout:2000});
      await page.evaluate(()=>window.grant(true));
      await more.click();
    }
    await key("Escape");
    await more.and(loc(":focus")).waitFor({timeout:2000});
    await key("Enter");
    await key("Enter");
    const modal=loc("dialog[open]");
    await modal.waitFor();
    assert.match(await modal.innerText(),/立即下线|signed out immediately/);
    await shot("confirm");
    await key("Escape");
    await modal.waitFor({state:"detached"});
    assert.equal(writes.length,0);
    await more.and(loc(":focus")).waitFor({timeout:2000});
    for(const success of [false,true]) {
      await more.click();
      await menu.getByRole("menuitem").first().click();
      await modal.locator(".danger").click();
      await modal.waitFor({state:"detached"});
      await more.and(loc(":focus")).waitFor({timeout:2000});
      assert.equal(await row.locator("td").nth(2).innerText(),success?(zh?"用户":"User"):(zh?"管理员":"Administrator"));
      if(!success) {
        await loc("[role=alert]").first().waitFor();
        if(width>500 && zh) await shot("rollback");
      }
      await loc(".toast-close").first().click();
    }
    assert.deepEqual(writes,[{is_admin:false},{is_admin:false}]);
    await more.click();
    await menu.getByRole("menuitem").first().click();
    await modal.locator(".primary").waitFor();
    if(width<500 && !zh) await shot("grant");
    await modal.locator(".modal-footer .secondary").click();
    assert.equal(writes.length,2);
    const openRoles = async () => {
      await loc("tbody tr").nth(1).locator("[aria-haspopup=menu]").click();
      await menu.getByRole("menuitem",{name:zh?"运维权限":"Operations roles"}).click();
      await modal.locator("[name=role]").first().waitFor();
    };
    await openRoles();
    for (const box of await modal.locator("[name=role]").all()) await box.check();
    await shot("roles");
    await modal.locator(".primary").click();
    await modal.waitFor({state:"detached"});
    assert.deepEqual(roles,["release","model","sales"]);
    await openRoles();
    assert.equal(await modal.locator("[name=role]:checked").count(),3);
    for (const box of await modal.locator("[name=role]").all()) await box.uncheck();
    await modal.locator(".primary").click();
    await modal.waitFor({state:"detached"});
    assert.deepEqual(roles,[]);
    await panel("skiff-skills-panel");
    await loc("tbody tr").first().waitFor();
    if(theme==="light") await shot("skills");
    await panel("push-panel");
    await loc("tbody button:enabled").first().waitFor();
    assert.ok((await loc("tbody tr").first().innerText()).includes(zh?"沙箱环境":"Sandbox"));
    if(theme==="dark") await shot("push");
    deny=true;
    await loc('nav a[href="#users-panel"]').click();
    await loc(".ops-center").waitFor();
    assert.equal(await loc("nav,button,dialog,[role=menu]").count(),0);
    if(width<500 && theme==="dark") await shot("denied");
    assert.deepEqual(errors,[]);
    console.log("PASS",prefix,extended?"extended":"public");
  } finally { await page.close(); }
}

(async()=>{
  const {selectCases} = require("../../shared/browser.cjs");
  const rows = [[1280,"light","en"]];
  for (const width of [1560,375]) for (const theme of ["light","dark"])
    for (const lang of ["zh","en"]) rows.push([width,theme,lang]);
  const cases = selectCases(rows);
  const extended = ([width,theme,lang]) => width !== 1280 && (theme==="light")===(lang==="zh");
  if (cases.some(row=>row[0]!==1280 && !extended(row)))
    assert(readFileSync(join(dist,"index.html"),"utf8").includes('src="/skiff/assets/'), "Expected VITE_BASE_PATH=/skiff/ public build");
  const fixture = cases.some(row => row[0]===1280 || extended(row)) && mkdtempSync(join(out,"../fixture-"));
  let browser;
  try {
    if (fixture) await fixtureBuild(fixture);
    browser = await chromium.launch({channel:"chrome"});
    console.log(browser.version());
    for (const row of cases) {
      const [width,theme,lang] = row;
      const desktop = width===1280;
      await audit(browser,desktop || extended(row) ? fixture : dist,width,lang,theme,extended(row),desktop);
    }
  } finally {
    try { await browser?.close(); }
    finally { if (fixture) rmSync(fixture, {recursive:true,force:true}); }
  }
})().catch(error=>{ console.error(error); process.exitCode=1; });

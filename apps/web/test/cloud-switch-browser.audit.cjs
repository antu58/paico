// VITE_MODE=preview npm --prefix apps/web run dev -- --port 4372
// npm --prefix apps/desktop run build, then run with Playwright on NODE_PATH.
const { chromium, _electron } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, mkdtempSync, rmSync } = require("node:fs");
const { tmpdir } = require("node:os");
const { join, resolve } = require("node:path");

const base = new URL(process.env.SKIFF_QA_URL || "http://127.0.0.1:4372/");
assert(["localhost","127.0.0.1"].includes(base.hostname));
const out = process.env.SKIFF_QA_DIR || "/tmp/paico-cloud-agent-loading-review";
mkdirSync(out, {recursive:true});

async function check(page, surface, theme, lang) {
  const zh = lang === "zh";
  const mobile = surface === "mobile";
  const name = surface + "-" + theme;
  const shot = state => page.screenshot({path:join(out,name+"-"+state+".png")});
  page.setDefaultTimeout(10000);
  await page.addInitScript(({theme,lang})=>{
    localStorage.setItem("skiff.theme",theme);
    localStorage.setItem("skiff.language",lang);
  },{theme,lang});
  await page.goto(new URL("?previewCloud=personal", surface==="electron" ? page.url() : base).href);
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  // Only the in-memory Preview API is patched. Resolve each PATCH from the test.
  await page.evaluate(async()=>{
    const entry = performance.getEntriesByType("resource").find(item=>new URL(item.name).pathname==="/src/api/index.ts");
    const {api} = await import(entry?.name ?? "/src/api/index.ts");
    if (api.mode !== "preview") throw Error("Expected Preview");
    const login = await api.startCloudLogin("claude");
    await api.submitCloudLogin(login.session_id,"preview-code");
    await api.getCloudLogin(login.session_id);
    let invalidated = false;
    const list = api.listCloudAgents.bind(api);
    api.listCloudAgents = async (signal,engine) => {
      const catalog = await list(signal,engine);
      // The invalidation also applies to background reads until PATCH succeeds.
      if (engine === "codex") invalidated = true;
      if (invalidated) {
        return {...catalog,chat_selection:null,exec_selection:null};
      }
      return catalog;
    };
    const original = api.updateCloudPreferences.bind(api);
    window.writes = [];
    api.updateCloudPreferences = async value => {
      window.writes.push(value);
      await new Promise((resolve,reject)=>{
        window.releaseWrite = ok => ok ? resolve() : reject(Error("offline"));
      });
      const result = await original(value);
      invalidated = false;
      return result;
    };
  });
  const release = ok => page.evaluate(ok=>window.releaseWrite(ok),ok);
  await page.locator(mobile?".mobile-nav":".rail").getByRole("button",{name:zh?"设备":"Devices",exact:true}).click();
  await page.locator(".context-sidebar:visible .device-node-card").filter({hasText:zh?"云电脑":"Cloud Computer"}).click();
  const cards = page.locator(".cloud-model-card");
  const chat = cards.first().locator("select"), exec = cards.last().locator("select");
  await exec.nth(2).waitFor();
  await page.locator(".cloud-model-cards").scrollIntoViewIfNeeded();
  const geometry = () => cards.locator("select").evaluateAll(rows=>rows.map(row=>{
    const {x,y,width,height}=row.getBoundingClientRect();
    const css = getComputedStyle(row);
    if (!["left","start"].includes(css.textAlign)) throw Error("Expected left-aligned text");
    const textX = x + parseFloat(css.borderLeftWidth) + parseFloat(css.paddingLeft);
    return [textX,y,width,height];
  }));
  const values = group => group.evaluateAll(rows=>rows.map(row=>[row.value,row.disabled]));
  const baseline = await geometry(), other = await values(exec);
  assert.equal(baseline.length,6);
  await shot("before");
  await chat.first().selectOption("claude");
  const loading = zh?"加载中…":"Loading...";
  assert.deepEqual(await values(chat),[["claude",true],[loading,true],[loading,true]]);
  assert.equal(await cards.first().locator(".cloud-spinner").count(),2);
  assert.equal(await chat.nth(1).getByText("Codex Mini").count(),0);
  assert.deepEqual(await values(exec),other);
  assert.deepEqual(await geometry(),baseline);
  await shot("loading");
  await release(true);
  await cards.first().locator("[aria-busy]").first().waitFor({state:"hidden"});
  const ready = [["claude",false],["claude-sonnet",false],["medium",false]];
  assert.deepEqual(await values(chat),ready);
  assert.deepEqual(await geometry(),baseline);
  await page.locator(".toast-close").first().click();
  await shot("ready");
  await chat.first().selectOption("codex");
  await release(false);
  const toast = page.locator('.toast-copy[role="alert"]');
  await toast.waitFor();
  await toast.evaluate(node=>Promise.all(node.parentElement.getAnimations().map(animation=>animation.finished)));
  assert.match(await toast.innerText(), /模型保存失败|Couldn’t save the model/);
  assert((await toast.boundingBox()).y < 160);
  assert.deepEqual(await values(chat),ready);
  assert.deepEqual(await values(exec),other);
  assert.deepEqual(await geometry(),baseline);
  await shot("rollback");
  // Overlapping edits must issue ordered writes with the first receipt preserved.
  await exec.first().selectOption("claude");
  assert.deepEqual(await values(chat),ready);
  await chat.first().selectOption("codex");
  assert.equal(await page.evaluate(()=>window.writes.length),3);
  await release(true);
  await page.waitForFunction(()=>window.writes.length===4);
  assert.equal(await page.evaluate(()=>window.writes[3].exec.model),"claude-opus");
  await release(true);
  await cards.locator("[aria-busy]").first().waitFor({state:"hidden"});
  assert.equal(await exec.nth(1).inputValue(),"claude-opus");
  await chat.nth(1).selectOption("codex-fast");
  await release(true);
  await cards.first().locator("select:enabled").first().waitFor();
  assert.deepEqual((await values(chat))[2],[zh?"不可调节":"Not adjustable",true]);
  assert.deepEqual(await geometry(),baseline);
  // The second card must also survive a failure of the first queued change.
  await chat.first().selectOption("claude");
  await exec.first().selectOption("codex");
  await release(false);
  await page.waitForFunction(()=>window.writes.length===7);
  assert.equal(await page.evaluate(()=>window.writes[6].chat.model),"codex-fast");
  await release(true);
  await cards.locator("[aria-busy]").first().waitFor({state:"hidden"});
  assert.equal(await chat.nth(1).inputValue(),"codex-fast");
  assert.deepEqual(await values(exec),other);
  await page.getByRole("button",{name:zh?"刷新 Codex":"Refresh Codex",exact:true}).click();
  await page.waitForFunction(()=>document.querySelectorAll(".cloud-model-card").length===2 && [...document.querySelectorAll(".cloud-model-card")].every(card=>card.querySelector("select").value===""));
  await chat.first().selectOption("claude");
  assert.equal(await page.evaluate(()=>window.writes.length),7);
  assert.deepEqual(await values(chat),ready);
  await exec.first().selectOption("codex");
  await page.waitForFunction(()=>window.writes.length===8);
  assert.equal(await page.evaluate(()=>window.writes[7].chat.model),"claude-sonnet");
  await release(false);
  await cards.locator("[aria-busy]").first().waitFor({state:"hidden"});
  assert.deepEqual(await values(chat),ready);
  assert.equal(await exec.first().inputValue(),"");
  await exec.first().selectOption("codex");
  // An edit on the first card while the pair is being repaired must queue.
  await chat.first().selectOption("codex");
  assert.equal(await page.evaluate(()=>window.writes.length),9);
  await release(true);
  await page.waitForFunction(()=>window.writes.length===10);
  assert.equal(await page.evaluate(()=>window.writes[9].exec.model),"codex-max");
  await release(true);
  await cards.locator("[aria-busy]").first().waitFor({state:"hidden"});
  assert.equal(await chat.nth(1).inputValue(),"codex-mini");
  assert.deepEqual(await values(exec),other);
  assert.deepEqual(await geometry(),baseline);
  console.log(name, "passed [textX,y,width,height]", JSON.stringify(baseline));
}

async function run() {
  const browser = await chromium.launch({channel:"chrome",headless:true});
  try {
    for (const surface of ["web","mobile"]) for (const theme of ["light","dark"]) {
      const mobile = surface==="mobile";
      const page = await browser.newPage({viewport:mobile?{width:390,height:920}:{width:1440,height:960},hasTouch:mobile});
      try { await check(page,surface,theme,mobile?"en":"zh"); }
      finally { await page.close(); }
    }
  } finally { await browser.close(); }

  const desktop = resolve(__dirname,"../../desktop");
  const profile = mkdtempSync(join(tmpdir(),"paico-cloud-"));
  const app = await _electron.launch({
    executablePath:require(join(desktop,"node_modules/electron")),
    args:[desktop,"--user-data-dir="+profile],
    env:{...process.env,SKIFF_WEB_URL:base.href},
  });
  try {
    const page = await app.firstWindow();
    await page.waitForURL("http://127.0.0.1:**");
    await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1360,900));
    for (const theme of ["light","dark"]) await check(page,"electron",theme,"zh");
  } finally { await app.close(); rmSync(profile,{recursive:true,force:true}); }
}
run().catch(error=>{console.error(error);process.exitCode=1;});

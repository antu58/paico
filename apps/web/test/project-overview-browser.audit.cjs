// Run against the isolated preview build, with Playwright on NODE_PATH.
const assert = require("node:assert/strict");
const {mkdirSync, writeFileSync} = require("node:fs");
const {join, resolve} = require("node:path");
const {chromium, _electron} = require("playwright");
const {resolveDesktopTestUserData, assertDesktopUserData} = require("../../desktop/test/auth-session-harness.cjs");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4287/";
assert.equal(new URL(url).hostname, "127.0.0.1");
const out = process.env.SKIFF_QA_DIR || "/tmp/paico-project-cards-review/project-overview";
mkdirSync(out, {recursive:true});
const results = [];

async function audit(page, platform, lang, theme, width, height) {
  const prefix = [platform, width, lang, theme].join("-");
  const errors = [];
  page.setDefaultTimeout(7000);
  page.on("pageerror", error => errors.push(error.message));
  const shot = name => page.screenshot({path:join(out, prefix+"-"+name+".png"), animations:"disabled"});
  await page.locator("[data-auth-state=signed-in]").waitFor();
  await page.waitForFunction(() => localStorage.getItem("skiff.preview.v2"));
  await page.evaluate(({lang,theme}) => {
    localStorage.setItem("skiff.language", lang);
    localStorage.setItem("skiff.theme", theme);
    const state = JSON.parse(localStorage.getItem("skiff.preview.v2"));
    const notes = state.projects.find(p => p.project_id === "project-notes");
    const titles = lang === "zh" ? ["设计规范","移动端体验","发布日志","新手引导","用户研究","团队文档与共享资料整理"]
      : ["Design system","Mobile experience","Release notes","Onboarding","Research","Team documentation and shared materials"];
    const summaries = lang === "zh" ? ["维护组件、图标与排版规范。","验证手机与平板布局。","","梳理首次登录流程。","收集与分析使用反馈。","同步资料并更新索引。"]
      : ["Maintain typography and components.","Test phone and tablet layouts.","","Review first login.","Collect feedback.","Refresh the index."];
    titles.forEach((name,i) => state.projects.push({...notes, project_id:"sample-"+i, code:"P-00"+(i+4),
      created_at:"2026-12-01T09:00:00Z", name, description:summaries[i], bot_ids:i===2 ? [] : [state.bots[i%3].bot_id]}));
    localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
  },{lang,theme});
  await page.reload();
  await page.locator("html[data-theme="+theme+"]").waitFor();
  if(width<768) await page.locator(".mobile-nav button").last().click();
  await page.locator(width < 768 ? ".profile-page" : ".rail")
    .getByRole("button",{name:lang==="zh" ? "项目" : "Projects", exact:true}).click();
  const grid = page.locator(".projects-grid");
  await grid.locator(".project-summary").first().waitFor();
  await page.evaluate(() => Promise.all(Array.from(document.images,img => img.decode().catch(()=>{}))));
  const metrics = await grid.evaluate(el => {
    const cards = [...el.children].map(card => {
      const {x,y,width,height} = card.getBoundingClientRect();
      const hit = [[10,10],[width-10,height-10],[width/2,height/2]].every(([dx,dy]) =>
        document.elementFromPoint(x+dx,y+dy)?.closest("button") === card.querySelector("button"));
      return {x,y,width,height,hit,summary:card.querySelector(".project-summary").textContent};
    });
    const group = document.querySelector(".group-card").getBoundingClientRect().height;
    const header = document.querySelector(".projects-top").getBoundingClientRect().height;
    return {cards, group, header, overflow:el.parentNode.scrollWidth-el.parentNode.clientWidth,
      columns:cards.filter(c => c.y===cards[0].y).length};
  });
  const {cards, columns, header, group, overflow} = metrics;
  assert.equal(columns, width < 640 ? 1 : width < 1100 ? 2 : 3);
  assert.equal(overflow,0);
  assert.equal(new Set(cards.map(c => c.height)).size,1);
  assert.ok(cards.slice(0,columns).every(c => c.hit && c.height>=44));
  assert.ok(group >= 44 && group < cards[0].height);
  if (width >= 768) assert.equal(header,42);
  assert.match(cards[1].summary,/受阻|Blocked/);
  assert.match(cards[2].summary,/无进行中任务|No active tasks/);
  assert.equal(await grid.locator(".project-task-history,.structured-task,.project-activity-list,.task-more").count(),0);
  await page.mouse.move(2,2);
  await shot("grid");
  const first = grid.locator(".project-card").first();
  await first.click({position:{x:cards[0].width-20, y:cards[0].height-20}});
  const drawer = page.locator(".project-drawer");
  await drawer.locator(".project-activity-list").first().waitFor();
  assert.equal(await drawer.locator(".structured-task").count(),4);
  await shot("tasks");
  await drawer.getByRole("button",{name:lang==="zh" ? "资料" : "Details", exact:true}).click();
  await drawer.locator(".project-device-row").first().waitFor();
  await shot("info");
  await page.keyboard.press("Escape");
  await drawer.waitFor({state:"hidden"});
  await first.locator("button").focus();
  await page.keyboard.press("Enter");
  await drawer.locator(".project-task-history").waitFor();
  assert.deepEqual(errors,[]);
  results.push({prefix,width,height,...metrics});
  console.log("PASS", prefix, columns, cards[0].height);
}

(async()=>{
  const browser = await chromium.launch({channel:"chrome"});
  try {
    for(const [width,height] of [[1440,900],[820,960],[390,844],[320,740],[639,900],[640,900],
      [768,960],[960,900],[1099,900],[1100,900],[1280,800]]) {
      for (const theme of ["light","dark"]) {
        const lang = [320,639,640,1099,1100,1280].includes(width) ? "en" : "zh";
        const page = await browser.newPage({viewport:{width,height}, colorScheme:theme, reducedMotion:"reduce"});
        await page.addInitScript(lang=>localStorage.setItem("skiff.language",lang),lang);
        try { await page.goto(url); await audit(page,"chrome",lang,theme,width,height); }
        finally { await page.close(); }
      }
    }
  } finally { await browser.close(); }
  for (const theme of ["light","dark"]) {
    const profile = resolveDesktopTestUserData();
    let app;
    try {
      app = await _electron.launch({executablePath:require("../../desktop/node_modules/electron"),
        args:[resolve(__dirname,"../../desktop"),"--user-data-dir="+profile.userData,"--disable-gpu"],
        env:{...process.env, SKIFF_WEB_URL:url, SKIFF_GATEWAY_URL:"http://127.0.0.1:1", SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")}});
      await assertDesktopUserData(app,profile.userData);
      const page = await app.firstWindow();
      await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setContentSize(1440,900));
      const [width,height] = await page.evaluate(()=>[innerWidth,innerHeight]);
      await audit(page,"electron","zh",theme,width,height);
    } finally { await app?.close(); profile.cleanup(); }
  }
})().catch(error=>{console.error(error);process.exitCode=1;})
  .finally(()=>writeFileSync(join(out,"metrics.json"), JSON.stringify(results,null,2)));

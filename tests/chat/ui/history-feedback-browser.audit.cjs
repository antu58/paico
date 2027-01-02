// Run against a local preview build with NODE_PATH pointing to Playwright.
const assert = require("node:assert/strict");
const {selectCases} = require("../../shared/browser.cjs");
const {mkdirSync} = require("node:fs");
const {join} = require("node:path");

const paths = ["name", "summary", "feishu-new", "feishu", "wecom-new", "wecom", "hook-new", "hook", "rotate"];
async function audit(page, {url, width, theme, lang, path, stacked, retry = false, out, platform = "chrome"}) {
  const t = (zh, en) => lang === "zh" ? zh : en;
  const mobile = width < 768;
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  page.on("console", msg => { if (msg.type() === "error") errors.push(msg.text()); });
  page.setDefaultTimeout(5000);
  const button = (scope, name) => scope.getByRole("button", {name, exact:true});
  const panel = page.locator(".bot-panel:visible");
  const modal = page.locator("dialog.modal[open]");
  const toast = page.locator(".toast");
  const prefix = [platform, width, lang, theme].join("-");
  async function shot(scene) {
    if (!out) return;
    await page.screenshot({path:join(out, prefix + "-" + scene + ".png"), animations:"disabled",
      mask:[page.locator(".webhook-credential pre")], maskColor:"#777b84"});
  }
  await page.addInitScript(({lang, theme}) => {
    localStorage.setItem("skiff.theme", theme);
    localStorage.setItem("skiff.language", lang);
    // Keep preview values off the system clipboard.
    Object.defineProperty(navigator, "clipboard", {configurable:true,value:{writeText: async text => { window.copied = text; }}});
  }, {lang, theme});
  await page.goto(url);
  await page.locator('.app-shell[data-auth-state="signed-in"]').waitFor();
  if (path === "history") {
    await page.evaluate(() => {
      const data = JSON.parse(localStorage.getItem("skiff.preview.v2"));
      const row = data.sessions.find(s => s.session_id === "session-release-notes");
      const base = {bot_id:row.bot_id, status:"idle", needs_you:false, has_unread:false, unread_count:0, topic_status:"active",
        last_message_at:new Date().toISOString(), updated_at:new Date().toISOString(), messages:[], last_message_preview:""};
      data.sessions.unshift({...base, session_id:"review-1", title:"Release notes", messages:[row.messages[0]], last_message_preview:"Approved"},
        {...base, session_id:"review-2", title:"Backlog", needs_you:true, has_unread:true, unread_count:1},
        {...base, session_id:"review-3", title:"Empty"});
      localStorage.setItem("skiff.preview.v2", JSON.stringify(data));
    });
    await page.reload();
  }
  if (mobile && !await page.locator(".sidebar-pai-main:visible").count()) await page.locator(".mobile-list-button").click();
  await page.locator(".sidebar-pai-main:visible").filter({hasText:t("开发派派","Dev Pai")}).click();
  await page.locator(".chat-heading").getByText(t("开发派派","Dev Pai"),{exact:true}).waitFor({state:"attached"});
  if (!await panel.count()) {
    if (mobile) await page.locator(".topbar-actions button").last().click();
    else await button(page, t("展开派派详情","Expand Pai Details")).click();
  }
  if (path === "history") {
    await button(panel,t("话题","Topics")).click();
    const trash = title => button(panel, t("话题操作 ","Topic actions ") + title);
    const remove = async target => {
      await target.click();
      await page.locator(".agent-menu").getByText(t("删除话题","Delete topic"),{exact:true}).click();
    };
    const read = trash("Release notes");
    await read.waitFor();
    const box = await read.boundingBox();
    if (mobile) assert(box.width >= 44 && box.height >= 44);
    await button(panel,t("标为已读","Mark as read")).first().waitFor();
    await button(panel,t("标为已处理","Mark as resolved")).first().waitFor();
    if (!mobile) await read.hover();
    await shot("history");
    await remove(read);
    await modal.getByText(t("确认删除话题","Delete topic?"),{exact:true}).waitFor();
    const text = await modal.innerText();
    assert(text.includes("Release notes") && text.includes(t("无法恢复","can’t be recovered")));
    if (lang === "en") assert(!/\p{Script=Han}/u.test(text));
    await shot("confirm");
    await button(modal,t("取消","Cancel")).click();
    await remove(read);
    await button(modal,t("确认删除","Delete")).click();
    await read.waitFor({state:"detached"});
    await remove(trash("Empty"));
    await trash("Empty").waitFor({state:"detached"});
    assert.equal(await modal.count(),0);
  } else {
    await panel.locator(".member-profile-heading").waitFor();
    const names = {feishu:t("研发群","Engineering"),wecom:t("客户服务","Customer support"),hook:t("发布事件","Release events")};
    const card = name => panel.locator(".member-connector").filter({has:page.getByText(name,{exact:true})});
    async function action(name, label) {
      await card(name).locator("[aria-haspopup=menu]").click();
      await card(name).getByRole("menuitem",{name:label,exact:true}).click();
    }
    if (stacked) {
      await action(names.hook,t("测试连接","Test connection"));
      await toast.waitFor();
    }
    const [kind, create] = path.split("-");
    const profile = kind === "name" || kind === "summary";
    const rotate = kind === "rotate";
    const result = rotate || path === "hook-new";
    const value = "Review " + path;
    const trigger = profile ? panel.locator(".member-profile-heading [aria-haspopup=menu]") : create ?
      button(panel,t("添加连接器","Add connector")) : card(names[rotate ? "hook" : kind]).locator("[aria-haspopup=menu]");
    if (profile) {
      await trigger.click();
      await page.locator(".agent-menu button").nth(kind === "name" ? 0 : 2).click();
      await modal.locator("input, textarea").fill(value);
    } else {
      if (create) {
        const channels = {feishu:t("飞书","Feishu"),wecom:t("企业微信","WeCom"),hook:t("自定义 Webhook","Custom Webhook")};
        await trigger.click();
        await panel.getByRole("menuitem",{name:channels[kind],exact:true}).click();
        if (kind !== "hook") await modal.getByRole("switch",{name:t("启用连接器","Enable connector")}).click();
      } else await action(names[rotate ? "hook" : kind],rotate ? t("轮换密钥","Rotate secret") : t("编辑","Edit"));
      if (!rotate) await modal.getByLabel(t("名称","Name"),{exact:true}).fill(value);
    }
    assert.equal(await toast.count(), Number(stacked));
    const submit = modal.locator("button[type=submit]");
    if (retry) {
      // Reject one preview write without touching any real account or connector.
      await page.evaluate(() => {
        const original = Storage.prototype.setItem;
        Storage.prototype.setItem = function (key, value) {
          if (key === "skiff.preview.v2") {
            Storage.prototype.setItem = original;
            throw new Error("Preview write failed");
          }
          return original.call(this, key, value);
        };
      });
      await submit.click();
      await toast.locator('[role="alert"]').waitFor();
      if (process.env.SKIFF_QA_CASE !== "all") await shot(path + "-retry");
      assert(await submit.isEnabled());
      if (!rotate) assert.equal(await modal.locator("input,textarea").first().inputValue(),value);
      await toast.locator(".toast-close").click();
    }
    await submit.click();
    const expected = profile ? (kind === "name" ? t("派派名称已更新","Pai name updated") : t("派派简介已更新","Pai summary updated"))
      : rotate ? t("密钥已轮换","Secret rotated") : t("连接器已保存","Connector saved");
    await toast.first().getByText(expected,{exact:true}).waitFor();
    assert(await panel.isVisible());
    assert.equal(await toast.count(), 1 + Number(stacked));
    assert.equal(await toast.first().innerText(),expected);
    assert(await toast.first().locator(".toast-close").evaluate(el => {
      const box = el.getBoundingClientRect();
      return el.contains(document.elementFromPoint(box.x + box.width/2, box.y + box.height/2));
    }));
    if (!rotate) assert((await panel.innerText()).includes(value));
    assert.equal(await modal.count(),Number(result));
    if (result) {
      await modal.getByText(t("一次性签名密钥","One-time signing secret"),{exact:true}).waitFor();
      assert(await modal.evaluate(el => el.contains(document.activeElement)));
      assert.equal(await modal.locator(".webhook-credential button").count(),2);
    }
    if (!retry && (!stacked || rotate || process.env.SKIFF_QA_CASE !== "all")) await shot(path + (stacked ? "-stacked" : ""));
    if (result) {
      await button(modal,t("复制签名密钥","Copy signing secret")).click();
      assert(await modal.locator("pre").last().evaluate(el => el.textContent.length > 8 && el.textContent === window.copied));
      await button(modal,t("完成","Done")).click();
      assert.equal(await modal.count(),0);
    }
    assert(await panel.evaluate(el => el.contains(document.activeElement)), "Focus did not return to details");
    await toast.first().locator(".toast-close").click();
  }
  assert.deepEqual(errors,[]);
  console.log("PASS",prefix,path,retry ? "retry" : stacked ? "stacked" : "fresh");
}

module.exports = {audit,paths};
if (require.main === module) (async () => {
  const {chromium} = require("playwright");
  const out = process.env.SKIFF_QA_DIR, url = process.env.SKIFF_QA_URL;
  const cases = [];
  for (const path of ["history",...paths]) for (const mode of path === "history" ? ["fresh"] : ["fresh","stacked","retry"])
    for (const width of [1440,390]) for (const theme of ["light","dark"]) for (const lang of ["zh","en"])
      cases.push([path,mode,width,theme,lang]);
  const selected = selectCases(cases);
  assert(["localhost","127.0.0.1","[::1]"].includes(new URL(url).hostname),"Set SKIFF_QA_URL to the local preview build");
  if (out) mkdirSync(out,{recursive:true});
  const browser = await chromium.launch({channel:"chrome",headless:true});
  console.log("Chrome",browser.version());
  try {
    for (const [path,mode,width,theme,lang] of selected) {
      const page = await browser.newPage({viewport:{width,height:width===390?844:900},locale:lang==="zh"?"zh-CN":"en-US",
        colorScheme:theme,reducedMotion:"reduce",hasTouch:width===390});
      try { await audit(page,{url,width,theme,lang,path,stacked:mode==="stacked",retry:mode==="retry",out}); }
      finally { await page.close(); }
    }
  } finally { await browser.close(); }
})().catch(error => {console.error(error);process.exitCode=1;});

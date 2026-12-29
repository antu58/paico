// Run against a local preview build (VITE_MODE=preview). Set NODE_PATH to the Playwright install.
const assert = require("node:assert/strict");
const {mkdirSync} = require("node:fs");
const {join} = require("node:path");

async function auditPage(page, {width, theme, lang, out, platform = "chrome"}) {
  const t = (zh, en) => lang === "zh" ? zh : en;
  const mobile = width < 768;
  const name = [platform, width, theme, lang].join("-");
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  const modal = page.locator("dialog.modal[open]");
  const button = (scope, label) => scope.getByRole("button", {name:label, exact:true});
  const panel = page.locator(".bot-panel:visible");
  const section = panel.locator("section").filter({has:page.getByRole("heading", {name:t("连接器","Connectors"),exact:true})});
  const field = label => modal.getByLabel(label, {exact:true});
  const direction = label => modal.getByRole("switch",{name:label,exact:true});
  const shots = [];
  async function checkDialog(label) {
    await page.evaluate(() => document.fonts.ready);
    assert(await page.evaluate(() => document.documentElement.scrollWidth === innerWidth), name + ": page overflow");
    if (await modal.count()) {
      assert(await modal.evaluate(el => {
        const r = el.getBoundingClientRect(), body = el.querySelector(".modal-body");
        return r.x >= -1 && r.y >= -1 && r.right <= innerWidth+1 && r.bottom <= innerHeight+1 && body.scrollWidth <= body.clientWidth+1;
      }), name + ": modal overflow");
    }
    if (!label) return;
    const filename = name + "-" + label + ".png";
    await page.screenshot({path:join(out,filename),animations:"disabled"});
    shots.push(filename);
  }
  async function add(label) {
    await button(section,t("添加连接器","Add connector")).click();
    await section.getByRole("menuitem",{name:label,exact:true}).click();
    await modal.waitFor();
  }
  const card = name => section.locator(".member-connector").filter({has:page.getByText(name,{exact:true})});
  async function action(name,label) {
    await card(name).locator("[aria-haspopup=menu]").click();
    await card(name).getByRole("menuitem",{name:label,exact:true}).click();
  }
  await page.locator('.app-shell[data-auth-state="signed-in"]').waitFor();
  if (mobile && !await page.locator(".context-sidebar:visible").count()) await page.locator(".mobile-list-button").click();
  const member = page.locator(".sidebar-pai-main:visible").filter({hasText:t("开发派派","Dev Pai")});
  assert.equal(await member.evaluate(el=>el.tagName),"BUTTON");
  assert.equal(await page.locator(".rail").getByRole("button",{name:t("连接器","Connectors"),exact:true}).count(),0);
  await member.click();
  if (!await panel.count()) await page.getByRole("button",{name:/展开\s*派派详情|Expand Pai Details/}).click();
  await button(panel,t("信息","Info")).click();
  await section.scrollIntoViewIfNeeded();
  assert.equal(await section.locator(".member-connector").count(),3);
  for (const [channel,idLabel,secretLabel] of [[t("飞书","Feishu"),"App ID","App Secret"],[t("企业微信","WeCom"),t("智能机器人 ID","WeCom bot ID"),"Secret"]]) {
    await add(channel);
    const destination = field(t("默认入口","Default destination"));
    await destination.locator("option").nth(1).waitFor({state:"attached"});
    assert.equal(await destination.inputValue(),"");
    const topic = await destination.locator("option").nth(1).getAttribute("value");
    assert(topic);
    await destination.selectOption(topic);
    const trust = field(t("入口信任","Incoming requests"));
    assert.equal(await trust.inputValue(), "require_approval");
    await trust.selectOption("bot_judged");
    await modal.getByText(t("派派可读取记忆并直接处理请求。请只接入可信来源。","Pai can read memory and handle requests directly. Use trusted sources only.")).waitFor();
    const label = t("产品协作", "Product team") + " · " + channel;
    await field(t("名称","Name")).fill(label);
    await field(idLabel).fill("team-bot");
    await field(secretLabel).fill("preview-credential");
    await field(t("允许发送者（可选）","Allowed senders (optional)")).fill("team-ops, team-product");
    await checkDialog(channel===t("飞书","Feishu")?"feishu":null);
    await button(modal,t("创建","Create")).click();
    await card(label).waitFor();
    await page.locator(".toast .toast-close").first().click();
    await action(label,t("编辑","Edit"));
    await destination.locator("option").nth(1).waitFor({state:"attached"});
    assert.equal(await destination.inputValue(),topic);
    await destination.selectOption("");
    await checkDialog(channel===t("飞书","Feishu")?"edit-main":null);
    await button(modal,t("保存","Save")).click();
    await modal.waitFor({state:"hidden"});
    await page.locator(".toast .toast-close").first().click();
    await action(label,t("测试连接","Test connection"));
    await card(label).locator("time").waitFor();
    await page.locator(".toast .toast-close").first().click();
  }
  await add(t("自定义 Webhook","Custom Webhook"));
  const label = t("版本动态", "Version updates");
  await field(t("名称","Name")).fill(label);
  await field(t("来源适配器","Source adapter")).selectOption("github");
  const inbound = direction(t("接收外部调用","Receive incoming requests"));
  const outbound = direction(t("向外发送消息","Send outgoing messages"));
  assert.equal(await inbound.getAttribute("aria-checked"),"true");
  assert.equal(await field(t("目标 HTTPS URL","Target HTTPS URL")).count(),0);
  await checkDialog();
  await inbound.click();
  assert.equal(await field(t("默认入口","Default destination")).count(),0);
  assert(await button(modal,t("创建","Create")).isDisabled());
  await outbound.click();
  await field(t("目标 HTTPS URL","Target HTTPS URL")).fill("https://example.test/events");
  await field(t("请求方法","HTTP method")).selectOption("PUT");
  await modal.getByLabel(t("任务完成","Task completed"),{exact:true}).check();
  assert.equal(await field(t("来源适配器","Source adapter")).count(),0);
  await checkDialog();
  await inbound.click();
  await modal.getByLabel(t("入站完成后回传回复","Return reply after an incoming request"),{exact:true}).check();
  const body = modal.locator(".modal-body");
  await body.evaluate(el => {el.scrollTop = 0;});
  await checkDialog("webhook-both");
  await button(modal,t("创建","Create")).click();
  await modal.getByRole("heading",{name:t("一次性签名密钥","One-time signing secret")}).waitFor();
  const key = await modal.locator("pre").last().textContent();
  assert(key.length > 8);
  await button(modal,t("完成","Done")).click();
  assert.equal(await page.getByText(key,{exact:true}).count(),0);
  await action(label,t("编辑","Edit"));
  assert(await modal.getByText(t("接收 URL","Receiving URL"),{exact:true}).isVisible());
  await button(modal,t("取消","Cancel")).click();
  await action(t("发布事件","Release events"), t("最近投递记录","Recent deliveries"));
  await button(modal,t("查看会话","View conversation")).click();
  await page.locator('.bot-workspace[data-session-id="session-architecture"]').waitFor();
  const source = page.locator(".chat-area > .session-channel");
  await source.waitFor();
  assert.equal(await source.innerText(),"Webhook");
  assert(await source.evaluate(el=>el.clientWidth>=el.scrollWidth),name+": clipped channel");
  assert.equal(await page.locator(".session-tab.active").count(),1);
  assert.deepEqual(errors,[]);
  return shots;
}

module.exports = {auditPage};
if (require.main === module) {
  (async () => {
    const {chromium} = require("playwright");
    const out = process.env.SKIFF_QA_DIR;
    const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4199";
    mkdirSync(out,{recursive:true});
    const {selectMatrix} = require("../../shared/browser.cjs");
    const cases = selectMatrix([1440,390], ["light","dark"], ["zh","en"]);
    const browser = await chromium.launch({channel:"chrome",headless:true});
    let count = 0;
    try {
      for (const [width,theme,lang] of cases) {
        const context = await browser.newContext({viewport:{width,height:width===390?844:950},locale:lang === "zh"?"zh-CN":"en-US",colorScheme:theme,reducedMotion:"reduce",hasTouch:width===390});
        try {
          await context.addInitScript(({theme,lang}) => {
            localStorage.setItem("skiff.theme",theme); localStorage.setItem("skiff.language",lang);
          },{theme,lang});
          const page = await context.newPage();
          page.setDefaultTimeout(10000);
          await page.goto(url);
          const shots = await auditPage(page,{width,theme,lang,out});
          count += shots.length;
          console.log("PASS", width, theme, lang, shots.length);
        } finally {await context.close();}
      }
      console.log("Chrome", browser.version(), count, "screenshots",out);
    } finally {await browser.close();}
  })().catch(error => {console.error(error); process.exitCode=1;});
}

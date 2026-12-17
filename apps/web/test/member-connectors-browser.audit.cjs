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
  async function shot(label) {
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.allSettled(document.getAnimations().filter(a => a.effect?.getTiming().iterations !== Infinity).map(a => a.finished));
    });
    assert(await page.evaluate(() => document.documentElement.scrollWidth === innerWidth), name + ": page overflow");
    if (await modal.count()) {
      assert(await modal.evaluate(el => {
        const r = el.getBoundingClientRect(), body = el.querySelector(".modal-body");
        return r.x >= -1 && r.y >= -1 && r.right <= innerWidth+1 && r.bottom <= innerHeight+1 && body.scrollWidth <= body.clientWidth+1;
      }), name + ": modal overflow");
    }
    const filename = name + "-" + label + ".png";
    await page.screenshot({path:join(out,filename),animations:"disabled"});
    shots.push(filename);
  }
  async function openPanel() {
    if (!await panel.count()) {
      if (mobile) await page.locator(".topbar-actions button").last().click();
      else await button(page,t("展开派派详情","Expand Pai Details")).click();
    }
  }
  async function openInfo() {
    await openPanel();
    await button(panel,t("信息","Info")).click();
    await section.scrollIntoViewIfNeeded();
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
  if (mobile) await page.locator(".mobile-list-button").click();
  const member = page.locator(".sidebar-pai-main:visible").filter({hasText:t("开发派派","Dev Pai")});
  assert.equal(await member.getAttribute("role"),"heading");
  const channelRow = member.locator("xpath=../..").locator(".session-row").filter({has:page.locator(".session-channel").filter({hasText:t("飞书","Feishu")})});
  await channelRow.waitFor();
  assert.equal(await page.locator(".rail").getByRole("button",{name:t("连接器","Connectors"),exact:true}).count(),0);
  await shot("session-list");
  await channelRow.click();
  await page.locator('.bot-workspace[data-session-id="session-launch"]').waitFor();
  const headerChannel = page.locator(mobile ? ".chat-heading .session-channel" : ".session-tab.active .session-channel");
  await headerChannel.waitFor();
  assert.equal(await headerChannel.innerText(), t("飞书","Feishu"));
  if (width <= 520) {
    const readable = await headerChannel.evaluate(channel => {
      const name = channel.parentElement.querySelector("strong");
      const selector = channel.closest("header").querySelector(".session-select");
      return channel.clientWidth >= channel.scrollWidth && name.clientWidth >= name.scrollWidth
        && getComputedStyle(selector).color === "rgba(0, 0, 0, 0)"
        && selector.getBoundingClientRect().top <= name.getBoundingClientRect().top
        && selector.getBoundingClientRect().bottom >= name.getBoundingClientRect().bottom;
    });
    assert(readable, name + ": clipped member name or source in the chat header");
  }
  await shot("chat-header");
  await openInfo();
  assert.equal(await section.locator(".member-connector").count(),3);
  await shot("member-info");
  for (const [channel,idLabel,secretLabel] of [[t("飞书","Feishu"),"App ID","App Secret"],[t("企业微信","WeCom"),t("智能机器人 ID","WeCom bot ID"),"Secret"]]) {
    await add(channel);
    const trust = field(t("入口信任","Incoming requests"));
    assert.equal(await trust.inputValue(), "require_approval");
    await trust.selectOption("bot_judged");
    await modal.getByText(t("派派可读取记忆并直接处理请求。请只接入可信来源。","Pai can read memory and handle requests directly. Use trusted sources only.")).waitFor();
    const label = t("产品协作", "Product team") + " · " + channel;
    await field(t("名称","Name")).fill(label);
    await field(idLabel).fill("team-bot");
    await field(secretLabel).fill("preview-credential");
    await field(t("允许发送者（可选）","Allowed senders (optional)")).fill("team-ops, team-product");
    await shot(channel === "Feishu" || channel === "飞书" ? "feishu" : "wecom");
    await button(modal,t("创建","Create")).click();
    await card(label).waitFor();
    await action(label,t("测试连接","Test connection"));
    await card(label).locator("time").waitFor();
  }
  await add(t("自定义 Webhook","Custom Webhook"));
  const label = t("项目动态", "Project updates");
  await field(t("名称","Name")).fill(label);
  await field(t("来源适配器","Source adapter")).selectOption("github");
  const inbound = direction(t("接收外部调用","Receive incoming requests"));
  const outbound = direction(t("向外发送消息","Send outgoing messages"));
  assert.equal(await inbound.getAttribute("aria-checked"),"true");
  assert.equal(await field(t("目标 HTTPS URL","Target HTTPS URL")).count(),0);
  await shot("webhook-inbound");
  await inbound.click();
  assert(await button(modal,t("创建","Create")).isDisabled());
  await outbound.click();
  await field(t("目标 HTTPS URL","Target HTTPS URL")).fill("https://example.test/events");
  await field(t("请求方法","HTTP method")).selectOption("PUT");
  await modal.getByLabel(t("任务完成","Task completed"),{exact:true}).check();
  assert.equal(await field(t("来源适配器","Source adapter")).count(),0);
  await shot("webhook-outbound");
  await inbound.click();
  await modal.getByLabel(t("入站完成后回传回复","Return reply after an incoming request"),{exact:true}).check();
  const body = modal.locator(".modal-body");
  await body.evaluate(el => {el.scrollTop = 0;});
  await shot("webhook-both");
  if (await body.evaluate(el => el.scrollHeight > el.clientHeight + 2)) {
    await body.evaluate(el => {el.scrollTop = el.scrollHeight;});
    await shot("webhook-both-outgoing");
  }
  await button(modal,t("创建","Create")).click();
  await modal.getByRole("heading",{name:t("一次性签名密钥","One-time signing secret")}).waitFor();
  const key = await modal.locator("pre").last().textContent();
  assert(key.length > 8);
  await button(modal,t("完成","Done")).click();
  assert.equal(await page.getByText(key,{exact:true}).count(),0);
  await action(label,t("编辑","Edit"));
  assert(await modal.getByText(t("接收 URL","Receiving URL"),{exact:true}).isVisible());
  await button(modal,t("取消","Cancel")).click();
  await action(t("项目事件","Project events"), t("最近投递记录","Recent deliveries"));
  await button(modal,t("查看会话","View conversation")).click();
  await page.locator('.bot-workspace[data-session-id="session-architecture"]').waitFor();
  async function closeActive() {
    if (mobile) await button(page.locator(".topbar-actions"),t("关闭会话","Close chat")).click();
    else await page.locator(".session-tab.active .session-tab-close").click();
  }
  async function historyRow(channel) {
    await openPanel();
    await button(panel,t("会话","Chats")).click();
    return panel.locator(".all-session-row .session-row").filter({
      has:page.getByText(channel,{exact:true}),
    });
  }
  async function closedAt(id) {
    return page.evaluate(id => JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.find(s => s.session_id === id).closed_at,id);
  }
  // An idle Webhook conversation closes immediately, even when opened from a delivery.
  await closeActive();
  await page.locator('.bot-workspace[data-session-id="session-architecture"]').waitFor({state:"hidden"});
  assert.equal(await modal.count(),0);
  assert(await closedAt("session-architecture"));
  const closedWebhook = "Webhook" + t(" · 已关闭"," · Closed");
  await (await historyRow(closedWebhook)).waitFor();

  // The Feishu fixture contains an outstanding task. Its history must keep the original answer.
  await (await historyRow(t("飞书","Feishu"))).click();
  await page.locator('.bot-workspace[data-session-id="session-launch"]').waitFor();
  const originalReply = await page.locator(".chat-scroll .message-content").last().innerText();
  assert(originalReply.trim().length > 0);
  await closeActive();
  await modal.getByRole("heading",{name:t("确认关闭会话","Close chat?"),exact:true}).waitFor();
  await button(modal.locator("footer"),t("确认关闭","Close chat")).click();
  await page.locator('.bot-workspace[data-session-id="session-launch"]').waitFor({state:"hidden"});
  const timestamp = await closedAt("session-launch");
  assert(timestamp);
  const archived = t("飞书 · 已关闭","Feishu · Closed");
  const closedRow = (await historyRow(archived)).filter({hasText:"派派协作 MVP 产品计划"});
  await closedRow.waitFor();
  await shot("closed-history");
  await closedRow.click();
  await page.locator('.bot-workspace[data-session-id="session-launch"]').waitFor();
  assert.equal(await headerChannel.innerText(),archived);
  assert.equal(await page.locator(".chat-scroll .message-content").last().innerText(),originalReply);
  assert.equal(await closedAt("session-launch"),timestamp);
  assert.deepEqual(errors,[]);
  return shots;
}

module.exports = {auditPage};
if (require.main === module) {
  (async () => {
    const {chromium} = require("playwright");
    const out = process.env.SKIFF_QA_DIR || "/tmp/skiff-stage2-evidence/web";
    const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4199";
    mkdirSync(out,{recursive:true});
    const browser = await chromium.launch({channel:"chrome",headless:true});
    let count = 0;
    try {
      for (const width of [1440,390]) for (const theme of ["light","dark"]) for (const lang of ["zh","en"]) {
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

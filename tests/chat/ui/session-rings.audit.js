// Run against the built preview with real Chrome:
// npm run build && npm run preview -- --port 43279


// SKIFF_QA_URL=<loopback preview> python3 tests/run.py ui/chat/session-rings.audit.js
module.exports = async (page) => {
  const url = page.url();
  const output = process.env.SKIFF_QA_DIR;
  const assert = (condition, message) => { if (!condition) throw new Error(message); };
  const states = [
    ["接口联调", "running"],
    ["方案确认", "attention"],
    ["测试报告", "complete-unread"],
    ["架构梳理", "complete-read"],
  ];
  const colors = {
    dark: ["rgb(255, 191, 55)", "rgb(236, 119, 124)", "rgb(82, 191, 120)", "rgb(138, 143, 152)"],
    light: ["rgb(255, 160, 0)", "rgb(212, 71, 80)", "rgb(38, 139, 73)", "rgb(113, 119, 130)"],
  };
  const sidebar = () => page.locator(".context-sidebar");
  const header = () => page.locator(".workspace-titlebar");
  const panel = () => page.locator(".bot-panel");
  const button = (scope, name) => scope.getByRole("button", { name, exact: true });
  const row = (title) => sidebar().locator(`.session-row[title="${title}"]`);
  const ring = (entry) => entry.locator(".session-status-ring");
  const verify = async (entry, state, color) => {
    const svg = ring(entry);
    if (state === "complete-read") {
      assert(await svg.evaluate(el=>el.classList.contains("complete-read") && getComputedStyle(el).clipPath==="inset(50%)"),"read ring must be visually hidden");
      return;
    }
    await svg.waitFor({ state: "visible" });
    assert(await svg.getAttribute("data-status") === state, "ring state mismatch: " + state);
    assert(await svg.evaluate(el => getComputedStyle(el).color) === color, "ring color mismatch: " + state);
    assert(await svg.evaluate(el => getComputedStyle(el).width === "15px" && getComputedStyle(el).height === "15px"), "unexpected ring size");
  };
  const verifyShortcut = async (entry, state, color) => {
    const mark = entry.locator(".sidebar-status-mark");
    if (state === "complete-read") {
      assert(await mark.count()===0, "read sidebar must be blank");
      return;
    }
    await mark.waitFor({state:"visible"});
    assert(await mark.getAttribute("data-status") === state, "sidebar state mismatch: " + state);
    assert(await mark.evaluate(el => getComputedStyle(el).color) === color, "sidebar color mismatch: " + state);
    if (state==="attention") {
      assert(await mark.textContent()==="需要你","attention must keep its text");
      return;
    }
    const size = (state === "running" ? 12 : 7) + Number(page.viewportSize().width < 768);
    assert(await mark.evaluate((el,size)=>getComputedStyle(el).width === size+"px" && getComputedStyle(el).height === size+"px",size), "unexpected compact sidebar mark size");
    assert(await entry.locator(".session-status-ring").count()===0, "shared ring leaked into sidebar");
  };
  const screenshot = async (name) => {
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), "horizontal overflow");
    await page.screenshot({ path: output + "/" + name + ".png" });
  };
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(url);
  await page.getByText("本地预览", { exact: true }).waitFor(); // Never replace remote workspace data.
  await page.waitForFunction(() => localStorage.getItem("skiff.preview.v2"));
  for (const theme of ["dark", "light"]) {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.evaluate(({theme, states}) => {
      const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2"));
      const date = new Date().toISOString();
      fixture.sessions = states.map(([title, status], index) => ({
        session_id: "ring-" + index, bot_id: "bot-secretary", title,
        updated_at: date, last_message_at: date, last_message_preview: "任务进度已同步",
        status: status === "running" ? "running" : "idle", needs_you: status === "attention",
        has_unread: false, unread_count: 0,
        messages: [
          { message_id: "user-" + index, role: "user", content: "同步一下" + title + "的进度。", created_at: date },
          { message_id: "assistant-" + index, role: "assistant", content: "任务进度已同步。", created_at: date },
        ],
      }));
      localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
      localStorage.setItem("skiff.theme", theme);
      localStorage.setItem("skiff.language", "zh");
    }, { theme, states });
    await page.reload();
    for (const [title] of states) await row(title).click();
    // An inactive open chat receives a new response on another preview client.
    const peer = await page.context().newPage();
    await peer.goto(url);
    await peer.evaluate(() => {
      const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2"));
      const session = fixture.sessions.find(s => s.session_id === "ring-2");
      session.has_unread = true;
      session.unread_count = 1;
      const date = new Date().toISOString();
      session.messages.push({ message_id: "new-report", role: "assistant", content: "测试报告已整理完成。", created_at: date });
      session.last_message_at = session.updated_at = date;
      session.last_message_preview = "测试报告已整理完成。";
      localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    });
    await peer.close();
    await page.bringToFront();
    await page.waitForFunction(() => document.querySelector('.sidebar-status-mark[data-status="complete-unread"]'));
    await button(header(), "展开派派详情").click();
    await button(panel(), "话题").click();
    for (const [i, [title, state]] of states.entries()) {
      await verifyShortcut(row(title), state, colors[theme][i]);
      assert(await ring(header().getByRole("tab", { name: "艾拉 · " + title })).count()===0,"tabs are text only");
      await verify(button(panel(), "打开话题 " + title), state, colors[theme][i]);
    }
    await screenshot(theme + "-1440-all-surfaces");
    await button(header(), "收起派派详情").click();
    await panel().waitFor({state:"detached"});

    // Only attention, running and unread states have a sidebar mark in mobile drawers too.
    await page.setViewportSize({ width: 390, height: 844 });
    await page.locator(".mobile-list-button").click();
    for (const [i, [title, state]] of states.entries()) await verifyShortcut(row(title), state, colors[theme][i]);
    await screenshot(theme + "-390-sidebar");
    await row(states[3][0]).click();
    await page.getByRole("button", { name: "展开 派派详情", exact: true }).click();
    await button(panel(), "话题").click();
    for (const [i, [title, state]] of states.entries()) await verify(button(panel(), "打开话题 " + title), state, colors[theme][i]);
    await screenshot(theme + "-390-details");
    await button(panel(), "返回").click();
  }
  return "PASS: three compact sidebar marks and read leave blank and preserved 15px history rings in desktop and mobile details, both themes; " + await page.evaluate(() => navigator.userAgent);
}

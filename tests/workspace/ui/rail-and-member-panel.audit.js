// Run against the production preview in real Chrome:
// npm run build && npm run preview -- --port 43279


// SKIFF_QA_URL=<loopback preview> python3 tests/run.py ui/members/rail-and-member-panel.audit.js
module.exports = async (page) => {
  const url = page.url();
  page.setDefaultTimeout(5000);
  const output = process.env.SKIFF_QA_DIR;
  const assert = (condition, message) => { if (!condition) throw new Error(message); };
  const rail = () => page.locator(".rail");
  const panel = () => page.locator(".bot-workspace > .bot-panel");
  const header = () => page.locator(".app-shell");
  const button = (scope, name) => scope.getByRole("button", { name, exact: true });
  async function verifyRail(sidebarWidth) {
    await rail().evaluate(el => Promise.all(el.getAnimations({ subtree: true }).map(a => a.finished.catch(() => {}))));
    const geometry = await rail().evaluate(el => {
      const r = el.getBoundingClientRect();
      const avatar = el.querySelector(".account-button").getBoundingClientRect();
      const buttons = [...el.querySelectorAll(".rail-button")].map(button => {
        const box = button.getBoundingClientRect(), icon = button.querySelector("svg").getBoundingClientRect();
        return { x: box.x, width: box.width, height: box.height, iconWidth: icon.width, iconHeight: icon.height };
      });
      const selected = el.querySelector(".rail-button.active"), style = getComputedStyle(selected);
      const sidebar = document.querySelector(".context-sidebar")?.getBoundingClientRect();
      const main = document.querySelector(".main-area").getBoundingClientRect();
      return {
        width: r.width, left: avatar.left - r.left, right: r.right - avatar.right, bottom: r.bottom - avatar.bottom,
        avatarWidth: avatar.width, avatarHeight: avatar.height, avatarX: avatar.x, buttons,
        selectedBefore: getComputedStyle(selected, "::before").content,
        selectedAfter: getComputedStyle(selected, "::after").content,
        selectedBorderLeft: style.borderLeftWidth, selectedBg: style.backgroundColor,
        selectedColor: style.color, unselectedColor: getComputedStyle(el.querySelector(".rail-button:not(.active)")).color,
        sidebarX: sidebar?.x, sidebarWidth: sidebar?.width, mainX: main.x,
      };
    });
    assert(geometry.width === 60 && geometry.avatarWidth === 40 && geometry.avatarHeight === 40, JSON.stringify(geometry));
    assert(geometry.left === 10 && geometry.right === 10 && geometry.bottom === 22, "Avatar gutters misaligned: " + JSON.stringify(geometry));
    assert(geometry.buttons.every(b => b.x === geometry.avatarX && b.width === 40 && b.height === 40 && b.iconWidth === 18 && b.iconHeight === 18), "Rail controls not aligned");
    assert(geometry.selectedBefore === "none" && geometry.selectedAfter === "none" && geometry.selectedBorderLeft === "0px", "Selection stripe exists");
    assert(geometry.selectedBg !== "rgba(0, 0, 0, 0)" && geometry.selectedColor !== geometry.unselectedColor, "Missing selected background or icon contrast");
    if (sidebarWidth) assert(geometry.sidebarX === 60 && geometry.sidebarWidth === sidebarWidth && geometry.mainX === 60 + sidebarWidth, "Sidebar tracks misaligned");
    else assert(geometry.mainX === 60, "Collapsed/profile track misaligned");
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), "Horizontal overflow");
    return [geometry.left, geometry.right, geometry.bottom];
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(url);
  await page.evaluate(() => localStorage.setItem("skiff.language", "zh"));
  await page.reload();
  await page.waitForFunction(() => localStorage.getItem("skiff.preview.v2"));
  for (const theme of ["dark", "light"]) {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.evaluate(theme => {
      const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2"));
      const secretary = fixture.bots.find(b => b.kind === "secretary");
      fixture.skills.push({...fixture.skills[0],skill_id:"internal",builtin:true,name:"device-onboarding"});
      secretary.skill_ids=["internal","skill-docs"];
      const date = new Date().toISOString();
      fixture.sessions = ["项目计划", "接口联调", "方案确认", "测试报告"].map((title, index) => ({
        session_id: "rail-audit-" + index, bot_id: secretary.bot_id, title,
        updated_at: date, last_message_at: date, last_message_preview: "进度已同步。",
        status: index === 1 ? "running" : "idle", needs_you: index === 2,
        has_unread: false, unread_count: 0,
        messages: [
          { message_id: "user-" + index, role: "user", content: "请同步一下" + title + "的进度。", created_at: date },
          { message_id: "assistant-" + index, role: "assistant", content: "进度已同步。", created_at: date },
        ],
      }));
      localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
      localStorage.setItem("skiff.theme", theme);
    }, theme);
    await page.reload();
    for (const title of ["接口联调", "方案确认", "测试报告", "项目计划"]) {
      await page.locator(`.session-list .session-row[title="${title}"]`).click();
    }
    const peer = await page.context().newPage();
    await peer.goto(url);
    await peer.evaluate(() => {
      const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2"));
      const report = fixture.sessions.find(s => s.session_id === "rail-audit-3");
      report.has_unread = true;
      report.unread_count = 1;
      localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    });
    await peer.close();
    await page.bringToFront();
    await page.locator(".sidebar-session-row[title=测试报告] [data-status=complete-unread]").waitFor();
    const padding = await verifyRail(264);
    assert(await header().locator(".workspace-brand").count() === 0, "Browser brand text remains");
    assert(await rail().locator(".rail-button").first().getAttribute("aria-label")==="全局搜索","Search not first");
    await button(header(), "展开派派详情").click();
    await button(panel(), "话题").click();
    assert(await panel().locator(".panel-title, .bot-identity, .avatar").count() === 0, "Redundant panel header");
    assert(!await panel().locator(".panel-close").count() && !await page.locator("dialog[open]").count(), "Unexpected modal details");
    assert(await panel().evaluate(el => el.firstElementChild.classList.contains("tabs")), "Tabs must be first");
    await page.mouse.move(1000, 60);
    await page.screenshot({ path: output + "/" + theme + "-1440-sessions.png" });
    await page.screenshot({ path: output + "/" + theme + "-1440-rail.png", clip: { x: 0, y: 0, width: 110, height: 900 } });
    await page.screenshot({ path: output + "/" + theme + "-1440-avatar.png", clip: { x: 0, y: 840, width: 100, height: 60 } });

    await button(panel(), "信息").click();
    assert(await panel().locator(".member-avatar-field .avatar").count() === 1, "Avatar missing");
    assert(await button(panel().locator(".member-avatar-field"), "更换头像").count() === 1, "Avatar action not aligned");
    assert(await panel().locator(".member-profile-heading strong").innerText() === "艾拉" && await panel().locator(".member-profile-text p").count(), "Name or summary missing");
    const protectedSkill = panel().locator(".compact-row").filter({ hasText: "device-onboarding" });
    assert(await protectedSkill.count() === 0, "Protected removal exposed");
    assert(await button(panel(), "移除").count() === 1, "Ordinary skill removal missing");
    assert(await button(panel(), "保存").count() === 0 && await button(panel(), "删除派派").count() === 0, "Incorrect secretary actions");
    await page.screenshot({ path: output + "/" + theme + "-1440-info.png" });
    await button(header(), "收起派派详情").click();
    await panel().waitFor({state:"detached"});

    // Other Pais still have their own profile and delete entry.
    await page.locator(".sidebar-pai-main").filter({ hasText: "开发派派" }).click();
    await page.locator('.bot-workspace[aria-label="开发派派"]').waitFor();
    await button(header(), "展开派派详情").click();
    await button(panel(), "信息").click();
    assert(await panel().locator(".member-profile-heading strong").innerText() === "开发派派", "Wrong member profile");
    await button(panel(), "派派更多操作").click();
    assert(await button(page.locator(".agent-menu"), "删除").count() === 1, "Ordinary member delete entry missing");
    await page.keyboard.press("Escape");
    await page.locator(".toast").waitFor({ state: "detached" });
    await page.screenshot({ path: output + "/" + theme + "-1440-member-info.png" });
    await button(header(), "收起派派详情").click();
    await panel().waitFor({state:"detached"});
    await page.locator('.session-list .session-row[title="项目计划"]').click();

    // The repositioned bottom account control still opens within the viewport.
    await button(rail(), "我的").click();
    const menu = page.locator('.popover:has(.account-options)');
    await menu.waitFor();
    await menu.evaluate(el => Promise.all(el.getAnimations().map(a => a.finished.catch(() => {}))));
    const box = await menu.boundingBox();
    assert(box.x >= 8 && box.y >= 8 && box.x + box.width <= 1440 - 8 && box.y + box.height <= 900 - 8, "Account popover outside viewport");
    await page.keyboard.press("Escape");
    await button(header(), "收起左侧栏").click();
    await verifyRail(0);
    await button(header(), "展开左侧栏").click();
    await button(rail(), "任务").click();
    await verifyRail(0);
    for (const width of [1920, 1440, 1291, 1200, 1199, 1024, 768]) {
      await page.setViewportSize({ width, height: 900 });
      for (const name of ["设备", "技能", "MCP 服务", "对话"]) {
        await button(rail(), name).click();
        if (await panel().isVisible()) await button(header(), "收起派派详情").click();
        await verifyRail(width < 1200 ? 200 : 264);
        if (name==="技能") {
          const label=page.locator(".context-sidebar .list-row-text strong").first();
          assert(await label.getAttribute("title")===await label.innerText(),"Skill tooltip missing");
        }
      }
    }
    await page.setViewportSize({ width: 390, height: 844 });
    const mobileDetail = page.locator(".topbar-actions [aria-label$='派派详情']");
    await mobileDetail.waitFor({ state: "attached" });
    if (await mobileDetail.getAttribute("aria-label") === "展开 派派详情") await mobileDetail.click();
    const back = button(panel(), "返回");
    await back.waitFor();
    const bounds = await panel().boundingBox();
    assert(bounds.x === 0 && bounds.width === 390 && bounds.y >= 0 && bounds.y + bounds.height <= 844, "Detail outside mobile viewport");
    assert(!await page.locator(".chat-area").isVisible(), "Chat visible behind details");
    await page.screenshot({ path: output + "/" + theme + "-390-detail.png" });
    await back.click();
    await panel().waitFor({ state: "detached" });
    assert(padding.join("/") === "10/10/22", "Rail padding mismatch");
  }
  return "PASS: 60px rail; 40px controls; 18px glyphs; avatar gutters 10/10/22; stripe absent; search first; panel tabs, secretary protection and responsive layouts; " + await page.evaluate(() => navigator.userAgent);
}

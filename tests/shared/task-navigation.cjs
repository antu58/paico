// Use the visible shell, including after a resize or returning from a chat.
exports.openTasks = async (page, lang, action = "click", target = ".workspace-tasks") => {
  await page.locator(".app-shell").waitFor();
  const mobile = !await page.locator(".rail").isVisible();
  if (mobile) {
    const back = page.locator(".compact-chat-heading .mobile-list-button");
    if (await back.isVisible()) await back[action]();
    await page.locator(".mobile-nav").getByRole("button", {name:lang==="zh"?"我的":"Me", exact:true})[action]();
  }
  await page.locator(mobile?".profile-page":".rail").getByRole("button", {name:lang==="zh"?"任务":"Tasks", exact:true})[action]();
  await page.locator(target).waitFor();
};

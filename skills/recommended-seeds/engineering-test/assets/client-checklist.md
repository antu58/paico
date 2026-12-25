# 身份与会话 · Web / Electron

[各端清单与前置](../index.md) · [测试总索引](../../index.md)

<!-- 保存到 tests/auth/checklists/web-desktop.md。只列本端差异；共通契约按模块索引执行。 -->

- [实拍复核] `logout in two windows` 自动采集两窗口退出后的截图，逐张确认均回到登录页且无旧用户信息。
- [人工必核][Electron][dev] 专用测试账号退出后通过系统托盘重开窗口，确认受保护页面不可恢复。

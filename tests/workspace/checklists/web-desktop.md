# 工作台、派派成员、实时同步与通知 · Web / Electron

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

仅列 Web 与 Electron 桌面端差异行为；共通契约按主清单执行。

- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs` 分别以 `--resume`、`--guide`、`--presence`、`--notice` 运行，逐帧确认前后台往返、失焦聚焦、SSE 短断流与通知回跳期间清态/加载/闪烁与卸载均为 0，点击通知按原 `session_id` 定位最新回复。
- [实拍复核] `tests/workspace/ui/workspace-live-browser.audit.cjs` 与 `tests/workspace/ui/global-search-browser.audit.cjs` 验证双窗口实时增量、缺域保留/空域清除、历史任务编号全局搜索、关键词高亮与返回定位。
- [实拍复核] `tests/workspace/ui/sidebar-pattern-b-browser.audit.cjs`、`tests/workspace/ui/sidebar-b2-scenes-browser.audit.cjs` 与 `tests/workspace/ui/empty-center-browser.audit.cjs` 核对深浅宽窄侧栏分组、悬停、空组与空工作台居中布局。
- [实拍复核] `tests/workspace/ui/pai-creation-browser.audit.cjs`、`tests/workspace/ui/soft-avatars-browser.audit.cjs`、`tests/workspace/ui/rail-and-member-panel.audit.js` 与 `tests/workspace/ui/web-member-drawer.audit.js` 核对首派静态预览、头像编辑器拍照/重拍/取消保存与成员抽屉热区。
- [实拍复核] `tests/workspace/ui/desktop-boot-browser.audit.cjs`、`tests/workspace/ui/desktop-window-audit.cjs`、`tests/workspace/ui/workspace-titlebar.audit.js` 与 `tests/workspace/ui/mobile-touch-browser.audit.cjs` 核对桌面冷启、拖窗区、顶栏对齐与窄屏触控扩展入口。
- [实拍复核] `tests/workspace/ui/brand-browser.audit.cjs` 与 `tests/workspace/ui/desktop-app-icon-browser.audit.cjs` 核对浅深主题品牌标、Dock 与 macOS 菜单栏 Template 图标清晰度。
- [自动] `tests/workspace/ui/verify-icon-pack.py` 只读比对生成图标包与仓库已提交各端图标资产一致。
- [自动] `tests/workspace/ui/verify_notifications_browser.py` 验证真实 Chrome 多标签页在屏状态上报与通知到达。
- [自动] `apps/web/src/api/notifications.test.ts` 与 `apps/web/src/api/workspaceSync.test.ts` 验证 SSE 重连补拉、换号清游标与差量原位合入。
- [自动] `tests/workspace/ui/browser-rail-polish.audit.js`、`tests/workspace/ui/layout-hierarchy-browser.audit.cjs`、`tests/workspace/ui/verify_decoupled_layout.cjs`、`tests/workspace/ui/overlay-browser.audit.js`、`tests/workspace/ui/remote-surfaces.audit.js`、`tests/workspace/ui/forms-feedback-browser.audit.cjs`、`tests/workspace/ui/core-audit-browser.audit.cjs`、`tests/workspace/ui/milestone-browser.audit.cjs`、`tests/workspace/ui/stage1-closure.audit.js` 核对浮层边界、表单反馈与核心布局无回归。

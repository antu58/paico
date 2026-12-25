# 会话对话、排队打断、引用待答、附件与画布 · Web / Electron

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

仅列 Web 与 Electron 桌面端差异行为；共通契约按主清单执行。

- [实拍复核] `tests/chat/ui/reply.audit.cjs` 覆盖 `race`、`receipt`、`question`、`device`、`failure`、`grant`、`decline` 动作，逐张核对五击只发一次、丢回执消退、待答胶囊、失败单条原因与流式原卡即时决策。
- [实拍复核] `tests/chat/ui/message-resource.audit.cjs` 验证 `transfer/retry` 与 `artifact/version` 等单动作，确认移动仅重试失败项且恶意 SVG 仅展示源码。
- [实拍复核] `tests/chat/ui/repeat-copy.audit.cjs` 验证 Chrome 浅/窄深与 Electron 深色下连续三次复制仅显示一条顶部提示、上沿不动且草稿与引用保留。
- [实拍复核] `tests/chat/ui/chat-queue-browser.audit.cjs` 与 `tests/chat/ui/first-person-cards.audit.cjs` 核对失败重发（710）、运行状态浮层与聊天展开执行卡（813）按钮同高、键盘焦点及窄屏换行。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs --inspector` 逐图核对详情开合与跨宽度返回时保留草稿、输入焦点和在读消息，Esc 仅关模型子窗，选择历史进入目标会话。
- [实拍复核] `tests/chat/ui/session-switch-browser.audit.cjs` 与 `apps/web/src/components/HostWorkspace.audit.cjs`（`--models`）核对会话正文隔离、八品牌矢量标与快速闪电标识（标准档无闪电占位）。
- [实拍复核] `tests/chat/ui/chat-viewport-browser.audit.cjs`、`tests/chat/ui/message-time.audit.cjs`、`tests/chat/ui/desktop-message-time.audit.cjs`、`tests/chat/ui/session-rings.audit.js`、`tests/chat/ui/unused-session-browser.audit.cjs` 与 `tests/chat/ui/history-feedback-browser.audit.cjs` 核对气泡视口、跨日时间、四态状态环（运行中为芒果橙，侧栏宽屏 12px、手机 13px）与未用草稿边界。
- [实拍复核] `tests/chat/ui/chat-attachments.audit.js`、`tests/chat/ui/verify_attachments_browser.py`（含 `tests/chat/ui/verify_attachments_browser.cjs`）、`tests/chat/ui/verify_reset_cards_browser.cjs` 与 `tests/chat/e2e/verify_chat_queue_browser.cjs` 核对附件缩略图、重置卡与双浏览器排队实时同步。
- [自动] `apps/web/src/components/ModelPicker.test.tsx` 与 `apps/web/src/api/chatStreams.test.ts` 验证模型档位双语、未知来源不冒用品牌与连续正文增量隔离。

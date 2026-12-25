# 会话对话、排队打断、引用待答、附件与画布 · Web / Electron

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

仅列 Web 与 Electron 桌面端差异行为；共通契约按主清单执行。

- [自动] `npm --prefix apps/web test -- App.test.tsx -t 'workspace title bar|localizes notifications'` 核对固定主会话与当前话题、建派、详情、通知的顺序及图标尺寸，不提供自由新建会话。
- [自动] `npm --prefix apps/web test -- SessionTitle.test.tsx` 验证首尾空白、换行、组合表情按 Unicode 码点计 1–60、未变与超长禁保存、输入法选词不提交、取消与迟到回执、结构化错误和身份隔离。
- [自动] `npm --prefix apps/web test -- App.test.tsx -t 'updates visible search titles'` 验证增量更新时搜索结果中的消息与会话标题一起刷新，不沿用旧标题的高亮位置。
- [自动] `tests/chat/ui/session-title.audit.cjs` 在隔离回环服务核验行菜单、话题列表、当前话题与标签右键，主会话不可改，生成只发空对象，停止、手改、关闭中断生成 HTTP，重生成可撤销，只有显式保存提交标题。核对冲突保留草稿、增量更新、顺序与聊天内容不变。模拟键盘压缩可视区后，编辑框和操作区仍可见。
- [实拍复核] `tests/chat/ui/session-title.audit.cjs` 逐张复核 Chrome 宽窄屏与 Electron 中英文、深浅色的选中态、生成环、错误和冲突，确保输入区只有一层边界，冲突不叠加过期回执的通用报错，菜单不越界、主操作可见、窄屏触区不重叠。
- [人工必核] 用两端同账号同时编辑并撤权，核对最新标题可见、明确覆盖前不提交、无权或已删除会话不能写入，切账号后旧建议不出现。用触屏大字和中文输入法确认键盘弹出时可编辑和保存。

- [实拍复核] `tests/chat/ui/reply.audit.cjs` 覆盖 `race`、`receipt`、`question`、`device`、`failure`、`grant`、`decline` 动作，逐张核对五击只发一次、丢回执消退、待答胶囊、失败单条原因与流式原卡即时决策。
- [实拍复核] `tests/chat/ui/message-resource.audit.cjs` 验证 `transfer/retry` 与 `artifact/version` 等单动作，确认移动仅重试失败项且恶意 SVG 仅展示源码。
- [实拍复核] `tests/chat/ui/repeat-copy.audit.cjs` 验证 Chrome 浅/窄深与 Electron 深色下连续三次复制仅显示一条顶部提示、上沿不动且草稿与引用保留。
- [实拍复核] `tests/chat/ui/chat-queue-browser.audit.cjs` 与 `tests/chat/ui/first-person-cards.audit.cjs` 核对失败重发（710）、运行状态浮层与聊天展开执行卡（813）按钮同高、键盘焦点及窄屏换行。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs --inspector` 逐图核对详情开合与跨宽度返回时保留草稿、输入焦点和在读消息，Esc 仅关模型子窗，选择历史进入目标会话。
- [实拍复核] `tests/chat/ui/session-switch-browser.audit.cjs` 与 `apps/web/src/components/HostWorkspace.audit.cjs`（`--models`）核对会话正文隔离、八品牌矢量标与快速闪电标识（标准档无闪电占位）。
- [实拍复核] `tests/chat/ui/chat-viewport-browser.audit.cjs`、`tests/chat/ui/message-time.audit.cjs`、`tests/chat/ui/desktop-message-time.audit.cjs`、`tests/chat/ui/session-rings.audit.js`、`tests/chat/ui/unused-session-browser.audit.cjs` 与 `tests/chat/ui/history-feedback-browser.audit.cjs` 核对气泡视口、跨日时间、四态状态环（运行中为芒果橙，侧栏宽屏 12px、手机 13px）与未用草稿边界。
- [实拍复核] `tests/chat/ui/chat-attachments.audit.js`、`tests/chat/ui/verify_attachments_browser.py`（含 `tests/chat/ui/verify_attachments_browser.cjs`）、`tests/chat/ui/verify_reset_cards_browser.cjs` 与 `tests/chat/e2e/verify_chat_queue_browser.cjs` 核对附件缩略图、重置卡与双浏览器排队实时同步。
- [自动] `apps/web/src/components/ModelPicker.test.tsx` 与 `apps/web/src/api/chatStreams.test.ts` 验证模型档位双语、未知来源不冒用品牌与连续正文增量隔离。
- [自动] `npm --prefix apps/web test -- memoryUpdate.test.ts App.test.tsx -t 'memory update'` 验证工作台、历史分页与消息增量按消息 ID 去重，空正文保留，乱序按时间展示，同刻含记忆更新时按 ID 排序，跨多页重叠只显示一次。只有成功的系统消息可显示非零数量，负数、缺项、失败、普通系统消息、旧提示及派派详情失效事件均不触发。跨账号、会话隔离，重连和回前台不重复，不打断同一流式气泡、不滚动抢焦点、不改预览或未读、不弹通知。
- [实拍复核] `tests/chat/ui/memory-update.audit.cjs` 逐张检查 Chrome 与 Electron 浅深、中英文、分栏与窄列大字。胶囊相对聊天列居中，前后留白，单类、双类按添加、更正、移除排列，三类或宽度不足显示合计，读屏含完整分类。文字自然换行，无裁切、图标、操作栏或重复提示。
- [自动] `npm --prefix apps/web test -- hostVectors.test.ts -t 'shared SSE'` 对照共享事件样本，旧记忆保存事件不进入设备同步，原有设备、派派、账号和流式消息仍能正常识别，记忆变化仍使旧的详情读取失效。

## 文件引用卡异地预览与下载

- [自动] `apps/desktop/test/chat-files.test.cjs`、`apps/desktop/test/runner-config-ipc.test.cjs` 验证 Electron 同机原件定位、跨节点和非法路径拦截、原件移走与授权撤销错误，不向渲染进程返回路径。
- [人工必核] UI（视觉橙实施时补齐实拍）：深浅主题逐张核对 Markdown、图片、视频拖动、PDF 和代码全屏预览、超长日志截断提示及 HTML/SVG 源码隔离；不支持类型无预览入口，异地下载与原件一致。Web 只提供异地下载；Electron 同机已授权原件能在系统文件夹定位，换机、撤权或原件移走不打开。

## 作品画布

- [自动] `canvasSurface.test.ts`、`canvasState.test.ts`、`App.test.tsx -t 718`：沙箱渲染只接受授权实例；按钮、整数滑杆切换与全屏返回不丢状态，丢 ACK 保留冻结快照。
- [实拍复核] `node apps/web/test/canvas-preview.cjs --check`：逐张核对 samples 双作品、narrow 窄屏深色重试、chart 全屏无裁切；离线模拟回执不算真实发送。
- [人工必核] Web 与 Electron 各在隔离栈点按钮、拖整数滑杆，核对 PUT 保存，退出全屏后随下条消息自动携带 `canvas_states`，ACK 后不重送。

- [实拍复核] `tests/chat/ui/topics.audit.cjs` 核对真实 Chrome、Electron 宽窄中英深浅图。侧栏选中和红点各归一行，宽屏主会话与当前话题并列，信息与话题侧栏不盖聊天，窄屏无切换器。拆分、拒绝、跳转和归档禁发时按钮与摘要完整，无重复正文。
- [自动] `npm --prefix apps/web test -- topics.test.ts topicDirectory.test.tsx` 验证归属、异常投影、码点、切号、切页、重连和过期回执，已失效的跳转卡不得进入话题。

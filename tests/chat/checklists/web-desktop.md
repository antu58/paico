# 会话对话、排队打断、引用待答、附件与画布 · Web / Electron

按[共通清单](../checklist.md)定点选测。Chrome 宽窄与 Electron 共用聊天顶部，分别验证实际点击和窗口拖动边界。按需取图，所取每张都目检。渐隐和模糊仅人工滚动体验，触控、读屏、滚动位置和帧耗时独立核验。

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

- [自动] #1191 `npm --prefix apps/web test -- App.test.tsx -t 'chat task links|closed handoff task'`。合成消息的编号和带标题的任务链接打开同一类模态详情，覆盖本地任务、全文内历史任务、无权限和迟到回包。收发动态和搜索结果继续打开抽屉。
- [实拍复核] #1191 `SKIFF_QA_CASE=chrome python3 tests/run.py tests/chat/ui/message-task.audit.cjs`，另选 `electron` 和 `mobile`。点按上述两类链接。Electron 和宽 Chrome 核对整窗居中，窄 Chrome 核对底部贴边、拖柄下拉和模拟的键盘视口，真机另核安全区和键盘。深色大字长文只滚动一处，更多和关闭始终可达。试按 Tab、Esc、遮罩、关闭，逐层退出菜单和编辑，核对原消息位置、焦点和未发草稿。另点负责人、动态回到对应会话，核对异常状态。

- [自动] #1084 `Handoff.test.tsx` 与 `first-person-cards.audit.cjs --reply-failed` 区分设备原话和调度反馈，核展开、窄屏、深浅与中英文。`ChatReply.audit.cjs` 的 `markdown` 覆盖 320 大字、390、1440 与桌面端，逐项量 1092c 正文行距、段距、小标题和滚动定位。隔离 Electron 配置首次登录时先点本机引导内的「暂不」，核对对话恢复可操作，加载扩展时也一样。

- [自动] #1092c `ResourceFile.test.tsx` 验证已授权消息的图片分组、图注和时间图表。只在本条消息的资源清单取图，其他链接、正文代码、撤权、重绘及切号不带来新读取权。窄屏交互封面铺满预留区域，普通截图保留原图比例。真实触屏横拖曲线跟随，竖滑聊天不改选时。交互暂不可用但仍有原件读取权限时，明确标出静态预览，保留下载和返回，脚本不执行。

仅列 Web 与 Electron 桌面端差异行为；共通契约按主清单执行。

- [自动] #1040 `BotView.test.tsx`、`chatStreams.test.ts` 与 `reply.audit.cjs` 的 `long-stream` 定点追加大表格和连续列表。增量不反复解析长块，贴底时显示最新内容，上翻后不夺回滚动。结束后恢复完整 Markdown，检查表格展开和列表末行。构建不得混用同一模块的静态与动态导入，复验 `message-resource.audit.cjs chrome light files/batch` 的 ZIP 内容与失败项。
- [实拍复核] #1040 Chrome 浅色和 Electron 深色各看一次 `long-stream` 的生成中与结束画面，检查光标、换行、表格操作和输入框边界。
- [实拍复核] 按影响选用 `SKIFF_QA_CASE=chrome-1210-light-zh python3 tests/run.py tests/chat/ui/topics.audit.cjs` 或 `chrome-393-dark-zh`，在同一会话放入超长本人消息、方案 C 回复、内部工具事件、单行设备收发、待拆任务和截图。展开全文并返回、展开收发行、确认拆题，核对三态头像、附件与唯一回执。另用隔离身份核对邀请码墙和已授权的管理入口。任何串号、越界、页面异常或控制台错误均失败。
- [自动] #1029 `BotView.test.tsx -t 'user message lines'` 校验共用 Markdown 缓存时本人消息保留空行和缩进，派派的段落与流式标记独立。
- [实拍复核] #1029 [长消息入口](../index.md) 的 `reader` 按影响选择 Chrome 或 Electron，按需用 `chrome dark 320 en reader` 核大字。改变气泡可用宽度后重新判断，检查行数边界与热区。选取阅读文字，核隔离剪贴板与成功提示。Esc、关闭和遮罩均恢复入口焦点与阅读位置，嵌套表格先关最上层。
- [自动] #1032 `npm --prefix apps/web test -- App.test.tsx memoryUpdate.test.ts PaiMotion.test.tsx -t 'tool steps'`。只接收当前会话已提交的短标签，拒绝畸形步骤，不带原参数。工具步骤只影响头像动效，不进入聊天区。旧缓存按所属轮次排序，不重放运行动画。实时出字时不重绘千组历史步骤。当前轮执行中停止思考动画，头像干活，仅剩设备执行时回原照姿势，收稳即停绘，不打盹。
- [实拍复核] #1032 `node apps/web/src/components/ChatReply.audit.cjs chrome light 390 zh tool-steps`，另选 `chrome dark 1280 zh`、`electron light 880 zh` 和 `electron dark 1152 en`，末项均为 `tool-steps`。通过回环 SSE 逐步核对三次执行期间不插入步骤或状态卡、设备收发单行和最终正文，检查深浅色、窄屏热区、头像与输入框边界。用 `chrome dark 320 zh tool-steps` 叠加千条历史，核对换行跟随和浏览旧消息时不抢滚动。
- [自动] #1020 `npm --prefix apps/web test -- BotView.test.tsx components.test.tsx -t 'reply Markdown|folds only long tables|reuses chat Markdown'`。同文复用缓存时只有派派回复显示语言栏、警告和数字列对齐。追加列表、代码时复用前文，块内空行与跨段引用保持完整。代码复制不带光标或按钮，展开与全屏仍保留全部行。
- [实拍复核] #1020 以 `VITE_MODE=remote VITE_API_BASE=/` 构建 Web 和桌面，按[长回复入口](../index.md)选择 `markdown`。本机逐片推送后上滑，核对阅读位置、流式转历史、隔离剪贴板和复制反馈。另选 `chrome dark 320 zh markdown` 检查浏览器最小字号 18px 下的代码横滚、复制热区与长路径。深浅原图分别检查标题、列表、代码、引用和全屏表格，等弹窗淡入结束后再截取表头。
- [自动] `npm --prefix apps/web test -- HostDevices PaiMotion jelly`。中英文 `model_unavailable` 不在聊天顶部挂提示行；读屏状态、详情与模型选择的不可用提示保留，其他宿主异常照旧。用实际网格投影核对静态原照与停绘机位的取景，含正面耳机扩边。
- [实拍复核] `tests/chat/ui/topics.audit.cjs` 合成会话中切换模型可用性，Chrome 宽窄屏与 Electron 核对原提示位置透传、阅读中同一条消息和输入框不动。固定视窗和头像，对照挂机、打盹、思考、工作、仅设备、减弱动态与 WebGL 丢失和恢复时的伞盖；触手、键盘和饰品外展不计入主体，胶囊不挤压头像。
- [自动] `npm --prefix apps/web test -- PaiMotion jelly`。本派跨话题按工作、思考、挂机排序，公开工具、后台轮次和协作优先，首字后不再思考。仅设备运行时同一模型回原照角度并停绘，仍可旋转和打开活动；撤回另一话题的工作或思考后也无打盹闹钟。真正空闲满一分钟才打盹。按实际模型核验四腕前后及固定根部、八款饰品、1.776 秒八连敲与换侧起手、第一五八拍抬腕及键程、主体刚性；换装和图形失败不破坏聊天。首屏直接绘制网格，只创建一个渲染器。切话题和增量不重播。假钟核对约 20 fps 挂机、60 秒后打盹、熟睡与静止停调度、遮挡和后台暂停、恢复不追帧。
- [自动] `SKIFF_QA_CASE=chrome-1264-light-zh python3 tests/run.py tests/chat/ui/topics.audit.cjs`，另选 `chrome-390-dark-zh`、`electron-1080-dark-zh` 及对应英文用例。25 条消息，另一话题持续协作，工作台快照反复移除、恢复当前会话唯一设备。回顶、刚离顶、中段、贴底逐帧核对同条正文和输入框的视口坐标，原本贴底保持贴底；空闲无胶囊占位。回顶日期避开胶囊完整热区和焦点框。回顶和从侧面滑离 6 px，聚焦前后实点日期上沿、中心、下沿，核对原始触点、事件坐标和目标，均不打开活动。头像和胶囊触屏热区至少 44×44，边缘内 1 px 可点，外侧近处不吸附；侧边附件可打开、滚动。误触和拖动后仍能点按、键盘和无指针激活。手动上翻后追加流式正文不抢回滚动。
- [实拍复核] `SKIFF_QA_CASE=chrome-392-dark-zh python3 tests/run.py tests/chat/ui/topics.audit.cjs`，另选 `chrome-1278-light-zh`、`electron-780-light-zh` 和 `electron-1278-dark-zh`。其中 `tests/chat/ui/chat-portrait.cjs` 记录真实绘制。忙时渐隐下缘在胶囊中心下约 6 px，正文起读位置独立保留。竖滑优先，轻拖旋转松开回正且不打开，轻戳只打开一次，留白透传，键盘可开关，短窗和触屏可操作。记录实际 WebGL 绘制次数，检查离线、减弱动态、无 WebGL 退回原照且入口仍可用。`chrome-1291-light-zh`、`electron-1291-light-zh` 用编辑器保存 +37° 耳机照片，拖转回正、两次真实丢失与恢复；核对原画布、最新状态、骨骼机位、遮挡停绘与恢复后的实际绘制。抽查饰品上缘、首行和胶囊边界；慢滚文字和图表、托腮轻点、敲键时四下摇头、后腕和饰品延迟跟随、抬眼点头由人现场体验。
- [自动] `npm --prefix apps/desktop run build && node --test apps/desktop/test/portrait-visibility.test.cjs`、`npm --prefix apps/web test -- PaiMotion`。冷启、重载和换装挂载先同步真实窗口状态，卸载释放监听。覆盖锁屏、休眠、完全遮挡、隐藏、最小化、关到托盘和恢复。可见但未获焦仍绘制，重复事件不增调度，隐藏时更新的状态恢复即生效。另用隔离 Electron 无调试连接，先关闭引导、确认无弹窗且工作或思考中，交叉核对原生窗口与 WebGL 实际绘制。屏幕已锁时只验停绘，不唤醒或伪造焦点，不把未曝光、弹窗或无画布样本算作恢复通过。

- [实拍复核] `node apps/web/src/components/ChatReply.audit.cjs chrome light 390 zh steps`、`node apps/web/src/components/ChatReply.audit.cjs electron dark 1152 en steps` 逐图检查第一、第二步各有独立正文，无思考三点、内部参数或遮挡。终答到达后检查没有重复气泡。
- [自动] `apps/web/src/api/chatStreams.test.ts` 主人轮出现工具摘要后停止等待动画，仍可打断，正式终答单独显示。

- [自动] `npm --prefix apps/web test -- App.test.tsx chatStreams.test.ts -t 'thinking time|waiting dots|thinking after device'` 用单调假钟验证仅收到本轮开始后满 3 秒在名称右侧显示，整分、跨分、跨小时、重放、切会话、断线续计、排队、缺起点、首字、待确认、停止与失败；每秒不重刷消息、不滚动、不发请求。
- [实拍复核] 按[界面定点选测](../../shared/environment.md#界面定点选测)的 `typing` 示例 在独立预览页模拟中文组合输入期间插入待决卡，逐张核对深浅色、宽窄屏草稿与历史阅读位置不跳，组合上屏后仍在原输入框。
- [实拍复核] `apps/web/src/components/ChatReply.audit.cjs` 的 `thinking` 场景用隔离合成数据，逐张检查 Chrome 宽窄与 Electron 中英文深浅色。阈值前只有原三点，计时淡灰单行、三点右侧约 9 px，长名称不占正文位置，首字后无计时，头像、气泡、底部时间与操作不移位。
- [自动] `npm --prefix apps/web test -- App.test.tsx -t 'workspace title bar|localizes notifications'` 核对主会话固定、已打开话题可切换、建派与详情入口，以及全局通知的本地化，不提供自由新建会话。
- [自动] `npm --prefix apps/web test -- SessionTitle.test.tsx` 验证首尾空白、换行、组合表情按 Unicode 码点计 1–60、未变与超长禁保存、输入法选词不提交、取消与迟到回执、结构化错误和身份隔离。
- [自动] `npm --prefix apps/web test -- App.test.tsx -t 'updates visible search titles'` 验证增量更新时搜索结果中的消息与会话标题一起刷新，不沿用旧标题的高亮位置。
- [自动] #1202 `App.test.tsx`、`components.test.tsx` 和 `workspaceSync.test.ts` 覆盖宽窄会话及归档行。需要你、进行中、未读、空依次互斥，行按钮只读当前状态，运行环没有绿点。结束后按未读恢复，先读后结束和重连旧快照不回显。窄屏主会话保留，桌面弹窗仅列话题。
- [自动] #1061 `App.test.tsx` 核对历史话题单行、选中与状态环、菜单分立。
- [实拍复核] #1061 构建 Web 和桌面端后执行 `SKIFF_QA_CASE=chrome-1360-light-zh-history python3 tests/run.py tests/chat/ui/session-title.audit.cjs`，另选 `electron-1360-light-zh-history`、`electron-1040-dark-en-history` 和 `chrome-360-dark-en-history`。活动 → 会话及归档列表中长中文和无空格英文标题只占一行，按可用宽度省略，悬停及读屏保留全名。右上更多对齐标题，菜单开关不进话题。话题不显示日期、草稿或摘要，不占次行。核对选中、焦点和触屏进入目标。
- [自动] `tests/chat/ui/session-title.audit.cjs` 在隔离回环服务核验行菜单（含右键与键盘），聊天顶栏不重复放菜单，主会话不可改。生成只发空对象，停止、手改、关闭中断生成 HTTP，重生成可撤销，只有显式保存提交标题。核对冲突保留草稿、标题同步更新、顺序与聊天内容不变。手机上滑到旧消息，切换话题、改变宽度、关面板后从列表重开，阅读位置和草稿均保留。模拟键盘压缩可视区后，编辑框和操作区仍可见。
- [实拍复核] `tests/chat/ui/session-title.audit.cjs` 逐张复核 Chrome 宽窄屏与 Electron 中英文、深浅色的选中态、生成环、错误和冲突，确保输入区只有一层边界，冲突不叠加过期回执的通用报错，菜单不越界、主操作可见、窄屏触区不重叠。
- [人工必核] 用两端同账号同时编辑并撤权，核对最新标题可见、明确覆盖前不提交、无权或已删除会话不能写入，切账号后旧建议不出现。用触屏大字和中文输入法确认键盘弹出时可编辑和保存。

- [实拍复核] `tests/chat/ui/reply.audit.cjs` 覆盖 `race`、`receipt`、`question`、`device`、`failure`、`grant`、`decline` 动作，用轻量断言核对五击只发一次、丢回执消退与流式原卡即时决策。按需目检待答胶囊和失败单条原因。
- [实拍复核] `tests/chat/ui/message-resource.audit.cjs` 验证 `transfer/retry` 与 `artifact/version` 等单动作，确认移动仅重试失败项且恶意 SVG 仅展示源码。
- [实拍复核] `tests/chat/ui/repeat-copy.audit.cjs` 验证 Chrome 浅/窄深与 Electron 深色下连续三次复制仅显示一条顶部提示、上沿不动且草稿与引用保留。
- [自动] `App.test.tsx` 的 `710 resends the same Main session` 回放未入库的 `409 PAI_HOST_OFFLINE`。点原气泡失败标记并确认重发，原会话、正文、发送键和附件顺序不变，附件不重传，新草稿保留。另验明确拒收后可恢复编辑，改稿再发使用新键，已有新稿时拒收不覆盖。
- [实拍复核] `tests/chat/ui/chat-queue-browser.audit.cjs` 与 `tests/chat/ui/first-person-cards.audit.cjs` 在预览流受控暂停时核对排队、打断、选区与阅读位置，核对失败重发（710）、队列浮层与聊天展开设备收发行（813）按钮同高、键盘焦点及窄屏换行。设备运行时隐藏空思考，收起列表后不重复显示工作入口。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs --inspector` 逐图核对详情开合与跨宽度返回时保留草稿、输入焦点和在读消息，Esc 仅关模型子窗，选择历史进入目标会话。
- [实拍复核] `tests/chat/ui/session-switch-browser.audit.cjs` 与 `apps/web/src/components/HostWorkspace.audit.cjs`（`--models`）核对会话正文隔离、八品牌矢量标与快速闪电标识（标准档无闪电占位）。
- [实拍复核] `tests/chat/ui/chat-viewport-browser.audit.cjs`、`tests/chat/ui/message-time.audit.cjs`、`tests/chat/ui/desktop-message-time.audit.cjs`、`tests/chat/ui/session-rings.audit.js`、`tests/chat/ui/unused-session-browser.audit.cjs` 与 `tests/chat/ui/history-feedback-browser.audit.cjs` 核对气泡视口、跨日时间、四态状态环（运行中为芒果橙，侧栏宽屏 12px、手机 13px）与未用草稿边界。
- [实拍复核] `tests/chat/ui/chat-attachments.audit.js`、`tests/chat/ui/verify_attachments_browser.py`（含 `tests/chat/ui/verify_attachments_browser.cjs`）、`tests/chat/ui/verify_reset_cards_browser.cjs` 与 `tests/chat/e2e/verify_chat_queue_browser.cjs` 核对附件缩略图、重置卡与双浏览器排队实时同步。
- [自动] `apps/web/src/components/ModelPicker.test.tsx` 与 `apps/web/src/api/chatStreams.test.ts` 验证模型档位双语、未知来源不冒用品牌与连续正文增量隔离。
- [自动] `npm --prefix apps/web test -- memoryUpdate.test.ts App.test.tsx -t 'memory update'` 验证工作台、历史分页与消息增量按消息 ID 去重，空正文保留，乱序按时间展示，同刻含记忆更新时按 ID 排序，跨多页重叠只显示一次。只有成功的系统消息可显示非零数量，负数、缺项、失败、普通系统消息、旧提示及派派详情失效事件均不触发。跨账号、会话隔离，重连和回前台不重复，不打断同一流式气泡、不滚动抢焦点、不改预览或未读、不弹通知。
- [实拍复核] `tests/chat/ui/memory-update.audit.cjs` 逐张检查 Chrome 与 Electron 浅深、中英文、分栏与窄列大字。胶囊相对聊天列居中，前后留白，单类、双类按添加、更正、移除排列，三类或宽度不足显示合计，读屏含完整分类。文字自然换行，无裁切、图标、操作栏或重复提示。
- [自动] `npm --prefix apps/web test -- memoryUpdate.test.ts App.test.tsx -t 'context compaction'` 只接受本会话明确 system、sent 且 context_compaction.summarized_messages 为正整数的消息。缺失、null、未知字段、零、负数、小数、字符串、布尔、数组、对象错型和正文相同的普通消息均不误显。SSE 仅触发回读，历史、工作台、增量和重连按消息 ID 去重，同数不同 ID 分开、同刻按 ID 排序。切号切会话不串数据，保留记忆、流式气泡、思考计时、预览、未读、焦点及阅读位置，不弹提示。
- [实拍复核] `tests/chat/ui/memory-update.audit.cjs` 逐图检查 Chrome 和 Electron 主会话、话题、中英文深浅色与窄宽大字。「已整理较早对话上下文」或「Earlier context summarized」与记忆胶囊同屏、同色、相对聊天列居中，不裁切，只有静态文字，无数量、时间、头像、动画、操作或加载态。长历史底部和阅读中插入均不抢焦点或主动滚动。
- [自动] `npm --prefix apps/web test -- hostVectors.test.ts -t 'shared SSE'` 核对 `turn.context` 只存在于宿主帧，对照共享事件样本，旧记忆保存事件不进入设备同步，原有设备、派派、账号和流式消息仍能正常识别，记忆提交后随派派资料刷新时间，信息页不请求正文。

## 正文文件的异地预览与下载

- [自动] `apps/desktop/test/chat-files.test.cjs`、`apps/desktop/test/runner-config-ipc.test.cjs` 验证 Electron 同机原件定位、跨节点和非法路径拦截、原件移走与授权撤销错误，不向渲染进程返回路径。
- [人工必核] 深浅主题逐张核对 Markdown、图片、视频拖动、PDF 和代码全屏预览、超长日志截断提示及普通 HTML 静态隔离与 SVG 源码展示。不支持类型只给说明和下载，异地下载与原件一致。Web 按权限提供预览和下载；Electron 同机已授权原件能在系统文件夹定位，换机、撤权或原件移走不打开。

## 作品画布

- [实拍复核] `python3 tests/run.py tests/chat/ui/message-resource.audit.cjs chrome light artifact/inline`，另选 `artifact/legacy` 检查空标记不能获得脚本权限。桌面改用 `electron dark`，深浅色、宽窄屏核对文件链接按需打开独立预览，源码只读，切回预览不退页，外联被拦截。

- [自动] `canvasSurface.test.ts`、`canvasState.test.ts`、`App.test.tsx -t 718`：沙箱渲染只接受授权实例；按钮、整数滑杆切换与全屏返回不丢状态，丢 ACK 保留冻结快照。
- [实拍复核] `node apps/web/test/canvas-preview.cjs --check`：逐张核对 samples 双作品、narrow 窄屏深色重试、chart 全屏无裁切；离线模拟回执不算真实发送。
- [人工必核] Web 与 Electron 各在隔离栈点按钮、拖整数滑杆，核对 PUT 保存，退出全屏后随下条消息自动携带 `canvas_states`，ACK 后不重送。

- [自动] `topicDirectory.test.tsx` 直达后马上换会话，迟到的首页不抢当前选择。重连只复核受影响的会话，失败不视为删除，切号或撤权清除阅读位置。
- [自动] `apps/web/src/api/topicDirectory.test.tsx` 验证远端归档、删除回退主会话，网络故障不误判删除。
- [自动] `App.test.tsx`、`tests/chat/ui/topics.audit.cjs` 核对无横排标签和重复入口，0、1、4、5+ 个话题，同名按 ID 选中，关面板不写会话，不改变最近四个排序。切回主会话或打开详情不丢文字、引用或附件。右键、Shift+F10 或更多按钮可管理，主会话无管理菜单。
- [自动] `npm --prefix apps/web test -- App.test.tsx SessionTitle.test.tsx`。桌面网页和 Electron 的活动标题、居中分类、关闭同排，分类选中用淡紫底。键盘可切换会话、进行中、任务。会话仅列普通话题，当前行浅灰，状态独占一列，已读和已处理收进更多。底部左侧已归档、右侧「＋ 新建」。主会话从侧栏派派主行进入，归档当前话题回主会话。窄屏 Web 保留原布局和主会话首行。忙时水母和无数字箭头的绿点胶囊均默认进行中；空闲无胶囊，水母默认会话。仅显示当前会话协作和去重设备，确认后才停止所选工作。任务含已完成，点进详情，其他会话任务不出现。
- [实拍复核] `SKIFF_QA_CASE=chrome-1320-light-zh python3 tests/run.py tests/chat/ui/topics.audit.cjs`，另选 `electron-1320-dark-zh`、`chrome-1100-dark-en`、`electron-1100-light-en`。核对单行头、空列表、四行与分页列表、三页切换等高、归档返回滚动位置和键盘焦点。
- [实拍复核] `PAICO_PHONE_ONLY=1 python3 tests/run.py tests/chat/ui/topics.audit.cjs` 按需抽查手机聊天页。右上横向三点无内圈，读屏保留详情名称，点按直接进派派详情，返回仍选中原话题。按[共通用例](../checklist.md#主会话与话题)从空闲头像开会话，忙时头像和胶囊都开进行中。主会话置顶，长标题单行，触屏管理可长按或用读屏操作，热区至少 44 px。检查轻引用定位与取消，关面板再开保留草稿。
- [实拍复核] `tests/chat/ui/topics.audit.cjs` 按影响抽查 Chrome 或 Electron，叠加窄窗或长英文。派派名与灰色 # 后标题左齐，单行选中，柔红需要你、芒果橙运行环、绿色未读点各归其行。大屏铃铛在左轨头像上方，Electron 头像按整窗居中，Web 按会话区居中。手机保留返回和身份。会话末尾切换归档列表，返回保持位置。长标题单行省略，右键、键盘或长按可管理，关闭面板不归档、不标记后台已读、不写会话。拆分、拒绝、跳转和归档禁发时按钮与摘要完整，无重复正文。
- [自动] `tests/chat/ui/topics.audit.cjs` 手机对话列表右上依次为搜索和建派。搜索自动聚焦，筛选、结果跳转与返回保留上下文。底栏仅有对话、设备、通知、我的，通知页可独立进入，未读绿色点不因进页消失，进入聊天隐藏底栏。
- [自动] `tests/chat/ui/topics.audit.cjs` 手机通知页转宽屏后点左轨铃铛，焦点回到当前通知页，不叠加第二份通知。转回窄屏仍选中通知，未读点和原条目保留，可跳转并返回。
- [自动] `npm --prefix apps/web test -- topics.test.ts topicDirectory.test.tsx workspacePrivacy.test.ts App.test.tsx` 验证离线恢复按派派补唯一主会话并保留旧记录，编辑草稿不改变最近四条的顺序，重开原话题恢复草稿。检查归属、异常投影、码点、切号、切页、重连和过期回执，已失效的跳转卡不得进入话题。输入「字」后话题行仍为单行标题。
- [人工必核] 在最近话题输入「字」后切走。按[主会话与话题](../../../DESIGN.md#主会话与话题)验收，话题行保留单行标题、状态与管理操作，不展示草稿，最近四个位置不变。重开原话题恢复「字」，切换账号不串稿。

## 聊天输入框粘贴文件

- [自动] `npm --prefix apps/web test -- App.test.tsx -t 'desktop local file references|keeps archive read-only'` 核对多格式粘贴优先取文件列表一次，列表为空时可从文件项取回单个文件或截图。沿用拖入的同机引用、目录、去重、移除、跨机传输、数量限制和失败提示，迟到结果不进入新会话，归档不显示输入框。
- [自动] `npm --prefix apps/web test -- ChatAttachments.test.tsx` 核对切换账号后旧附件回执失效、图片预览与发送、空文件与超大附件拒绝。
- [实拍复核] `tests/chat/ui/paste-files.audit.cjs` 在隔离 Chrome 和 Electron 回放合成粘贴，按需取图目检窄屏长文件名或失败提示，用断言验证移除，引用、正文、选区和原附件保留，卡片不遮挡发送钮，确认发送前没有新消息。
- [人工必核] 在独占测试桌面使用自造文件，从 macOS Finder 按 ⌘V、Windows 资源管理器和支持文件复制的 Linux 文件管理器按 Ctrl+V，另试系统粘贴菜单。单选和多选（含空格、中英文、图片）均只加入一次，其他编辑器保持原行为。路径、file:// 和网址按纯文本长度处理，不读取所指文件。浏览器仅处理实际提供的文件对象。

## 文件引用与全屏阅读

- [实拍复核] #1084 `tests/chat/ui/message-resource.audit.cjs` 的 `files/image`、`files/batch`、`files/boundary`、`artifact/inline` 和 `artifact/legacy` 只从 Markdown 链接或正文图片进入铺满视口的预览页，页面内返回和下载。核对位图仅进入视口才鉴权读取，放大复用原图，普通 HTML 禁脚本，获准自包含作品仅沙箱内可操作。核对当前项原字节和同组多项下载，单项离线不能影响其他项。

- [自动] `ChatAttachments.test.tsx`、`remote.test.ts`：本人和派派的聊天 Markdown 站内附件位图用已登录接口读取，禁止重定向。点击打开同图的独立预览，不跟随外层链接，关闭回到原处。切图和卸载取消读取、释放临时地址，解码失败立即释放并可重试，迟到结果不串图。公开图片、外站、非附件路径不借用鉴权，非位图和危险协议不进入预览。
- [自动] `platform/gateway/internal/gateway/web_access_test.go`、`serviceWorker.test.ts` 和 `ResourceVideo.test.ts`：已登记来源可预检 Range 并读取分片、截断和文件名响应头，未登记来源无授权；带 Authorization 或 Range 的真实请求不进入壳缓存，仅同源临时视频通道转发至发起页。

- [自动] `ResourceVideo.test.ts` 验证 Service Worker 仅向发起页转交同源视频读取，并保留 nosniff、sandbox 和 private, no-store 保护。
- [自动] `cd apps/web && npm test -- resourceRequests ResourceFile ResourceVideo` 核对仅按授权类型开放五类，旧卡按需补读一次，未知和 none 只显示说明与原件下载。下载无预览参数，预览鉴权不进 URL、禁止重定向。校验 206 起止和总长、416 拒绝、512 MiB 上限及取消。文本最多 1 MiB，按头或原大小提示，舍弃残缺 UTF-8 尾字，完整普通 HTML 可在全屏隔离区静态预览与切换源码，截断 HTML、SVG 和 XML 只显示源码，Markdown 无远端图片、链接、脚本和本地资源。
- [自动] `cd apps/web && npm test -- ResourceFile` 校验桌面同机非空节点和桥接方法，定位只传卡、条目和节点 ID，六类错误中英提示且不补下载。跨机与浏览器只下载原件。同机截断引导打开原件。图片加载中进入全屏，加载完成后保留全屏，解码失败释放临时地址。切号、切会话、离线、撤权、关闭和换文件（含另一张卡）取消读取并清空预览，迟到结果失效。
- [实拍复核] `tests/chat/ui/message-resource.audit.cjs` 分别运行 chrome、electron 的 files/gallery、files/movie、files/legacy、files/offline 和 files/switch，逐张核对中英深浅、宽窄屏正文链接、全屏标题的长名扩展名和来源，工具栏操作（含同组文件全部下载）至少 44px、加载与失败。五类全屏进退不丢草稿、位置与焦点，窄屏横图放大后主体仍居中、PDF 翻页缩放、视频播放暂停和拖动后画面可见，回环服务记录授权 206 分段与 416、中断，不触达外部。
- [实拍复核] `tests/chat/ui/message-resource.audit.cjs electron dark files/reveal` 以隔离桥接替身逐图检查同机和异地行、长名、主操作、无路径定位参数与失败提示，同卡异地项走普通下载并核对原字节。
- [自动] `tests/chat/ui/reply.audit.cjs chrome light 390 zh boundary` 历史文件只留文件名链接，预览页才提供下载。未授权的类型不读取预览字节，历史资源行无消息回复入口。
- [自动] `tests/chat/ui/topics.audit.cjs` 在读取中切换主会话、话题或归档当前话题，已打开预览立即清空，返回时不复用正文。
- [自动] `apps/desktop/test/runner-config-ipc.test.cjs` 通过真实预加载和主进程验证三项 ID 及 NOT_LOCAL、NOT_FOUND、FILE_CHANGED、ACCESS_REVOKED、NODE_OFFLINE、INTERRUPTED 六种失败，失败不定位、不下载。
- [人工必核] 接入桌面定位桥接后，用隔离工作目录的原件点击「在文件夹中打开」，确认只定位该原件，移动或撤权后给出准确提示且不产生副本。
- [自动] `npm --prefix apps/web test -- ModelPicker.test.tsx` 验证供应商和模型按各自来源识别，切换后旧图标和速度状态清除，未知或自定义来源不冒用品牌。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs --models` 在 Chrome 和 Electron 逐图核对中英深浅、宽窄屏与大字长名。首项按目录选择智能体，实体、无头和云端都显示原色图标。第二项直列模型，多来源按公开名称分组，按来源键选择和回读。设备和派派摘要统一显示智能体原色图标与模型名。仅同智能体不同来源的同名模型补来源名，非默认思考强度轻标，快速仅亮闪电。窄屏保留完整模型名和操作。核对改名回读、来源失效拒绝写入、切换后清除不支持的档位。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs --models --managed` 在 Chrome 与 Electron 核对托管普通用户从继承到覆盖、重开与回退；手机从对话列表打开主会话再进派派详情。首项按目录选择智能体，实体、无头和云端都显示原色图标。第二项直列模型，多来源按公开名称分组，按来源键选择和回读。设备和派派摘要统一显示智能体原色图标与模型名。仅同智能体不同来源的同名模型补来源名，非默认思考强度轻标，快速仅亮闪电。窄屏保留完整模型名和操作。核对改名回读、来源失效拒绝写入、切换后清除不支持的档位。

- [自动] `hostSnapshot.test.ts` 核验仅声明 `priority` 的目录仍提供标准和快速，旧快速选择按 `fast` 读入。
- [人工必核] 历史快速配置配合只含旧快速别名的目录，核验显示快速、保存回读为 `fast`。切换模型默认标准，快速选中前后均能看到「快速模式会加快用量／额度消耗」。真实缺少能力时不能选择快速。

- [自动] `cd apps/web && npm test -- canvasSurface` 独立 HTML 加载完成前不展示空白画框，拒绝异常帧。
- [人工必核] Chrome 深浅色宽窄屏从源码切回预览，首个可见画面有内容、可交互，关闭后旧页不再显示。
- [自动] `ChatAttachments.test.tsx` 生成的长文件名仅压缩主名，`.txt` 独立可见。
- [人工必核] 按[粘贴与长正文](../checklist.md#粘贴与长正文)分别验 2000 和 2001 码点、文件优先与键入长文。分别核对剪贴板文件对象和纯文本事件。只在排版受影响时按需取图，所取每张均目检。

## 居中派派与会话

- [自动] `npm --prefix apps/web test -- App.test.tsx -t 'keeps drafts across avatar|centers the Pai'` 验证单主会话不占行，保留头像身份、上下文菜单和键盘入口，文本与消息操作不依赖常驻头像和署名。
- [实拍复核] `tests/chat/ui/topics.audit.cjs` 对比不同宽度和深浅色，核对顶部头像与进行中胶囊对齐、双侧消息外沿与输入框齐平、聚焦仅加深中性细边，详情返回和键盘收放不挡正文。

- [实拍复核] `tests/chat/ui/chat-viewport-browser.audit.cjs` 对照同尺寸浅深色和聚焦状态，输入框只有中性细边，聚焦只加深边色，两态均无投影，位置、按键及键盘避让不变。连续测 1、4、5 行、自动折行和删除回缩，第五行起在框内滚动，保留内容及可见光标。
- [实拍复核] `tests/chat/ui/topics.audit.cjs` 读取服务端默认艾拉照片，比较挂机、另一话题执行、恢复挂机共用同一 3D 形象。

- [自动] `npm --prefix apps/web test -- chatStreams.test.ts workspaceSync.test.ts remote.test.ts BotView.test.tsx -t 'conversation order'` 覆盖乱序重连、未见过的旧轮、后到的发送与已读回执、后台任务与前台等待并行。用原消息标识直接打开上下文，前后翻页并回到最新。旧窗口不能清掉新消息未读，也不允许把未加载区间伪装成连续对话。
- [实拍复核] `node apps/web/src/components/ChatReply.audit.cjs chrome light 390 zh order`、`node apps/web/src/components/ChatReply.audit.cjs electron dark 1152 en order` 用本地合成接口插入从未见过的旧轮、首字计时和跨页引用。原文高亮尚未结束时收到终答再点回到最新，不可又跳回旧页。已读仅提交实际显示的版本。

## 存储与缓存

- [自动] #1093 `media-cache.test.cjs`、`session-cache.audit.cjs` 使用同一隔离桌面目录，清理位置 7 后收到同毫秒位置 8，真正退出进程再换页面端口。旧图保留占位，新图命中本机，两张图均不再发请求；登出再回原端口，副本与标记均为空。
- [自动] #1093 `mediaCache.test.ts`、`SessionCache.test.tsx` 验证桌面小图、轻量网页隔离与淘汰，换号、撤权、断线补清和在途迟到均不回填。`ResourceVideo.test.ts`、`SessionCache.test.tsx` 覆盖首次启动立即刷新时后台脚本已激活而页面尚未接管，能恢复分段读取，关闭后不再启动。
- [实拍复核] #1093 `tests/chat/ui/session-cache.audit.cjs` 网页从账号中心和派派信息进入「管理聊天记录」。检查新开标签、刷新和重新进入后均无浏览缓存卡、清理按钮、容量、媒体库或清理位置标记。桌面从本机设备进入「存储与缓存」，核对冷启动清除前账号副本、本机清理不删其他设备文件、旧图点按重载显示「正在加载…」、离线重试和新图可见时加载。两端确认框默认取消，Tab 与 Shift+Tab 在框内循环，提交中焦点留在框内，拒绝后回到取消，Esc 回到触发点。`chrome-1360-light` 新配置登录即刷新，`chrome-1360-dark` 等后台脚本激活后强制刷新。打开视频前确认深色页还没被接管，打开后成功接管、按需分段预览，关闭中止读取。清空后另一标签重连不请求已清图片。大文件从更多菜单下载。

## 入队与撤回

- [自动] `npm --prefix apps/web test -- App.test.tsx remote.test.ts -t 'queued withdrawal|queues real rows|authoritative 202 queue receipt'`。长文 Alpha 全文成功后才删，204 后刷新失败仍只在原草稿 Beta 前恢复一次，引用和组字保留。409、清理失败、全文失败不回填，不自动发送。
- [实拍复核] `tests/chat/ui/chat-queue-browser.audit.cjs` 默认流程和 `withdraw` 场景在隔离浏览器核对单条直显、四条可滚动、折叠数量、逐条更多、轻引用、待答、附件与入队同尺寸及快捷键。默认流程同时核对上传附件与本机文件计数。

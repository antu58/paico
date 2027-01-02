# 工作台、派派成员、实时同步与通知 · Web / Electron

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

仅列 Web 与 Electron 桌面端差异行为；共通契约按主清单执行。

- [自动] `App.test.tsx` 选 `highest sidebar status`，主会话与子话题行尾只显示并读出「需要你」→ 进行中 → 未读中优先级最高的一项，无状态留空。逐项解除后恢复仍有效的状态，运行时读过的消息结束后不再亮点。
- [实拍复核] `tests/workspace/ui/sidebar-pattern-b-browser.audit.cjs` 选 `desktop-light/buttons`、`electron-dark/buttons` 等浅深组合，核对运行环内无绿点，长标题省略、行高和标题宽度不变，切换时无双标记。

- [自动] `apps/web/src/main.test.tsx` 复现旧标签缺少懒加载资源。Vite 预加载、模块脚本或分块加载失败时，同一标签同一路径 15 秒内只自动刷新一次。重载后主入口或登录页的自动加载即使等过 15 秒才失败也不连刷。再次失败、已离线或无法保存刷新记录时显示可手动刷新的提示，普通业务错误不触发整页刷新。
- [实拍复核] 宽屏 Web 和隔离 Electron 打开派派信息，核对头像、名称、简介直达原编辑器，空简介能补，长简介可展开收起。取消无写入，保存只改目标字段，离线和删除中不能绕过限制。更多仍保留五项，存储和删除只在菜单里。模型在设备、只读记忆之前。浅色六技能、深色长名和空配置分别对照。鼠标端技能相邻中心距 36px，悬停和键盘焦点显示独立移除按钮，触屏常显。超过六项技能或四个连接器可展开收起，两组新建、连接器开关、状态和二级菜单均可达。窄屏 Web 和 Electron 保留原分组，技能、连接器空态与已有绑定时均显示无框同色「＋ 新建 / New」，提示和读屏分别点名对象。放大字号后文字完整，触区不小于 44px，技能选择和连接器菜单仍可打开。用 `SKIFF_QA_CASE=1280x800-light-member` 定向运行 `tests/workspace/ui/remote-surfaces.audit.js`。
- [实拍复核] 本机用 `BUILD_NUMBER=1 npm --prefix apps/web run build:preview` 和 `npm --prefix apps/web run preview` 打开工作台，保留标签页，把构建号改为 2 重新构建后点击「我的 → 账号」。核对仅刷新一次后可打开账号。再阻断账号分块请求，核对中英深浅提示与恢复网络后的手动刷新。

- [自动] #1072 `HostAcquisition.test.tsx` 和 `App.test.tsx` 回放 Web 已退出教学、已有派派、异机就绪和本机首次登录。桌面只认本机记录和本机就绪状态，本机注册后直接就绪不闪弹，暂不与完成都不写账号，首派邀请仍按账号显示。
- [实拍复核] #1072 `SKIFF_QA_CASE=light python3 tests/run.py tests/workspace/ui/local-onboarding.audit.cjs`，另选 `dark`。同账号先在 Chrome 关教学，再用全新 Electron 打开、暂不、重启、清本次配置重开。空态和侧栏新建都可直达设备配置，取消和设备就绪都回到原草稿，就绪后可创建。

- [自动] `npm --prefix apps/web test -- src/App.test.tsx -t "workspace title bar|global notifications"` 验证网页分栏固定锚点、桌面保留窗口按钮、通知更新与待办跳转。「我的」菜单仅列「账号」「设置」，不重复身份信息。点「账号」进入账号中心查看身份，退出须确认。通知项进入详情，待办直达原卡，重试与忽略沿用真实状态。
- [自动] `node --test apps/desktop/test/window-chrome.test.cjs` 核对 44px 原生窗口栏、Mac 交通灯中心 y=22 和 Windows 系统操作桥。
- [实拍复核] `tests/workspace/ui/workspace-titlebar.audit.js` 对比 Chrome 与 Electron 中英文深浅、长名、窄窗与大字。核左轨 60px、40px 热区、10px 间隔，搜索、两侧标题同轴。仅 Electron 聊天顶部派派按整窗水平居中。网页与 PWA 依旧在会话区居中。开合任一侧栏、切换话题和缩放时各自保持对齐，不与窗口按钮或活动入口重叠，正文和输入框仍按会话区对齐。左轨、正文、并排详情浅色纯白、深色同一深底。仅展开的派派详情左缘有一条极淡短竖线，顶部与底部留白，不贯穿标题栏，收起或切换非聊天页面消失。收起锚点不移动，选中底和消息气泡清晰。通知与我的只悬停即打开入口旁的小菜单，斜跨到菜单不闪退，可切换入口、移出收起，支持键盘与触屏。点击普通条目仅显示居中卡片，Esc、外部点击和关闭后保留原话题、草稿、阅读位置与栏位，确认与编辑优先。

- [自动] `npm --prefix apps/web test -- src/App.test.tsx -t "creates a hosted Pai without sending"` 新建普通派派时默认展示立体预览，未选择不提交头像，手动拍照后展示并提交所选照片。
- [自动] `npm --prefix apps/web test -- avatars.test.ts serviceWorker.test.ts` 核对离线头像目录只取一次、失败不启用，逐款读取服务端默认成片，核对 Web 与桌面共享解码器、目录顺序和首派专属色。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs` 分别以 `--resume`、`--guide`、`--presence`、`--notice` 运行，逐帧确认前后台往返、失焦聚焦、SSE 短断流与通知回跳期间清态/加载/闪烁与卸载均为 0，点击通知按原 `session_id` 定位最新回复。
- [实拍复核] `tests/workspace/ui/workspace-live-browser.audit.cjs` 与 `tests/workspace/ui/global-search-browser.audit.cjs` 验证双窗口实时增量、缺域保留/空域清除、历史任务编号全局搜索、关键词高亮与返回定位。搜索结果和任务详情在手机与宽屏间切换时各只保留一份，关闭详情后回到原结果。
- [实拍复核] `tests/workspace/ui/sidebar-pattern-b-browser.audit.cjs` 选 `desktop-light/buttons` 或 `phone-dark/draft`、`tests/workspace/ui/sidebar-b2-scenes-browser.audit.cjs` 选 `busy-phone-dark` 与 `SKIFF_QA_CASE=web-light-zh-1440/tasks python3 tests/run.py tests/workspace/ui/empty-center-browser.audit.cjs` 核对深浅宽窄侧栏分组、悬停、空组与空工作台居中布局。另选 `SKIFF_QA_CASE=web-dark-en-390/topics`，以话题面板扣除内边距后的中心为准，空状态文字横纵偏差各不超过 2 px。
- [实拍复核] `tests/workspace/ui/pai-creation-browser.audit.cjs`、`tests/workspace/ui/soft-avatars-browser.audit.cjs`、`tests/workspace/ui/rail-and-member-panel.audit.js` 与 `tests/workspace/ui/web-member-panel.audit.js` 核对新建表单缺设备、失败与取消、头像静态列表（`list-light`）、拍照与取消保存（`camera-dark`）、失败重试（`retry-light`）、跨页会话状态（`light/profile`）和派派详情热区（`web-1440-light/topics`）。新建表单选 `SKIFF_QA_CASE=retry-390-844-dark-en`，真实完成与回读另见 Host 工作台。
- [自动] `apps/web/src/App.test.tsx` 筛选 `nonmodal Web|preferred sidebar|workspace title bar|narrow drawer`：Web ≥960px 保留手选列表状态，768–959px 打开详情暂收列表、恢复宽度后尊重原偏好，<768px 单页返回；Electron 宽窗并排、手机断点改用抽屉。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs` 跑 `--inspector` 和 `--inspector --touch`，逐图对照中英深浅名片、长名、离线灰阶、模型和连接器；并排无压暗或遮挡，宿主可用时输入文字点亮发送钮、悬停加深，点击聊天不收栏，桌面顶栏或网页分栏上收起，单页左上返回。
- [实拍复核] `tests/workspace/ui/desktop-boot-browser.audit.cjs`、`tests/workspace/ui/desktop-window-audit.cjs`、`tests/workspace/ui/workspace-titlebar.audit.js` 与 `tests/workspace/ui/mobile-touch-browser.audit.cjs` 桌面窗口选 `SKIFF_QA_CASE=default-light-zh` 或 `wide-dark-en`，全量另核托盘重开。核对桌面冷启、拖窗区、顶栏与聊天列对齐、MCP 服务标题在列表上方、输入框静置和聚焦均无投影、聚焦只加深中性边色及窄屏触控扩展入口。
- [实拍复核] `tests/workspace/ui/brand-browser.audit.cjs` 与 `tests/workspace/ui/desktop-app-icon-browser.audit.cjs` 按端选 `chrome-zh-1440`、`chrome-en-390` 或 `electron`。核对浅深主题品牌标和 Dock。macOS 菜单栏另看 1×、2× 下 18 pt 原大图标，浅色、深色和选中时实心伞盖居中，双眼镂空，弧形留白与四条错落短触手清晰。
- [自动] `tests/workspace/ui/verify-icon-pack.py` 比对原图交付包，分别检查 macOS 菜单栏实心模板与 Android 空心轮廓。`node --test apps/desktop/test/app-icon.test.cjs` 核验各端窗口和托盘图标路径、尺寸与文件摘要。
- [自动] `tests/workspace/ui/verify_notifications_browser.py` 验证真实 Chrome 多标签页在屏状态上报与通知到达。
- [自动] `apps/web/src/api/notifications.test.ts` 与 `apps/web/src/api/workspaceSync.test.ts` 验证 SSE 重连补拉、换号清游标与差量原位合入。
- [实拍复核] `tests/workspace/ui/browser-rail-polish.audit.js` 与 `tests/workspace/ui/workspace-titlebar.audit.js` 按入口选 `web-light/chat` 或 `web-light/header`，核对对话、设备、技能和 MCP 常驻列表同宽，不含 60px 图标轨。视口 768–1199px 时列表宽 200px，1200px 起宽 264px，1291×872 时列表右缘位于 x324，切页、切换 1 项、2 项与多项、开合右栏时保持稳定。任务和定时任务沿用无常驻左栏的正文布局。长标题省略可看全，新增、更多、状态与收放入口可达。列表圆角 16px，无描边、阴影和玻璃。浅色底 #F8F9FB、选中 #EEF0F4，深色底 #101114、选中 #1D2026。派派、话题、设备的选中底铺满整行，圆角 7px，标题稍加粗，不加竖条、边框或阴影，保留悬停和键盘焦点。
- [自动] `tests/workspace/ui/browser-rail-polish.audit.js`、`tests/workspace/ui/layout-hierarchy-browser.audit.cjs`、`tests/workspace/ui/verify_decoupled_layout.cjs`、`tests/workspace/ui/overlay-browser.audit.js`、`tests/workspace/ui/remote-surfaces.audit.js`、`tests/workspace/ui/forms-feedback-browser.audit.cjs`、`tests/workspace/ui/core-audit-browser.audit.cjs`、`tests/workspace/ui/milestone-browser.audit.cjs`、`tests/workspace/ui/stage1-closure.audit.js` 核对浮层边界、表单反馈与核心布局无回归。
- [自动] `SKIFF_QA_TASKS_ONLY=1 node tests/workspace/ui/workspace-live-browser.audit.cjs` 两个隔离窗口同步任务状态，手机任务行随服务端待处理变化，进入我的不清除提醒，失去任务后移除详情和提醒。
- [实拍复核] Web 示例构建回环预览，设 `SKIFF_QA_URL` 后运行 `SKIFF_QA_CASE=320-en-dark-17 python3 tests/run.py tests/workspace/ui/mobile-nav.audit.cjs`。全量选 `all`，含英文深色 320 默认及 320、360、390、430、450 宽最小字号 17 px，从我的点 Devices 末字和 Notifications 首尾。中英深浅逐项实点四个按钮中心和首尾字，核对实际页面、读屏名称、顺序、唯一选中和加粗前后文字都在各自至少 44×44 的触区内。长译文不截断，宽屏只留侧栏。
- [自动] `npm --prefix apps/web test -- App.test.tsx -t 'mobile navigation|navigation glyphs'` 核对底栏对话、设备、通知、我的四项，任务与定时任务归我的，待你处理随当前账号的任务列表变化，换号后不沿用旧详情或筛选。宽屏按全局搜索、对话、设备、任务、技能、MCP 服务排列，通知在头像上方。
- [实拍复核] `tests/tasks/ui/task-tabs-browser.audit.cjs` 按定稿核对手机「我的 → 扩展」首行任务、页内「任务」「定时」切换、无待办与待你处理两态、窄屏大字热区，详情覆盖列表时其下的入口不可聚焦，状态靠右紧邻箭头，逐项打开宽屏入口，通知浮层状态和标题分行显示，缩窄后显示唯一通知页，横竖切换、短窗和键盘焦点下无裁切、重叠或重复入口。
- [自动] `npm --prefix apps/web test -- App.test.tsx -t 'mobile search|localizes notifications'` 核对手机对话首页搜索、新建顺序，搜索聚焦和返回位置、通知独立页与处理后消点，返回保留通知滚动位置，无派派时保留搜索和单个新建入口，聊天隐藏底栏。跨宽度保持当前会话，桌面铃铛在头像上方。
- [自动] `npm --prefix apps/web test -- HostSetup.test.tsx` 验证接入向导工具箱使用 Codex、Claude Code 各自的引擎标，登录与启用操作保持可用。
- [自动] `npm --prefix apps/web test -- ModelPicker.test.tsx` 切换宿主关闭旧草稿，派派详情的对话模型、提示和读屏只显示「模型 · 思考强度 · 速度」，无来源图标和占位，切换后按有效配置重绘，托管摘要与选项不外露 Agent，既有建派只选择宿主，不新增模型写入。

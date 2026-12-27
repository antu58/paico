# 工作台、派派成员、实时同步与通知 · Web / Electron

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

仅列 Web 与 Electron 桌面端差异行为；共通契约按主清单执行。

- [自动] `npm --prefix apps/web test -- src/App.test.tsx -t "workspace title bar|global notifications"` 验证网页分栏固定锚点、桌面保留窗口按钮、通知更新与待办跳转。我的一级菜单不重复身份，二级空白不退出，切项后返回恢复原话题、草稿和侧栏。
- [自动] `node --test apps/desktop/test/window-chrome.test.cjs` 核对 44px 原生窗口栏、Mac 交通灯中心 y=22 和 Windows 系统操作桥。
- [实拍复核] `tests/workspace/ui/workspace-titlebar.audit.js` 对比 Chrome 与 Electron 中英文深浅、长名、窄窗与大字。核左轨 60px、40px 热区、10px 间隔，搜索、两侧标题同轴。左轨、正文、并排详情浅色纯白、深色同一深底。仅展开的派派详情左缘有一条极淡短竖线，顶部与底部留白，不贯穿标题栏，收起或切换非聊天页面消失。收起锚点不移动，选中底和消息气泡清晰。通知与我的一级仅左侧渐进虚化，× 原位可点；二级先出正文，列表先左后上与正文齐头，切项不重播，减弱动态时直接就位，Esc 与左上返回回到原工作台。

- [自动] `npm --prefix apps/web test -- src/App.test.tsx -t "creates a hosted Pai without sending"` 新建普通派派时默认展示立体预览，未选择不提交头像，手动拍照后展示并提交所选照片。
- [自动] `npm --prefix apps/web test -- avatars.test.ts serviceWorker.test.ts` 核对离线头像目录只取一次、失败不启用，逐款读取服务端默认成片，核对 Web 与桌面共享解码器、目录顺序和首派专属色。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs` 分别以 `--resume`、`--guide`、`--presence`、`--notice` 运行，逐帧确认前后台往返、失焦聚焦、SSE 短断流与通知回跳期间清态/加载/闪烁与卸载均为 0，点击通知按原 `session_id` 定位最新回复。
- [实拍复核] `tests/workspace/ui/workspace-live-browser.audit.cjs` 与 `tests/workspace/ui/global-search-browser.audit.cjs` 验证双窗口实时增量、缺域保留/空域清除、历史任务编号全局搜索、关键词高亮与返回定位。搜索结果和任务详情在手机与宽屏间切换时各只保留一份，关闭详情后回到原结果。
- [实拍复核] `tests/workspace/ui/sidebar-pattern-b-browser.audit.cjs` 选 `desktop-light/buttons` 或 `phone-dark/draft`、`tests/workspace/ui/sidebar-b2-scenes-browser.audit.cjs` 选 `busy-phone-dark` 与 `SKIFF_QA_CASE=web-light-zh-1440/tasks python3 tests/run.py tests/workspace/ui/empty-center-browser.audit.cjs` 核对深浅宽窄侧栏分组、悬停、空组与空工作台居中布局。
- [实拍复核] `tests/workspace/ui/pai-creation-browser.audit.cjs`、`tests/workspace/ui/soft-avatars-browser.audit.cjs`、`tests/workspace/ui/rail-and-member-panel.audit.js` 与 `tests/workspace/ui/web-member-panel.audit.js` 核对新建表单缺设备、失败与取消、头像静态列表（`list-light`）、拍照与取消保存（`camera-dark`）、失败重试（`retry-light`）、跨页会话状态（`light/profile`）和派派详情热区（`web-1440-light/topics`）。新建表单选 `SKIFF_QA_CASE=retry-390-844-dark-en`，真实完成与回读另见 Host 工作台。
- [自动] `apps/web/src/App.test.tsx` 筛选 `nonmodal Web|preferred sidebar|workspace title bar|narrow drawer`：Web ≥960px 保留手选列表状态，768–959px 打开详情暂收列表、恢复宽度后尊重原偏好，<768px 单页返回；Electron 宽窗并排、手机断点改用抽屉。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs` 跑 `--inspector` 和 `--inspector --touch`，逐图对照中英深浅名片、长名、离线灰阶、模型和连接器；并排无压暗或遮挡，宿主可用时输入文字点亮发送钮、悬停加深，点击聊天不收栏，桌面顶栏或网页分栏上收起，单页左上返回。
- [实拍复核] `tests/workspace/ui/desktop-boot-browser.audit.cjs`、`tests/workspace/ui/desktop-window-audit.cjs`、`tests/workspace/ui/workspace-titlebar.audit.js` 与 `tests/workspace/ui/mobile-touch-browser.audit.cjs` 桌面窗口选 `SKIFF_QA_CASE=default-light-zh` 或 `wide-dark-en`，全量另核托盘重开。核对桌面冷启、拖窗区、顶栏与聊天列对齐、MCP 服务标题在列表上方、输入框静置和聚焦均无投影、聚焦只加深中性边色及窄屏触控扩展入口。
- [实拍复核] `tests/workspace/ui/brand-browser.audit.cjs` 与 `tests/workspace/ui/desktop-app-icon-browser.audit.cjs` 按端选 `chrome-zh-1440`、`chrome-en-390` 或 `electron`。核对浅深主题品牌标、Dock 与 macOS 菜单栏 Template 图标清晰度。
- [自动] `tests/workspace/ui/verify-icon-pack.py` 比对原图交付包，`node --test apps/desktop/test/app-icon.test.cjs` 核验每端实际装入的窗口和托盘图标。
- [自动] `tests/workspace/ui/verify_notifications_browser.py` 验证真实 Chrome 多标签页在屏状态上报与通知到达。
- [自动] `apps/web/src/api/notifications.test.ts` 与 `apps/web/src/api/workspaceSync.test.ts` 验证 SSE 重连补拉、换号清游标与差量原位合入。
- [实拍复核] `tests/workspace/ui/browser-rail-polish.audit.js` 与 `tests/workspace/ui/workspace-titlebar.audit.js` 按入口选 `web-light/chat` 或 `web-light/header`，核对对话、设备、技能和 MCP 常驻列表同宽，不含 60px 图标轨。视口 768–1199px 时列表宽 200px，1200px 起宽 220px，切页、切换 1 项、2 项与多项、开合右栏时保持稳定。任务和定时任务沿用无常驻左栏的正文布局。长标题省略可看全，新增、更多、状态与收放入口可达。列表圆角 16px，无描边、阴影和玻璃。浅色底 #F8F9FB、选中 #EEF0F4，深色底 #101114、选中 #1D2026。派派、话题、设备的选中底铺满整行，圆角 7px，标题稍加粗，不加竖条、边框或阴影，保留悬停和键盘焦点。
- [自动] `tests/workspace/ui/browser-rail-polish.audit.js`、`tests/workspace/ui/layout-hierarchy-browser.audit.cjs`、`tests/workspace/ui/verify_decoupled_layout.cjs`、`tests/workspace/ui/overlay-browser.audit.js`、`tests/workspace/ui/remote-surfaces.audit.js`、`tests/workspace/ui/forms-feedback-browser.audit.cjs`、`tests/workspace/ui/core-audit-browser.audit.cjs`、`tests/workspace/ui/milestone-browser.audit.cjs`、`tests/workspace/ui/stage1-closure.audit.js` 核对浮层边界、表单反馈与核心布局。核心场景选 `catalog-web-390-light-zh`、`decision-web-1440-dark-en` 或 `device-web-1440-light-zh`。布局检查按页面选，例如 `tasks-chrome-1440-900-zh-light`。生产构建用本机同源预览，`stage1-closure.audit.js` 选 `draft-dark-390-844`，首段还可选 `image`、`route`、`account`、`skill`、`node`。执行进度另用 `tests/chat/ui/reply.audit.cjs chrome light 1152 zh device`。浮层可选 `SKIFF_QA_CASE=task-390-844-dark`，首段也可选 `avatar`、`model`、`account`（宽屏）。
- [自动] `SKIFF_QA_TASKS_ONLY=1 node tests/workspace/ui/workspace-live-browser.audit.cjs` 两个隔离窗口同步任务状态，手机任务行随服务端待处理变化，进入我的不清除提醒，失去任务后移除详情和提醒。
- [自动] `npm --prefix apps/web test -- App.test.tsx -t 'mobile navigation|navigation glyphs'` 核对底栏对话、设备、通知、我的四项，任务与定时任务归我的，待你处理随当前账号的任务列表变化，换号后不沿用旧详情或筛选。宽屏按全局搜索、对话、设备、任务、技能、MCP 服务排列，通知在头像上方。
- [实拍复核] `tests/tasks/ui/task-tabs-browser.audit.cjs` 核对手机账户概要下的任务行、无待办与待你处理两态、窄屏大字热区，详情覆盖列表时其下的入口不可聚焦，状态靠右紧邻箭头，逐项打开宽屏入口，通知浮层状态和标题分行显示，缩窄后显示唯一通知页，横竖切换、短窗和键盘焦点下无裁切、重叠或重复入口。
- [自动] `npm --prefix apps/web test -- App.test.tsx -t 'mobile search|localizes notifications'` 核对手机对话首页搜索、新建顺序，搜索聚焦和返回位置、通知独立页与处理后消点，返回保留通知滚动位置，无派派时保留搜索和单个新建入口，聊天隐藏底栏。跨宽度保持当前会话，桌面铃铛在头像上方。
- [自动] `npm --prefix apps/web test -- HostSetup.test.tsx` 验证接入向导工具箱使用 Codex、Claude Code 各自的引擎标，登录与启用操作保持可用。
- [自动] `npm --prefix apps/web test -- ModelPicker.test.tsx` 切换宿主关闭旧草稿，派派详情的对话模型、提示和读屏只显示「模型 · 思考强度 · 速度」，无来源图标和占位，切换后按有效配置重绘，托管摘要与选项不外露 Agent，既有建派只选择宿主，不新增模型写入。

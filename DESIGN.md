# 派派协作产品设计规范 · PaiCo Design System

这份规范适用于 Web、Electron、iOS／iPadOS 和 Android。开发、设计评审和 AI 协作先查这里，按语义复用主题令牌（Design Tokens）。同一语义在各端保持同一视觉层级，尺寸使用平台对应的 CSS px、pt 或 dp。

## 颜色预算 · Color budget

- 约 90% 的可见面积使用黑、白和中性灰。品牌色点睛控制在 10% 以内，界面通过明度、字重和留白组织层级。
- 品牌色用在当前左导航的小图标、开启态开关、有内容的发送圆钮和当前流程的主操作（Primary CTA）。列表和标签的选中底用低饱和冷灰，主文字用中性墨色。可访问性焦点提示沿用组件的焦点语义，输入容器聚焦使用中性细边。
- 派派头像的 24 款定稿使用自带颜色的透明图像。容器在默认和选中状态都用纯中性灰。头像图像保持原比例、铺满圆角方形，容器圆角为边长的 24%。图像资产自带约 6% 透明呼吸边。
- 警告、失败、成功、状态槽分别使用对应语义色，面积限于传达当前状态所需的图标或文字。

## 设计令牌 · Design Tokens

Web 与 Electron 共享 [CSS 主题](apps/web/src/styles.css)。原生入口为 [iOS SwiftUI · LinearStyle](apps/mobile/ios/Skiff/LinearStyle.swift) 和 [Android Compose · LinearTheme](apps/mobile/android/app/src/main/java/com/skiff/mobile/LinearTheme.kt)。组件引用相应平台的语义令牌，遵循系统深浅外观和用户选择。

| 语义（Web 名称） | 浅色 Light | 深色 Dark |
| --- | --- | --- |
| 画布 Canvas · `--bg` | `#ffffff` | `#08090a` |
| 工作台壳层 Shell · `--sidebar` | `#f7f8f9` | `#0f1011` |
| 次级表面 Surface · `--surface` | `#f7f8f9` | `#141517` |
| 浮层表面 Floating · `--floating-bg` | `#ffffff` | `#1b1c1e` |
| 气泡 Message bubble · `--user-bubble` | `#f2f3f6` | `#17181c` |
| 输入表面 Composer · `--composer-bg` | `#ffffff` | `#111215` |
| 主文字 Text · `--text` | `#111318` | `#f7f8f8` |
| 次级文字 Secondary · `--ink-muted` | `#363b45` | `#d0d6e0` |
| 弱化文字 Muted · `--muted` | `#5e6470` | `#8a8f98` |
| 描边 Line · `--line` | `#e4e6eb` | `#23252a` |
| 加深描边 Strong line · `--line-strong` | `#c8cdd6` | `#393c44` |
| 串联竖线 Sidebar guide · `--sidebar-guide` | `#dfe2e8` | `#26282e` |
| 标签分隔 Tab divider · `--session-tab-divider` | `#d8dce3` | `#2a2d34` |
| 默认交互面 Default surface | 透明 | 透明 |
| 悬停 Hover · `--surface-hover-soft`（`--hover`） | `#eef0f3` | `#181a1d` |
| 选中 Selection · `--selection-bg` | `#dfe3ec` | `#242630` |
| 窄导航激活底 Rail active · `--rail-active-bg` | `#e2e5ee` | `#22242d` |
| 窄导航激活图标 Rail active ink · `--rail-active-fg` | `#5e6ad2` | `#a4aaff` |
| 头像底 Avatar · `--pai-avatar-bg` | `#e2e5ea` | `#23252a` |
| 头像选中底 Avatar selected · `--pai-avatar-selected-bg` | `#dce0e6` | `#2c2e34` |
| 发送按钮 Send · `--composer-send-bg` | `#5e6ad2` | `#636fe0` |
| 发送悬停 Send hover · `--composer-send-hover` | `#515dc4` | `#717cf0` |
| 发送图标 Send icon · `--composer-send-fg` | `#ffffff` | `#ffffff` |
| 发送禁用底 / 图标 Send disabled | `#e6e8ec` / `#9aa0aa` | `#23252a` / `#62666d` |
| 错误 Error · `--danger` | `#b84043` | `#ec8589` |
| 成功 Success · `--success` | `#25833d` | `#47ba69` |
| 警告 Warning · `--amber` | `#916326` | `#d5af76` |
| 运行 Running · `--status-running` | `#c46b1e` | `#e8a25c` |
| 待处理 Needs you · `--status-attention` | `#d44750` | `#ec777c` |
| 完成未读 Completed unread · `--status-complete` | `#268b49` | `#52bf78` |
| 完成已读 Completed read · `--status-complete-read` | `#717782` | `#8a8f98` |

| 桌面字阶与形状 · Desktop type and shape | 尺度 |
| --- | --- |
| 对话栏标题 Chats heading | 15 / 700 |
| 派派名 Pai name | 14 / 500，展开与选中 600 |
| 子会话 Sidebar conversation | 13 / 400，未读与选中 500 |
| 顶部会话标签 Session tab | 12 / 400，未读 500，选中 550 |
| 聊天正文 Transcript | 14，保留舒适行距 |
| 辅助时间和状态 Caption | 11–12 / 400–500 |
| 圆角 Radius | 6（紧凑控件）、7（桌面标签）、8（列表与按钮）、12（卡片）、14–16（容器）。胶囊取短边的一半 |

界面字体优先使用清晰的系统无衬线。中英文的基线、字重和数字表现一起校对。触控端为实际可点区域预留至少 44 pt / dp / CSS px。

## UI 工艺 · Visual craft

### 嵌套圆角 · Optical nested corners

外圆角为 $R$，沿该角相邻两边量取从外轮廓到内轮廓的有效内缩 $d$，组件基础圆角为 $B$。内描边计入 $d$ 一次。使用以下四段规则，结果封顶为内层短边的一半，最小为零。

| 内缩 | 内圆角 $r$ |
| --- | --- |
| $d \le 0.5R$ | $r = R - d$ |
| $0.5R < d \le 1.25R$ | $r = 0.5R$ |
| $1.25R < d < 2R$ | $r = (1-t)0.5R + tB$，其中 $t = (d - 1.25R) / (0.75R)$ |
| $d \ge 2R$ | $r = B$ |

胶囊以短边半径为优先约束。四角不等距时按各角相邻边分别计算，保留各方向相切的轮廓。圆角与描边一起检查，避免内角因重复计入描边而失去同心感。

### 层级阴影 · Elevation

| 层级 | 浅色配置 | 深色配置 |
| --- | --- | --- |
| 静置卡片外壳、输入面 · Resting | `0 1px 2px rgba(15,23,42,.03), 0 4px 12px -4px rgba(15,23,42,.05)` | `inset 0 1px 0 rgba(255,255,255,.035), 0 4px 16px -4px rgba(0,0,0,.42)` |
| 浮层菜单 · Popover | 极细轮廓 `rgba(15,23,42,.06)`，近影 `0 4px 12px -2px rgba(15,23,42,.08)`，远影 `0 18px 40px -8px rgba(15,23,42,.14)` | 极细轮廓 `rgba(255,255,255,.09)`，内侧高光 `rgba(255,255,255,.05)`，近影 `0 8px 20px -4px rgba(0,0,0,.5)`，远影 `0 24px 48px -10px rgba(0,0,0,.65)` |
| 模态弹窗 · Dialog | 浮层轮廓与双层阴影，加 `rgba(17,19,24,.32)` 幕布 | 浮层轮廓与双层阴影，加 `rgba(0,0,0,.5)` 幕布 |
| 已启用的发送按钮 · Send | `0 1px 4px rgba(94,106,210,.28)` | `0 2px 6px rgba(99,111,224,.34)` |

原生阴影用平台图层近似光学高度和软边。默认、悬停和选中的工作台导航项、标签及会话行均贴在当前表面，外描边和阴影为零。

### 胶囊对齐 · Pill alignment

图标与文字共用垂直中轴，图标侧的水平内边距贴合半圆弧适当收紧，纯文字侧略加水平内边距补偿视觉重心。保持文字基线稳定，省略号前留出安全距离，实际触控区域按平台下限独立计算。

## 核心工作台 · Workspace

- **桌面顶栏（Title bar）**。Web、macOS Electron 和 Windows Electron 统一 42px。所有可见控件的垂直中轴固定在 y=21px，macOS 12px 交通灯定位 y=15px。会话标签高 28px，上下各 7px，圆角 7px。关闭钮 20×20px，顶栏操作钮 28×28px。两条相邻默认标签共用一条细竖线，选中或悬停时两侧线隐去。悬停中性淡灰并淡入关闭钮，选中使用冷灰且悬停保持同色。可拖空白使用 `drag`，按钮、标签、输入和弹层入口使用 `no-drag`。窄窗仅在可滚动边缘渐隐。桌面非对话页面沿用同一顶栏高度，折叠和切页保持控件位置与倒 L 外框内圆角连续。
- **左侧消息栏（Conversation sidebar）**。B2 用实体派派头像单行和 1px 中轴竖线串联子会话。宽度达到 768px 时，Web 和 Electron 共用 32px 头像、14px 派派名、最小行高 42px 的派派行、13px 子会话标题和最小行高 32px 的子会话行，子会话上下各留 6px。待处理红点和完成未读绿点为 7px，运行中转圈为 12px。三种状态只标记对应子会话，完成已读留空。字号与头像按视口宽度确定。鼠标和触屏并用时沿用桌面布局，宽屏纯触控设备仅将点击区域扩至至少 44px，保持 42px 顶栏和 28px 标签外观。手机网页保留 36px 头像、15px 派派名、48px 派派行、13px 子会话标题与 44px 子会话行。当前会话、顶栏标签和同级主从列表用同一选中语义，激活导航图标保留自己的轻色底。
- **草稿提示与预览（Draft preview）**。顶栏、会话标签、移动端导航副标题和左侧派派主行均不显示“草稿 / Draft”，避免与实时状态和输入内容重复。仅当去除首尾空白后仍有文字时，在会话列表和会话记录的预览行首显示内联前缀 `[草稿]` / `[Draft]`，包括尚未发送首条消息的新会话。前缀无底色、无描边，使用 `--draft-prefix`（浅色 `#c44249`、深色 `#ea7e83`），字重 550（Medium–Semibold）。空一格后接 `--muted` 正文，字重 400，单行超长用省略号截断。纯空白或仅有附件时不显示，清空文字或发送成功后立即恢复常规预览。
- **底部对话框（Composer）**。静置使用 1px `--line` 和中性微影，键盘或鼠标聚焦只将细边切换到 `--line-strong`，沿用静置的中性微影。可发送时显示 30px 品牌圆钮和白箭头，空输入用中性灰。停止生成沿用独立的中性语义。桌面和宽屏网页正文保持 14px，手机网页正文保持 15px。
- **首登引导（First-run guidance）**。用 44px 居中品牌锚点组织首屏。分体磁贴独立可点，描述各自可完成的动作。底栏居中且宽度上限 420px，空间留给当前主操作和必要反馈。进度随实际操作反馈。

## 交互与反馈 · User experience

- **Toast**。普通与成功默认 3.3 秒，错误默认 4.8 秒。悬停或键盘聚焦暂停计时，用户可手动关闭。相同来源与内容去重，最多同时堆叠 3 条。普通与成功使用 `role="status"`，错误使用 `role="alert"` 或平台等效播报。保存失败等全局操作结果从统一 Toast 入口呈现，页面内容保持稳定。
  - **固定位置**。Web 桌面端（含 Electron）、Web 移动端、iOS 和 Android 的 Toast 均在顶部导航栏下方水平居中。原生端从屏幕顶边算起，依次留出顶部安全区、导航栏高度和 12 pt（iOS）或 12 dp（Android）的间距。对话页、信息页和列表页共用同一位置。弹层开合或软键盘展开、收起时，Toast 始终浮在遮罩和对话框上方，不挤压页面布局。同一设备、同一视口下，以提示框上沿为准，切换场景时垂直偏差为 0 px。
- **原地反馈（Inline feedback）**。字段校验放在对应字段，整页加载失败在原内容区给重试入口，登录和授权反馈留在登录流程。高危操作的后果与二次确认口令集中在确认弹窗。
- **文案与可访问性（Copy and accessibility）**。简体中文与英文同等完整。用用户认识的对象、动作和结果命名，路径、地址和内部状态在用户明确需要查看时通过对应详情入口呈现。图标、颜色和位置能表达的信息由可访问名称补齐。键盘操作状态有明确提示。
- **异步闭环（Async feedback）**。提交期间展示实际进度。成功给简短反馈，失败说明影响并在可恢复时提供重试。跨端需要处理的持久事项进入通知或对应入口。
- **交付验收（Acceptance）**。覆盖深浅主题、桌面与触屏断点、键盘焦点和折叠场景。用真实 Chrome、Electron 和适用的原生设备实拍，检查颜色、边界、点击热区和文案。

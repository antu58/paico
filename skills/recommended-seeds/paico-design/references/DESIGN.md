# 视觉基础 · Foundations

同一视觉语义通过主题令牌（Design Tokens，即按用途命名的样式值）切换深浅主题。Web 与 Electron 共用 CSS 主题，SwiftUI 与 Compose 按语义映射，跟随系统外观和用户选择。尺寸分别用 CSS px、pt、dp，文字在 Android 使用 sp。

## 配色和层级

约 90% 的可见面积使用黑、白和中性灰。品牌紫蓝面积控制在 10% 以内，用于窄栏当前图标、开启态开关、可发送按钮和当前主操作。默认主文字用中性墨色，列表与分段选中用低饱和冷灰。警告、失败、成功和运行色只占传达状态所需的面积。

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
| 派派眉标 · `--pai-heading` | `#5E6575` | `#969DAC` |
| 标签分隔 Tab divider · `--session-tab-divider` | `#d8dce3` | `#2a2d34` |
| 默认交互面 Default surface | 透明 | 透明 |
| 悬停 Hover · `--surface-hover-soft`（`--hover`） | `#eef0f3` | `#181a1d` |
| 选中 Selection · `--selection-bg` | `#dfe3ec` | `#242630` |
| 窄导航激活底 Rail active · `--rail-active-bg` | `#e2e5ee` | `#22242d` |
| 窄导航激活图标 Rail active ink · `--rail-active-fg` | `#5e6ad2` | `#a4aaff` |
| 头像兜底 Avatar · `--pai-avatar-bg` | `#e2e5ea` | `#23252a` |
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

## 工作画布与分组画布

- **工作画布**用 `--bg`。对话、任务列表、项目列表和搜索让行与内容直接贴在画布上，靠留白、整行悬停和选中底块区分。项目概览以平铺摘要组织。
- **分组画布**用于我的、账号中心、设置表单和设备、派派等分组详情。浅色冷灰底配白卡，深色深黑底配暗灰卡。分组卡默认圆角 16，靠明度差分层，组内使用内缩分隔线。设备详情、工作台和派派引擎有专用表面时沿用相应语义令牌。

| 个人分组语义 | 浅色 | 深色 |
| --- | --- | --- |
| 分组画布 | `#F3F4F7` | `#0D0F13` |
| 无边框浮卡 | `#FFFFFF` | `#181B22` |
| 行分隔线 | `rgba(15,23,42,.065)` | `rgba(255,255,255,.065)` |
| 容量槽和相机角标底 | `#ECEDF2` | `#232731` |
| 已验证圆点 / 设备待命点 | `#16A34A` | `#4ADE80` |
| 注销账号 | `#C84B4B` | `#E06C6C` |

## 一层边界只用一种手段

- 在卡片、列表项、弹窗、Sheet 和抽屉中，外框有线，内件去线。背景间的明度差也算边界。次级操作使用无描边微灰底或透明操作，编号用等宽小字与微灰底，状态用语义柔底或圆点加文字，分组靠留白或单向细线。分段选中复用 `--selection-bg`，轮廓和阴影为零。
- 外发光、内阴影和细环都算轮廓。需要单独成卡时，采用一层闭合轮廓，外层分组靠留白识别。
- 文本、搜索、密码、多行字段与选择器保留一层中性功能边界。焦点用 `--line-strong`，保留键盘可见焦点与高对比模式。复选框、系统开关、原生玻璃、数据网格、文件预览和头像选择标记沿用自己的功能语义。

## 字阶和形状

- 优先用系统无衬线。桌面对话栏标题 15 / 700，派派眉标 12.5 / 400，会话行 13 / 400（未读与选中 500），会话标签 12 / 400（未读 500，选中 550），对话正文 14，时间与辅助状态 11–12。编号和时间使用等宽数字。检查中文与英文的基线、字重与换行。
- 紧凑控件圆角 6，桌面标签 7，列表与常规按钮 8，普通卡片 12，分组容器 14–16。胶囊取短边的一半。对话状态区使用[工作台专用尺度](workspace-patterns.md)。
- 触屏热区至少为 Web 44×44 CSS px、iOS / iPadOS 44×44 pt、Android 48×48 dp。图标可以更小，相邻热区各自独立。

## 派派头像底色

同一只派派在会话、消息、项目、资料和选择器中使用同一对专属底色。原色透明图像等比铺满 24% 圆角方形，保留素材自身约 6% 透明留边，选中仍保留专属底色。选择状态用外缘标记或勾标，原生勾标用画布色隔开，外移 4 pt / dp。艾拉专属款仅用于艾拉，另外 24 款通用。

| 头像 ID | 浅色 | 深色 |
| --- | --- | --- |
| `ella` | `#E6E8FC` | `#25273D` |
| `cloudlet` | `#D4E4F7` | `#1E2B3B` |
| `scallop` | `#FBE8E0` | `#332422` |
| `shroom` | `#F9E4DF` | `#332322` |
| `crescent` | `#F6EED5` | `#302B1E` |
| `bellflower` | `#DFF3E9` | `#1E2E28` |
| `snowpuff` | `#D7E7F8` | `#1E2B3A` |
| `flutter` | `#ECE5FB` | `#2A233A` |
| `cactus` | `#DFF2E8` | `#1E2E27` |
| `visual-orange` | `#FBE6DE` | `#332420` |
| `narwhal` | `#E1E9FC` | `#21283D` |
| `dino` | `#E2F3E6` | `#1F2E24` |
| `axolotl` | `#FBE4EC` | `#34222A` |
| `starling` | `#F7EED3` | `#312B1E` |
| `sproutling` | `#DEF2E7` | `#1D2D25` |
| `ember` | `#FBE5DC` | `#34231F` |
| `wisp` | `#E5E3F9` | `#26253A` |
| `seraph` | `#DCE8F7` | `#1F2A3A` |
| `cat` | `#E5E7FC` | `#24263D` |
| `jellyfish` | `#FBE5E9` | `#342228` |
| `rabbit` | `#F5E2E8` | `#322329` |
| `octopus` | `#EAE4FB` | `#28233C` |
| `lion` | `#F9EED9` | `#322A1E` |
| `hamster` | `#F6EBDD` | `#302820` |
| `panda` | `#DFEBE3` | `#212D26` |
| 未知 `--pai-avatar-bg` | `#E2E5EA` | `#23252A` |

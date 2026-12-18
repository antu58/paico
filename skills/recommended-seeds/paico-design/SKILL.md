---
name: paico-design
description: >-
  Design, build, polish, or review AI collaboration interfaces for PaiCo and similar minimal cool-gray desktop and mobile workspaces on Web, Electron, iOS, iPadOS, and Android. Use for light and dark design tokens, native navigation, chat and async decisions, task and project lists, device and account pages, and visual QA.
  用于派派协作（PaiCo）及同类极简冷灰 AI 协作工作台的设计、实现、打磨与视觉评审，覆盖 Web、Electron、iOS、iPadOS、Android 的桌面、平板和手机界面，以及深浅主题、原生导航、会话、任务与项目、设备和账号。
license: MIT
metadata:
  version: "2.0.0"
  display_name: "派派协作设计规范"
  publisher: antu58
---

# 派派协作设计规范 · PaiCo Design System

在 PaiCo 项目中，以项目根目录的 `DESIGN.md` 为准，查现有主题令牌和组件后再设计或改动。其他项目可在用户指定的范围内采用这套规范。

## 设计决策

1. **以明度、字重和留白组织层级。** 约 90% 的可见面积用黑、白和极微冷灰，品牌紫蓝不超过 10%，留给当前窄栏图标、开启态开关、有内容的发送键和当前主操作。Web 与 Electron 共享语义令牌，原生端按同一语义映射浅深主题。输入聚焦只加深中性细边，彩色外环为零，键盘焦点清晰可见。
2. **一层边界只用一种手段，外框有线，内件去线。** 禁止套娃边框（Box-in-a-box / Nested Borders）。有轮廓的容器内，次级按钮、标签、胶囊、状态徽章和分段控件用无描边柔底、文字加圆点或透明操作。编辑输入保留一层功能性中性细边。
3. **按任务选画布。** 对话、任务、项目列表和搜索用平铺画布。我的、账号中心、设备和派派详情、分组设置用冷灰底 × 白色无硬边浮卡，深色用深黑底 × 暗灰浮卡，组内用内缩线。项目概览可用平铺的无边框摘要卡，任务明细留在详情。
4. **外壳原生，主体品牌。** iOS / iPadOS 用 `NavigationStack`、`.toolbar`、`Menu` 和系统 Sheet，交给 iOS 26 处理液态玻璃。Android 用 Material 3 的 `TopAppBar`、`DropdownMenu` 和 `ModalBottomSheet`。Web / Electron 保持窗口控件避让、顶栏同轴和栏目标题对齐。
5. **异步时也能继续工作。** 会话分组常展，草稿仅在会话预览行提示。对话底部按 10 / 7 / 12 的圆角组织原地展开明细、状态标签和持续可编辑的输入框。排队放在思考面板，决策在原卡提交并回显，任务动态与原会话可双向跳转。设备页展示真实绑定设备，个人云空间和派派引擎在「我的」中各有明确入口。

## 按场景读取

- 浅深语义令牌、字阶、两种画布、套娃边框判定和 派派头像的透明与圆底用法。[视觉基础](references/DESIGN.md)
- Web / Electron 顶栏、iOS / iPadOS 与 Android 原生控件、宽窄屏导航、表单与可访问性。[跨端规范](references/cross-platform-craft.md)
- 会话、引导与排队、决策卡、任务与项目、设备、我的与账号中心。[工作台模式](references/workspace-patterns.md)
- 固定顶部 Toast、嵌套圆角、阴影档位和胶囊的光学对齐。[视觉微工艺](references/visual-craft.md)

## 实现与评审

1. 对照现有界面，确定画布、主操作、业务状态及其归属。复用主题令牌和组件，保留中英双语和原生交互语义。
2. 用真实内容走正常、空态、加载、失败与恢复。涉及异步时，确认用户能看到进度、继续操作、恢复失败，并回到原会话或任务。
3. 在实际运行的 Chrome、Electron 和适用的原生端检查浅深主题、宽窄屏、中文与英文、键盘焦点和触控热区。评审时指出页面或组件、触发条件、所用规则及可复验的结果，标明已验证的端和状态。

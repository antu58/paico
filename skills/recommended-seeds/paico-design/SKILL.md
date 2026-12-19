---
name: paico-design
description: >-
  PaiCo设计风格适用于派派协作及同类 AI 工作台的界面设计、实现和评审。按场景检查深浅主题、原生导航、会话与任务、设备、派派引擎、模型选择和 MCP 服务。
  Use to design, build or review minimal cool-gray AI collaboration interfaces on Web, Electron, iOS, iPadOS and Android, including streaming chat, async decisions, device and account settings.
license: MIT
metadata:
  version: "2.1.0"
  display_name: "PaiCo设计风格"
  publisher: antu58
---

# PaiCo设计风格

在 PaiCo 项目中，先读项目根目录的 `DESIGN.md` 和相关场景说明，以项目当前约定为准。查现有主题令牌（按用途命名的样式值）和组件，按下面的场景取用。其他项目只采用用户指定的部分。

## 先做四个判断

1. **用户在连续浏览，还是分组设置？** 会话、任务和搜索直接铺在工作画布上。账号和偏好用极微冷灰底配无硬边浮卡，深色用深黑底配暗灰卡。
2. **现在最该看见什么？** 先拉开文字明度、字重和间距。约九成面积留给中性色，品牌紫蓝只点亮当前主操作、可发送按钮、开启的开关和当前导航图标。外层已有边界，内部操作用柔底或透明文字。输入框聚焦只加深中性细边。
3. **操作归谁，结果回到哪里？** 返回、菜单和确认用平台原生控件。异步状态跟随发起对象，回复期间仍能编辑和引导。查看任务进度时可回到原消息，决策在原卡提交并回显。
4. **切换状态时用户会丢掉什么？** 展开排队明细要保住阅读位置，切账号要隔离草稿，刷新失败要区分上次结果和当前可提交的值。

## 按场景查阅

- [视觉基础](references/DESIGN.md)　浅深令牌、两种画布、字阶、头像与边界。
- [视觉细节](references/visual-craft.md)　嵌套圆角、胶囊、分层阴影和顶部 Toast。
- [跨端交互](references/cross-platform-craft.md)　窗口与原生外壳、导航、热区、表单和反馈。
- [工作台](references/workspace-patterns.md)　会话、草稿、输入、异步协作、任务动态、项目、设备与个人菜单。
- [添加账号与授权](references/workspace-patterns.md#派派引擎与账号授权)、[默认模型](references/workspace-patterns.md#派派引擎模型选择器)、[自定义 API](references/workspace-patterns.md#自定义-openai-兼容-api) 和 [MCP 服务](references/workspace-patterns.md#mcp-服务)。

## 实现与评审

用真实内容走通首次进入、空态、加载、成功、失败和重试，再试一次中途切页或换账号。检查浅深主题、中英文长文案、大字号、宽窄屏、键盘与触控。用实际运行的浏览器、Electron 或适用原生端复验，说明页面、触发动作、预期与实测差异，并标明未覆盖的端和状态。

## 仅用于宣传页

围绕用户能完成的一件事，用短句配真实界面特写展示过程和结果，保留一个清晰的下载入口。

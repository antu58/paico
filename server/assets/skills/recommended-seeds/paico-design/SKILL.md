---
name: paico-design
description: >-
  PaiCo设计风格适用于派派协作及同类 AI 工作台的界面设计、实现和评审。覆盖深浅主题、跨端导航、对话与话题、独立任务、设备换机、模型选择、MCP 服务和运营管理。
  Use to design, build or review minimal cool-gray AI collaboration interfaces on Web, Electron, iOS, iPadOS and Android, including streaming chat, async decisions, device and account settings.
license: MIT
metadata:
  version: "2.3.0"
  display_name: "PaiCo设计风格"
  publisher: antu58
---

# PaiCo设计风格

先确认平台、可用宽度和用户正在做的事。查现有主题令牌（按用途命名的样式值）和组件，按场景选用下列规则。在其他产品中只采用用户指定的部分。

## 方案与定稿

交付用 Markdown 正文。`resources.files` 引用现有文件，`resources.artifact` 保存或修改小作品。文件和网页用返回的链接，图片直接嵌入，图注写清差别。授权的自包含 HTML 可在全屏预览中使用本地脚本。修改同一方案时沿用消息和版本。主人明确定稿前，只在对话中打磨，不启动设备任务或改业务代码。定稿后再派工逐端实现和验证。

## 先定层级

- 对话、任务和搜索直接铺在工作画布上。账号和偏好用冷灰底配白卡，深色用深黑底配暗灰卡。
- 靠字重、明度和间距分主次。外层已有边界，内部操作用柔底或透明文字。输入聚焦只加深中性细边。
- 返回、菜单和确认用平台原生控件。异步状态跟随发起对象，任务可回到原消息，决策在原卡提交并回显。

## 按场景查阅

- [视觉基础](references/DESIGN.md)与[视觉细节](references/visual-craft.md)涵盖配色、头像、边界、圆角、阴影和顶部提示。
- [跨端导航](references/cross-platform-craft.md#导航与布局)区分手机四栏、大屏侧栏与折叠切换。同篇查窗口、原生控件和表单。
- [主会话与话题](references/workspace-patterns.md#主会话与话题)、[输入与排队](references/workspace-patterns.md#对话底部与异步活动)、[消息反馈](references/workspace-patterns.md#消息反馈)和[任务动态](references/workspace-patterns.md#任务与动态)。
- [设备与个人设置](references/workspace-patterns.md#设备与个人设置)、[登录换机](references/workspace-patterns.md#登录换机)、[添加来源](references/workspace-patterns.md#添加来源)、[模型选择与继承](references/workspace-patterns.md#模型选择与继承)、[MCP 服务](references/workspace-patterns.md#mcp-服务)和[运营管理](references/workspace-patterns.md#运营管理)。

## 实现与评审

用真实内容走通首次进入、空态、加载、成功、失败和重试，再试一次中途切页或换账号。检查浅深主题、中英文长文案、大字号、宽窄屏、键盘与触控。用实际运行的浏览器、Electron 或适用原生端复验，说明页面、触发动作、预期与实测差异，并标明未覆盖的端和状态。

## 仅用于宣传页

围绕用户能完成的一件事，用短句配真实界面特写展示过程和结果，保留一个清晰的下载入口。

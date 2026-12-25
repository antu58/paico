# 模型提供商与第三方工具图标

ChatGPT 结形标、Google 彩色 G 和 GitHub 猫标的矢量路径取自事项 663 随附并获确认的交互稿 `engine-663-final-46a8.html` 中的 `svg.mark`。Web 与 Electron 共用组件，Apple 和 Android 使用相同路径的本地资源。GitHub 工具保留随前景色适配的单色标，Google 保留原色。

Android 的时钟、提示和链接图标也取自该交互稿，API Key 钥匙图标取自同一事项的详情页定稿 `engine-defaults-663-c42d.html`。Web 和 Apple 使用已有的 Lucide 和 SF Symbols 图标。

这些标识仅用于识别所连接的第三方服务。原稿未附单独的开源许可或商标授权，项目 MIT 许可不授予第三方商标权。各标识归相应权利人所有，使用须遵守各自的品牌规范。应用不依赖在线图片服务。

## 智能体和模型

渠道和已选摘要在实体机上只使用智能体标志。托管渠道无前置标志。模型列表按来源和模型 ID 匹配，不按渠道显示名推断。

除上述原稿外，图标来自 [LobeHub Icons](https://github.com/lobehub/lobe-icons) 的 [@lobehub/icons-static-svg 1.107.0](https://www.npmjs.com/package/@lobehub/icons-static-svg/v/1.107.0) 中的 `icons/` 目录。

| 用途 | 源文件或处理方式 |
| --- | --- |
| Codex、Claude Code、Gemini CLI、Agy | `codex-color`、`claudecode-color`、`geminicli-color`、`antigravity-color` SVG |
| Kimi、Qwen、Claude、Gemini、DeepSeek、MiniMax | 同名小写 `-color.svg`，保留渐变和分色。Kimi 黑字蓝点配白底 |
| Pi、OpenCode、Cursor、GitHub Copilot、Grok | `pi`、`opencode`、`cursor`、`githubcopilot`、`grok` 单色 SVG，保留原标轮廓，使用下列 PaiCo 彩色底板 |
| GPT、OpenAI | 原稿结形标反白配 ChatGPT 经典绿底 `#10A37F`，参考 [ChatGPT 配色记录](https://prefetch.io/brands/chatgpt) |

Web 和 Electron 加载本地 SVG。Apple 与 Android 从同一图稿栅格化为 96 × 96 透明 PNG，保留渐变和蒙版，按原色绘制。无可靠标志时不借用相近品牌。

## 单色标志的底板

上述版本没有这五项对应的彩色 SVG。白色图形沿用原稿，圆角底板属于 PaiCo 界面配色，不代表官方彩色商标。小尺寸下，白标与底色对比度均超过 4.5∶1，底色与深色浮层 `#1B1C1E` 均超过 3∶1。

| 标志 | 底色 | 选色依据 |
| --- | --- | --- |
| Pi | `#6556CF` | 对齐已确认的紫色渠道标底色，保留 Pi 原稿的像素轮廓 |
| Cursor | `#B45C16` | 沿用工作台暖橙色系，从 `#C46B1E` 加深以确保白色立方体边线清晰 |
| OpenCode | `#297B83` | 取终端青色 `--terminal-cyan`，采用[品牌指南](https://opencode.ai/brand)所示单色轮廓配纯色背景的方式 |
| GitHub Copilot | `#08872B` | 取 [GitHub 色板](https://brand.github.com/foundations/color) 的 Green 5，区别于独立的 GitHub 工具标 |
| Grok | `#226BB1` | 延伸终端冷色系，色相从青色移至 209°，与 Pi 紫色及 OpenCode 青色分开 |

[LobeHub 许可](https://github.com/lobehub/lobe-icons/blob/master/LICENSE)

```text
MIT License

Copyright (c) 2023 LobeHub

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

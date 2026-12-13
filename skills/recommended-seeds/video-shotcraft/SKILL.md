---
name: video-shotcraft
description: 用真实页面、Remotion、镜头卡和 Ink Press 模板制作电影感产品宣传片或单镜头；也可为已有视频选音、换音、对齐音效与配乐节拍。
license: Apache-2.0
metadata:
  display_name: "产品宣传视频制作（Video Shotcraft）"
  publisher: Vincentwei1021
  repository: "https://github.com/Vincentwei1021/video-shotcraft"
  upstream_revision: "904cc60a5948149c203b9368ac9e162433e880f4"
---

# Video Shotcraft：产品宣传视频制作

> 原作：[Vincentwei1021/video-shotcraft](https://github.com/Vincentwei1021/video-shotcraft)，Copyright 2026 Wei Yihao。本文件由派派协作改编为纯文本推荐包；[Apache-2.0 许可证全文](references/LICENSE-APACHE-2.0.txt)随技能分发。

## 环境准备

推荐包只包含工作流和核心参考文档。需要完整镜头卡、画廊索引、Ink Press、demo 或音效脚本时，优先复用执行机器上已有的完整上游副本；若没有，可在独立的制作工作目录中按需浅克隆，不改业务项目：

```bash
git clone --depth 1 https://github.com/Vincentwei1021/video-shotcraft.git
```

以下称该副本为「上游根目录」。从其中读取 `gallery/`（含 `api/library.json`）、`demos/`、`template/`、`references/shots/`、`references/sequences/` 和 `assets/scripts/sfx-source.py`。参考文档中涉及这些目录（以及 `workbench/`）的路径均从上游根目录解析。上游的[在线画廊](https://vincentwei1021.github.io/video-shotcraft/library.html)可直接挑选镜头与变体；本地索引与动态样片不是一回事，无需为浏览在线画廊下载全量素材。

按任务准备 Node.js/Remotion、浏览器和 ffmpeg/ffprobe；音效脚本用 Python 3.9+。下载和运行上游工具前核对来源、依赖与许可，只在制作目录操作。网络不可用时先复用本地副本；没有所需文件就说明限制，不把手写效果冒充指定模板或镜头卡。仅讨论工作流或分镜时，无需克隆。

## 先识别任务范围

- **已有视频的音效**：直接读[声音设计](references/sound-design.md)和[音效选材](references/sfx-sourcing.md)。只要候选就用 `sfx-source.py search` 给素材页、试听入口和许可，不下载、不改画面、不渲染；用户指定音源则沿用，必要时用 `analyze` 测量。只调 BGM 走配乐流程，明确静音就不搜索音效。
- **单镜头或指定镜头卡**：从 `gallery/api/library.json` 解析卡名与变体 `style-key`，读选中镜头卡全文，再按卡片的「参考实现」读取准确 demo 源码；用目标素材适配，保留动作语法、关键时值和已知坑参数。整片中指定镜头并不等于选定共创；模式未定时只在自主和共同创作间选择。
- **新制作完整宣传片**：选择下面三种模式之一。

## 三种整片创作模式

1. **直接使用 Ink Press 模板**：用户指定 Ink Press 即视为已选择。先完整读上游的 `template/TEMPLATE.md`，保持镜头结构和节奏，替换截图、文案、样式与品牌；用新产品的素材和许可重新对齐声音。
2. **自主自由创作**：读[制作流水线](references/pipeline.md)。根据项目证据自主决定并记录产品重点、视觉方向、镜头、分镜、素材和音频，连续做到成片；只有缺少无法安全推断的必要输入时才询问。
3. **共同创作**：读[共创引导](references/guided-free-creation.md)。由用户依次确认产品简报、需求到执行决策、视觉方向、镜头映射与完整分镜；只在分镜放行后采集最终素材，不重复已经完成的步骤。

用户没有指定模式时，先做一次最小只读产品检查，了解产品、页面、可展示状态及数据风险。不改业务代码，不采集最终素材。然后介绍可用模式、说明推荐及取舍，请用户选择，并提供在线画廊供挑镜头。没有可检查的项目或素材时，先简述模式再询问。未确认模式前不开始制作；用户明确授权全权决定时按自主模式执行。

## 六阶段流水线

[制作流水线](references/pipeline.md)保留上游 0–7 的细分步骤；落地时按六阶段推进。用模板时以模板说明为主，并遵循数据、音频和验收要求。

| 阶段 | 产出与判定 |
| --- | --- |
| 1. 产品理解与视觉方向（0–1） | 写产品简报、需求到执行决策表、品牌与动效 tokens、styleframe；确认要展示的页面状态与脱敏口径。若用户指定强节奏 BGM，先验收节拍网格再分镜。 |
| 2. 镜头映射与分镜（2–3） | 功能映射到镜头卡与准确变体；按画面、时值、文案、素材、转场、SFX 和停留时间写完整分镜。共同创作以确认分镜作为制作放行。 |
| 3. 最终素材采集（4） | 从授权的本地或演示环境截取真实页面；产出 2× 纹理、元素切片与 `layout.json`，在采集前冻结演示数据。 |
| 4. 逐镜头实现（5） | 将已选 demo 的调校参数迁移到 Remotion；逐镜头用 `npx remotion still` 抽静帧自检，每轮改动后重渲全片并用 ffmpeg 抽帧回看。 |
| 5. 声音设计（6） | 锁定画面后按真实动作选材。按帧对齐 SFX，测量音源峰值滞后与渲染音轨偏移；时间线调整后重钉。保留来源、许可和署名。 |
| 6. 独立终检与交付（7） | 逐项验证产品、分镜、镜头、画面、数据与音频；修正后终渲，配了 BGM 的片子用同一时间线输出带 BGM 和去 BGM（保留 SFX）两版。 |

## 核心理念与 QA

- **真实与安全**：复刻产品界面须用真实截图；只在抽象开场或独立展示等非复刻场景手制 UI。采集前替换客户、个人、内部、实时及凭据信息；公开演示数据只在确认后使用。最终帧也复核数据安全。
- **视觉从产品出发**：提取字体、字号、版式、色板和材质；模板与镜头卡只借结构、运动和节奏，按产品重新蒙皮。用运镜、光影、节奏与声音服务主角，不让装饰特效压过信息。
- **每个镜头有一个重点**：删除重复镜头或标语；品牌字标落定停留至少 1 秒，批量动效收尾留 0.5 秒，开场主体动作给足约 3 秒。用成片验证小屏文字可读性。
- **声音跟随动作和节拍**：Freesound 优先 CC0；允许署名时可用 CC BY，下载前复核许可。强节奏 BGM 按[节拍同步规范](references/music-beat-sync.md)拟合 BPM、相位和瞬态，时间线以 `beatF(n)` 表达。渲后回测切点误差不超过 3 帧；整画面级节拍冲击不超过 3 处。
- **确定性与终检证据**：逐帧渲染不依赖 `Date.now()` 或未固定种子的 `Math.random()`。对照[审美准则](references/aesthetic-rules.md)与[终检清单](references/final-review.md)，提供成片、每镜入场/峰值/落定关键帧、产品简报、视觉方向、分镜、镜头卡及对应 demo，由独立上下文复核并逐项记录帧号。环境不支持独立审查时，先完成自检，说明该项未执行，不把首检交给用户。

### 交付收尾

提供成片、简洁的 QA 报告和音频来源/署名清单；需要可视化调整或剪映导出时，分别读取上游 `references/workbench.md` 或 `references/jianying-export.md`。发布、上传或投递作品需用户明确授权；实际发布前检查 Remotion 与第三方音视频素材各自的使用许可。

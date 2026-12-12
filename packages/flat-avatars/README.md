# 派派协作（PaiCo）扁平派派头像

本目录保存 24 款普通扁平派派（`01-cloudlet`～`24-panda`）及艾拉专属紫色云耳（`00-ella`）的无损权威资产。普通头像顺序不变，`exclusiveAvatar` 单列艾拉专属头像，规范 ID 为 `mascot:ella`。 与 PaiCo M3 四形抱团收心应用图标和单云耳标保持同一扁平视觉风格。

## 1. 目录结构
- `svg/`（25 份）：**主用透明扁平矢量 SVG**（自带约 6% 均匀透明呼吸边，可直接 100% 铺满容器）
- `png-256/`（25 份）：**主用透明扁平 PNG 256×256**（推荐列表、侧栏、消息流、Android/iOS/Web 光栅槽）
- `png-512/`（25 份）：**主用透明扁平高清 PNG 512×512**
- `opaque-curated-svg/` & `opaque-curated-png-512/`（各 25 份）：**保留归档的「专属意境底」纯不透明方图套**（RGB 无 Alpha，可用于详情资料卡/展示页等需要丰富背景的场景）
- `manifest.json`：普通 24 款与艾拉专属头像完整元数据、容器色值规范与全文件 SHA-256
- `index.html`、`preview-flat-final.png` 与 `preview-ella-exclusive.png`：亮/暗真实工程色阶实拍验收图

## 2. 客户端统一容器视觉规范（定稿第一档）
- **形状**：圆角方形（`border-radius: 24%`，如 34px 槽对应 `8px`、32px 槽对应 `8px`、24px 槽对应 `6px`），`overflow: hidden`
- **边框**：**无边框（`border: none`）**
- **头像填充**：**100% 撑满容器（`padding: 0; width: 100%; height: 100%; object-fit: contain`）**
- **容器统一背景色（对齐工程现有 Linear 灰阶）**：
  - 亮色主题（侧栏 `#f7f8f9`）：默认 `#e2e5ea`，落在选中行 `#e9ebef` 内时微深半档为 `#dce0e6`
  - 暗色主题（侧栏 `#0f1011`）：默认 `#23252a`（与工程 `--line` 同色），落在选中行 `#1f2023` 内时微提半档为 `#2c2e34`

## 3. 重要保留说明
- 四端常规派派身份展示统一使用扁平头像与无边框圆角方容器。**3D Soft Agents 动态素材、WebGL / Metal / OpenGL ES 渲染代码及历史文件完整保留**，供独立用途；不进入常规身份展示。

## 4. 工程落位
本目录是定稿扁平套的权威源。Web/Electron 只打包与预缓存透明 SVG 和双尺寸 PNG；原生端采用独立的 `FlatAvatars/`（iOS）与 `flat-avatars/`（Android）双尺寸 PNG，服务端从 `server/assets/flat-bot-avatars/` 嵌入 256px 种子。归档底图和预览文件不进入客户端常规资源包及预缓存。旧 3D 套、ID 映射、WebGL/Metal/OpenGL ES 渲染和旧服务端种子均原路径保留。使用 `node packages/flat-avatars/verify-assets.mjs` 一次校验两套资产与各端副本。艾拉的三份透明核心资源和两份归档资源同样进行固定字节数和 SHA-256 校验。

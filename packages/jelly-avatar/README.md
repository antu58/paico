# 水母头像拍照

[editor.html](editor.html) 是四端共用的离线页面。Web 和桌面用受限 iframe，移动端加载随应用打包的 HTML。无需联网、摄像头、Blender 或 WebGL。只在编辑时解压网格、用 Canvas 和深度缓冲绘制。若 WebView 不支持 gzip DecompressionStream 或初始化失败，宿主提示重试，原头像不变。

[首建静态预览](first-pai.png) 使用同一编辑器。更新时在本地打开页面，调用 `await window.ellaOpen("mascot:ella", "zh", true)`，点拍照，把 `#model` 按保存时的高质量缩放方式绘制到 256 × 256 的透明画布并导出 PNG。四端共享此文件，在新建派派未选图时作为占位预览展示，提交时省略头像，由服务端分配立体成片。

[默认成片](../../server/assets/default-photos.json) 复用编辑器保存格式。更新时按 [预设目录](../flat-avatars/manifest.json) 逐项调用 `await window.ellaOpen(id, "zh", id === "mascot:ella")`，依次点击拍照和保存，以完整预设 ID 为键记录 `save` 事件的 `avatar`。首派使用专属款，普通派派沿用目录顺序。历史预设保留原标识，按相同颜色和饰品读取立体成片。用户照片保持原样。

## 交互

- 每次打开都在 E 机位。镜头方位 −33°、高度角 −16°，画面右转 33°、仰视 16°，正交宽度 2.4729169819062413、距离 8。只读取现有颜色和饰品。拖动或方向键调整，恢复视角不动颜色和饰品。
- 拍照固定 1024 像素画面，重拍延续角度。点保存才从该画面缩制透明 128 像素 PNG。创建表单暂存至提交，已存在的派派等服务器成功后应用。请求失败可原图重试，取消不写。
- 打开时复用同一画布，只投影各饰品的网格，按投影边界居中生成透明缩略图。`looks` 中的角度与长边占比只影响缩略图。换色保留饰品，换饰品保留颜色和角度。
- 饰品编号依次为 0 无、1 耳机、2 蝴蝶结、3 雏菊、4 弯月、5 樱桃、6 贝雷帽、7 圆镜、8 帆船。旧编号不可复用。修改预设后按 [静态头像说明](../flat-avatars/README.md) 同步。

## 验收

按 [Chrome 与 Electron 头像脚本](../../tests/workspace/ui/soft-avatars-browser.audit.cjs) 运行离线预览（`SKIFF_QA_CASE=camera-light`，触控用 `phone-dark`），检查八款缩略图的透明留白、移除入口、转动后换色换饰品和保存重开。移动端选 [Apple 拍照用例](../../apps/mobile/ios/README.md#签名与测试) 和 [Android 拍照用例](../../apps/mobile/android/README.md#派派头像)。在深浅主题的消息列表中同屏对照艾拉、耳机、历史预设、E 机位和其他角度的照片，检查白眼、伞盖与饰品边缘。

苹果端选 `testSoftAvatarPickerThemeMatrix` 和 `testJellyAvatarCaptureRetryAndCancel`，Android 选 `MemberProfileUiTest#ellaExclusiveAvatarSurvivesCancellationAcrossThemes`、`#jellyPhotoRequiresConfirmationAndCanRetryOrRestore` 和 `HostFlowUiTest#firstAvatarIsDraftUntilCreation`。选艾拉蓝和蜜糖帆船，核对单层原生导航、紫蓝选中标记、右下角复位和底部拍照。编辑区超过 560 px 时，左侧预览与右侧操作底边对齐，右栏选项独立滚动。定格后重拍和保存留在原位。窄屏操作区仍在整页底部。转屏后检查视角、颜色、饰品和定格图保持不变。

## 宿主约定

Web 向 iframe 发送 `{type:"open",avatar,lang,ella,theme,embedded:true}`，原生调用 `window.ellaOpen(avatar,lang,ella)`。标题与关闭操作由宿主提供。`lang` 取 zh 或 en，`ella` 来自被编辑派派身份。页面回传 ready、cancel、error 或携带 avatar 的 save。宿主只接受本次编辑器的消息，保存中锁定操作，成功关闭，失败回传 `{type:"result",ok:false}` 或调用 `window.ellaResult(false)`。页面不保存账号或本地状态。

`avatar` 沿用派派资料原字段。静态预设用 `mascot:<id>`，照片用 `jelly:1:RRGGBB:饰品编号:方位角百分度:高度角百分度:标准Base64编码的PNG`，PNG 只保留 IHDR、IDAT 和 IEND 块，整体不超过 49152 字节。方位角限 ±180°，高度角限 ±90°。用户拍摄的方向只用于记录和展示成片，重开仍从 E 开始。服务端校验见 [jelly_avatar.go](../../server/jelly_avatar.go)。

实时光照以顶点颜色、法线和接触阴影近似离线渲染。保存静态成片可避免其他端重新渲染带来的色差。旧客户端只能看到后备预设。应用更新前先更新服务端，无需数据库迁移。

## 模型来源

八个饰品与伞体共用同一套母模。设计源包中 `source/pack.py` 从 Blender 4.5 的 `models/A01.blend` 至 `A08.blend` 导出第 1 帧网格、法线、颜色和遮挡。换模型时在设计源包内运行 `blender -b -P source/pack.py`，使用生成的 `source/mesh.txt` 更新本页 `unpack()` 中的 gzip Base64 参数。日常构建只用仓库内自包含页面。页面不含用户素材、外部脚本或外部模型地址。

## 聊天顶部动画

[motion](motion) 存放四端共用的透明 WebP 原片和工作图集。默认艾拉空闲 60 秒偶尔播放一轮 nap（8 秒），思考用 ponder（7 秒），执行用 work（4 秒）。其他预设与有效立体照片只在工作时改用相同体色与饰品的工作机位，思考和空闲时保留成片。首个正文到达即退出思考。当前轮公开工具步骤、派派协作、定时执行和派派自身后台轮次显示工作。同轮设备请求发出后立即恢复成片，后台设备和待回执只保留原有进度提示。只有历史文件名时按文件名中的预设标识和别名查表，不读旧图片。无法识别时普通派派静态显示晴空蓝，首派静态显示艾拉。资源仅在聊天顶部按需使用，列表、头像编辑与消息内容不参与播放。Web 由 Vite 编入带内容哈希的 assets，Apple 复制目录，Android 由 syncJellyEditor 同步。

工作图集 `work-0.webp` 至 `work-8.webp` 的编号对应编辑器的无饰品与八款饰品。图集沿用编辑器网格与工作动作，眼睛、触手、饰品和电脑在同一场景中渲染。每帧用编辑器的三维网格、工作机位透视投影与深度缓冲，按 864 × 576 渲染后以 3 × 3 子像素采样合成。每张为 2304 × 1152 的无损 WebP，按行排列 8 列 6 行，每帧 288 × 192，12 帧每秒，4 秒循环。桌面 93 × 62 的可见图幅在 3 倍屏需要 279 × 186 像素。只按当前形象解码一张，切换同一派派的话题时继续播放。

非透明像素中，红色通道为零同时标记伞盖和触手。两者的阴影和高光只改变亮度。对每个体色分量用 `min(255, round(分量 × G / 128 + B))` 还原明暗和高光，保留透明度。其他像素使用原色。若解码为预乘透明度格式，上限改为该像素的透明度值。不得对图集做有损转码。

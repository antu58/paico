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

[motion](motion) 只有三段动作和八组独立饰品，四端共用。有效立体照片和预设按各自的体色、饰品播放。首个正文到达前思考，协作、当前轮公开工具步骤和派派自身后台轮次优先显示工作。仅剩设备执行时恢复静态成片。按[聊天顶部与活动](../../DESIGN.md#聊天顶部与活动)的定稿，从「进行中」查看设备进度。空闲满 60 秒打盹一轮，随后重新计时。离线、遮挡、不可见、减弱动态、省电限制或资源异常时保留原照。旧文件名只用于识别预设。

### 离线打包

在独立 Python 3.11 以上环境安装 NumPy、SciPy、Pillow。本轮用 2.5.5、1.18.1、13.0.0。先校验设计交付包的 SHA-256 清单、轨道和工作屏幕区域。输入目录只读，包含 `tracks.json`、`phase2-timing.json`、`body/`、`fixed/`、`masks/`、`ornaments/`。不要把原始帧放进仓库。

```sh
python3 -B packages/jelly-avatar/pack-motion.py "$EXPORT" "$OUT"
# 只重打一个已有饰品
python3 -B packages/jelly-avatar/pack-motion.py "$EXPORT" "$OUT" --only ornament-7
```

比对后只将发布用的 `.pma` 放到 `motion/`，执行 `npm --prefix apps/web test -- PaiMotion` 和移动端对应单测。Web 与桌面随构建引用，移动端按目录打包。所有动作保留母片帧号和原始分段总时长，按时长播放，禁止按固定间隔强行均分。

| 动作 | 原幅与帧数 | 发布帧与节奏 | 周期 |
| --- | --- | --- | --- |
| ponder | 416 × 279，168 帧 | 208 × 152，84 帧，12 fps | 7 秒 |
| work | 352 × 236，96 帧 | 208 × 155，48 帧，12 fps | 4 秒 |
| nap | 416 × 279，192 帧 | 208 × 152，87 帧，首帧 1,633 ms，缓动 10 fps，惊醒 125–144 帧保留 30 fps，收尾 15 fps | 8 秒 |

动作、饰品均为小端二进制。16 字节头依次为标识 `PMA1` 或 `PMO1`、宽高和记录数（各 u16）、保色倍率与局部换序饰品编号（各 u8）、原幅宽高（各 u16）。饰品另有 256 项 straight sRGB RGBA8 调色板。随后是记录数加一项 u32 绝对偏移，末项等于文件长度。每个块独立 raw DEFLATE，按动作和当前饰品加载，只展开当前帧。

- 动作记录前 32 字节为时长毫秒、母片帧号、共用视角序号、可见度 × 65535（各 u16），再跟六个 f32。它们把输出像素中心逆变换到归一化贴片坐标，依次为两行二维仿射矩阵。原点在左上，y 向下，贴片 512 × 512，支点 (256,128)。位移、旋转、双轴缩放与上方 26 逻辑像素外扩只算一次。原图和动态主体以原幅底边对齐，外扩不参与主体缩放。
- 压缩区依次是身体 G、B、A，保色 R、G、B、A，屏幕标记，每平面为行优先的字节数组。整体逐字节差分，解码后做模 256 前缀和。身体 R 恒为 0，伞盖和四条触手统一使用 `min(255, round(选色分量 × G / 128) + B)`。发布分辨率下的身体数据无损压缩。母片先按真实可见覆盖率做面积采样，再还原各层直通值。保色 RGB 在线性光中处理，眼睛和屏幕在 2 倍原域分类，重采样后混在同一格就拒绝打包。
- 饰品记录为后层与前层两张索引平面。只对饰品量化，实心像素保持不透明。将调色板解码到线性光、预乘 alpha，双线性插值后乘可见度。按后饰品、身体、保色、前饰品依次做预乘 source-over，保色层在线性光解码后乘 8，最后才限幅并编码回 sRGB。仅 `work` 的圆镜在屏幕标记处交换最后两层，电脑 alpha 只计一次。眼睛始终在镜框后。外扩区域的身体、保色和屏幕标记均为零。

新增体色不增加资源。新增饰品只交付一组同视角的透明前后贴片，填入 `ornaments`，用 `--only ornament-N` 打成一个包并更新选择范围和清单。饰品 0 不加载贴片。新增动作使用库中已有的 219 个视角键，补齐该动作的底模、时长和轨道，用 `--only 动作名` 生成一份动作包即可。视角顺序与 JSON 遍历顺序无关。若增加全新机位或遮挡关系，先复核视角、上沿与遮挡规则，再升级对应的视角库。不得用最近角度硬替代。验收重看思考 0014、工作 0004/0008 和打盹 0137，核对眼缘、镜框与电脑交界、耳机头梁和帆尖。

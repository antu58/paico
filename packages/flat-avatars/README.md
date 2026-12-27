# 派派水母头像

日常头像使用 [E 机位扁平母稿](svg/00-ella.svg)。四条短腕自然下垂，保留白眼和透明底。艾拉专用蓝紫色 `#6068DE`。其余水母通过颜色和饰品区分，不代表职业。

[清单](manifest.json) 的 `avatars` 定义普通派派的 26 款及分配顺序，`exclusiveAvatar` 单列艾拉，`retiredAvatars` 的 5 款只读。文件序号、`group` 和英文 ID 保留历史含义。身份始终按 `mascot:<id>` 匹配，例如 `mascot:D1` 仍指向只读的 `mascot:scallop`。Web 旧路径和 [20 个别名](../soft-avatars/legacy-mapping.json) 保留。Android 只保留旧名映射，两种尺寸共用现行图集。按 `ornament` 是否为零分纯色和饰品两组。

## 更新与校验

修改清单中的名称、颜色或饰品编号，调整母稿或 [生成脚本](generate.cjs) 中的饰品。生成脚本从母稿直接绘制 SVG，使用 Playwright 驱动已安装的 Chrome 栅格化，更新透明 PNG、预览、哈希、历史副本、服务端种子、移动端资源和 [3D 编辑器](../jelly-avatar/README.md) 的预设映射。其余 SVG 为生成物。

在仓库根目录运行以下命令。仅重新生成素材需要可被 Node 加载的 playwright 和 Chrome，正常构建直接打包已提交文件。

```sh
node packages/flat-avatars/generate.cjs
node packages/flat-avatars/verify-assets.mjs
# 构建 Web 后也可以核对 dist
node packages/flat-avatars/verify-assets.mjs apps/web/dist
```

用本地 HTTP 服务打开 [头像校对](index.html) 检查 50、22、24 像素透明底和 28、48 像素圆底。展示规范见 [派派头像分层](../../DESIGN.md#派派头像分层)。替换打包图不改写数据库里的历史选择或用户上传的头像。

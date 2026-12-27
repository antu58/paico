# 派派水母头像

所有内置头像来自[拍照编辑器](../jelly-avatar/README.md)的 E 机位立体成片。保留白眼、四条短腕和透明底。艾拉专用蓝紫色 `#6068DE`。其余水母通过颜色和饰品区分，不代表职业。包名与文件路径沿用旧版，目录内仅提供立体头像。

[清单](manifest.json) 的 `avatars` 定义普通派派的 26 款及分配顺序，`exclusiveAvatar` 单列艾拉，`retiredAvatars` 的 5 款只读。文件序号、`group` 和英文 ID 保留历史含义。身份始终按 `mascot:<id>` 匹配，例如 `mascot:D1` 仍指向只读的 `mascot:scallop`。Web 旧路径和 [20 个别名](../soft-avatars/legacy-mapping.json) 保留。Android 只保留旧名映射，两种尺寸共用现行图集。按 `ornament` 是否为零分纯色和饰品两组。

## 更新与校验

修改清单中的名称、颜色或饰品编号后，[生成脚本](generate.cjs) 同步编辑器的预设映射，在离线 Chrome 中分别渲染 32 张 1024 × 1024 画面。从每张原图直接缩制 256 和 512 像素的透明 PNG，更新文件哈希、历史副本、服务端种子和移动端资源。更改可选项的颜色、饰品或机位时，按[拍照说明](../jelly-avatar/README.md)同步服务端默认成片。

[应急缩略图](fallback.json) 同样直接从 1024 像素原图缩制，按完整规范 ID 取出 96 像素透明 WebP。两种 PNG 都无法加载时仍可显示原配色和饰品。移动端的旧目录只保留别名表，Web 旧地址继续提供对应的立体成片。

在仓库根目录运行以下命令。仅重新生成素材需要可被 Node 加载的 playwright 和 Chrome，正常构建直接打包已提交文件。

```sh
node packages/flat-avatars/generate.cjs
node packages/flat-avatars/verify-assets.mjs
go test ./server -run '^TestAvatarCatalogReadinessAndPool$'
# 构建 Web 后也可以核对 dist
node packages/flat-avatars/verify-assets.mjs apps/web/dist
```

用本地 HTTP 服务打开 [头像校对](index.html) 检查 50、22、24 像素透明底和 28、48 像素圆底。展示规范见 [派派头像分层](../../DESIGN.md#派派头像分层)。替换打包图不改写数据库里的历史选择或用户上传的头像。

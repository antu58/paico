# 从 OKF v0.1 / v0.2 迁移到 v0.3

本指南用于在用户要求升级旧知识包时执行平滑迁移（对应 OKF v0.3 SPEC.md §13 与 Appendix B）。

## 从 v0.1 迁移

1. **时间戳迁移**：若概念含旧字段 `timestamp` 且已知生成者，替换为 `generated: { by: "<actor>", at: "<带时区偏移的时间戳>" }`；未知生成者时可保留 `timestamp`（消费端会兼容回退）。
2. **来源与引用迁移**：将正文末尾的 `# 引用` / `# Citations` 列表转为 Frontmatter 的 `sources` 条目，正文论断改为 `[^source-id]` 脚注，再删除旧的 `# 引用` / `# Citations` 章节。
3. **正文链接迁移**：将正文里以 `/` 开头的知识包根链接（如 `/services/用户服务.md`）改为相对当前文件的路径（如 `../services/用户服务.md`），以保证 GitHub 与编辑器正常跳转。
4. **清理遗留产物**：若旧包根目录存在不再维护的静态生成文件 `viewer.html`，按用户意愿确认是否移除。
5. 继续完成下方「从 v0.2 迁移」的全部检查项。

## 从 v0.2 迁移

1. **更新根索引**：在根目录 `index.md` 的 Frontmatter 中声明 `okf_version: "0.3"`、`title` 与一句话 `description`。
2. **补全路径字段前导 `/`**: 检查 Frontmatter 中 `resource`、`sources[].resource`、`superseded_by`、`computation`、`executor.resource`、`attester.resource` 等指向包内文件的字段；原本按根目录写但缺少 `/` 的，补上前导 `/`（v0.3 中无前导 `/` 的路径字段按当前文件目录解析）。
3. **清理 `log.md` Frontmatter**：移除所有 `log.md` 顶部的 Frontmatter。
4. **规范化 `tags`**：将逗号分隔的标量（如 `tags: 后端, 订单`）改为 YAML 列表 `tags: [后端, 订单]`。
5. **补全废弃指向**：为有替代方案的 `status: deprecated` 文档补上 `superseded_by`。
6. **补全时间戳时区偏移**：为缺少时区偏移的日期时间补上明确偏移（如 `+08:00` 或 `Z`）；无法确认时区时询问用户。
7. **运行校验并汇报**：执行 `python3 scripts/validate.py <bundle-root>`，重点向用户提示因 `verified[].at < generated.at` 触发 `I204` 而失去当前核验层级的概念。

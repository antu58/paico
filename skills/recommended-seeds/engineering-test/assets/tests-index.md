# 测试总索引

[项目测试章程](../TESTING.md) · [公共测试环境](shared/environment.md)

按变更职责定位清单，再从模块索引取分端清单、前置与定向命令。发版准出检查逐行核对，再核目标环境。

<!-- 每个需求模块一行，链接相对本文件。把 auth 示例换成真实模块，补齐共享依赖的调用方。 -->

| 需求目录 | 职责范围与变更入口 | 测试清单 | 模块索引与命令 |
| --- | --- | --- | --- |
| `auth/` | 登录、会话有效期、退出；会话中间件变更须复测所有受保护入口 | [清单](auth/checklist.md) | [索引](auth/index.md) |

<!-- 仅分端时，清单列改链 [各端清单](auth/index.md#各端清单)。多环境按实际启用下列链接，单环境删除此注释即可。

## 环境准出清单

[local 隔离](environments/local.md) · [dev 联调](environments/dev.md) · [prod 产物与只读验收](environments/prod.md)
-->

`tests/shared/` 放跨模块运行器和辅助库，直属脚本在此或公共环境说明逐一登记。`tests/fixtures/` 放跨模块或构建链路直接依赖的只读公共夹具，不作为业务模块登记。`tests/<模块>/fixtures/` 放模块专属合成样例和脱敏线上事故回放样本（Trace-to-Test）。

# 运维台、配额、边缘网关与升级恢复 · 测试清单

- [自动] `IdentityPage.test.tsx`、`HostExtensions.test.tsx`：独立部署仅三页；管理员获确认授权后静态扩展可从导航和 hash 直达主区，拒绝覆盖内置页、重复或 URL 标识，失权立即回到用户管理。用户状态扩展同权，按 Identity sub 传参，缺失或未授权不渲染。「更多」行操作同权，按 sub 打开独立对话框，撤权移除按钮及对话框。

[模块索引与前置](index.md) · [测试总索引](../index.md)

本清单覆盖 `/operations/` 访问边界、云空间配额、Nginx 边缘与 Web 镜像、网关合同及数据库单基线升级恢复。

- [自动] `tests/operations/api/test_redis_auth.py` 扫描当前发行版全部 Compose、部署模板和脚本，服务端与探针禁止用参数传 Redis 口令；数组、跨行和变量插值反例均须拦截。
- [人工必核] 用一次性 Redis 和合成口令核未认证返回 NOAUTH、认证返回 PONG、探针 healthy；进程参数、容器 Cmd/Args、探针与日志无口令，清理隔离资源。
- [自动] `tests/operations/api/cases.py` 经 `python3 tests/run.py api-read --case P-1` 验证匿名访问 `/operations`、`/operations/` 及静态资源均返回 404 且拒绝重定向。
- [自动] `tests/operations/api/cases.py` 经 `python3 tests/run.py api --case P-8`、`--case P-9` 与 `--case P-10` 验证未知节点/额外参数拒绝、合成桌面受理 `checking` 与桌面重登记保留能力。
- [自动] `deploy/test_contract_checks.py` 与 `deploy/verify_gateway_contract.py` 验证运行中 Core 操作清单与 Gateway 容器实际挂载逐项一致，缺失 `manageDeviceTool` 反例必败。
- [自动] `tests/operations/api/verify-nginx.py`（依赖 `tests/operations/api/web_image.py`）构建真实 Web 镜像并在隔离 Nginx 核对 local 与自托管入口 200、首建 PNG 可解码、编辑器可用及相邻未知资源 404。
- [自动] `tests/operations/e2e/verify_upgrade.py` 与 `TestWorkspaceBaselineFreshAndIdempotent` 验证无网络内存盘 PostgreSQL 事务回滚、备份恢复、合成行保留及启动拒绝错误基线校验和。
- [自动] `tests/operations/api/verify_quota_registration.py` 与 `TestTelemetryQuotaGroups`、`TestCloudFileRefs` 验证管理员预开户、云空间配额分组核算与文件引用边界。
- [实拍复核] `tests/operations/ui/verify_operations_browser.cjs`、`tests/operations/ui/operations-entry-browser.audit.cjs` 与 `tests/operations/ui/operations-forms-browser.audit.cjs` 核对运维后台入口隐藏、管理员表单校验与错误提示。
- [实拍复核] `tests/operations/ui/verify_quota_browser.py` 与 `tests/operations/ui/quota-group-browser.audit.cjs` 核对账号准入提示、配额分组、窗口与浮层边界。
- [自动] `scripts/test_sync_platform_base.py` 与 `runtime/bot-runtime/test-linux.sh` 验证平台基础同步逻辑与 Linux 沙箱隔离。
- [人工必核] 每次 Core 或单基线升级前，按[单基线手册](../../ops/runbooks/database.md#恢复演练)完成受控逻辑备份、隔离恢复演练与回退负责人确认，且候选站点禁用缓存核对真实浏览器 PNG 解码与编辑回读。
- [人工必核] 切换前后及回退后按[合同实检](../../ops/runbooks/deploy.md#合同实检)核对 Core ↔ Gateway 实际挂载与获批操作集（候选 140/140，含 `manageDeviceTool` 与 `workerReview`），方法、路径与授权 100% 匹配，反向排除未声明路由；只查源码、镜像或条目总数不得放行。
- [人工必核] 核 `server/migrations/` 只含基线 `001_initial.sql`，禁止 `002+` 迁移；实际挂载、发布物与登记校验和零漂移。禁止为通过核验改库、补写校验和或修改 SQL。

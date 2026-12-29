# 运维台、配额、边缘网关与升级恢复（operations）

[总索引](../index.md) · [公共环境](../shared/environment.md) · [测试清单](checklist.md)

覆盖 `/operations/` 匿名健康协议与运维后台匿名 404 与管理表单、账号准入与云空间配额核算、Nginx 边缘路由与 Web 镜像静态资产校验、单基线数据库（`001_initial.sql`）升级与回滚演练、网关操作合同校验及平台接口契约（`P-1` / `P-8` / `P-9` / `P-10`）。

## 专属前置

- `P-1` 为共享 dev 唯一允许的匿名只读平台用例（使用 `api-read --case P-1`，严禁设置 `PAICO_E2E_ISOLATED=1`）；`P-8` / `P-9` / `P-10` 仅限独占隔离栈，`P-9` 另需 `PAICO_E2E_UPDATE_FIXTURE` 指向合成桌面节点。
- `api/verify-nginx.py` 需本机 Docker 与 `nginx:1.27.2-alpine`；`e2e/verify_upgrade.py` 需本机缓存 `postgres:16-alpine` 及非浅克隆历史基线对象，缺历史对象标 `BLOCKED`。
- 本机 UI 定点用 `SKIFF_QA_CASE`。入口选 `admin-1440-light-zh` 或 `user-1280-dark-en`，表单选 `verify-390-844-zh-dark`（也可改为 `skill-new`、`skill-edit` 或 `push`），两者复用同一次 `/skiff/` 构建。配额用预览，选 `quota-web-390-dark-en`。
- 部署机网关实检 `deploy/verify_gateway_contract.py` 须按 [升级手册的合同实检](../../ops/runbooks/deploy.md#合同实检) 传入现网或候选 Compose 链的唯一 Core 与 Gateway 容器 ID；自定义运维环境清单保存在 `tests/operations/.local/`（不含凭据）。

## 定向入口

在仓库根目录执行，产物统一归入 `tests/.runs/<ID>/`：

| 行为与脚本 | 命令或入口 | 核验要点 |
| --- | --- | --- |
| 匿名健康 | `go test -race -count=1 ./packages/health -run '^TestWire$'`，`apps/web/src/api/health.test.ts`（Vitest） | 协议白名单、无授权零请求、撤销、首字超时去重 |
| 平台接口套件 `P-1/8/9/10` | `python3 tests/run.py api-read --case P-1 --dry-run` 与 `api --case P-8 --dry-run`（定义见 `tests/operations/api/cases.py`） | 校验匿名运维台 404、无效节点更新拒绝、合成桌面受理与桌面重登记 |
| Redis 认证参数 | `python3 -B tests/operations/api/test_redis_auth.py` | 离线扫描当前检出，含集成测试及发行版覆盖层，只报命中文件与数量 |
| 网关与部署契约离线校验 | `python3 -m unittest discover -s deploy -p test_contract_checks.py`（实容器核验见 `deploy/verify_gateway_contract.py`） | 核对新增操作无遗漏、路径/方法/授权一致，移除 `manageDeviceTool` 反例必败 |
| 运维页授权与路由 | `cd apps/web && npm test -- src/operations HostExtensions.test.tsx` | 四页独立运行、扩展页与用户行操作授权及撤销、hash 直达 |
| 匿名 404 实拍 | 指向本轮隔离 Nginx 的 `SKIFF_QA_URL=http://127.0.0.1:<临时端口>`，设置 Playwright 的 NODE_PATH，执行 `PAICO_E2E_ISOLATED=1 SKIFF_QA_CASE=404-1420-742-light-zh python3 tests/run.py tests/operations/ui/verify_operations_browser.cjs` | 宽高另选 390-844、320-568 或 568-320，搭配 light/dark、zh/en，核对插图、文案、键盘回首页与实际响应 |
| 注册策略与邀请码 | `npm --prefix apps/web test -- src/operations/RegistrationPanel.test.tsx`。复用下行构建和浏览器依赖，执行 `SKIFF_QA_CASE=registration-1440-900-zh-light python3 tests/run.py tests/operations/ui/operations-forms-browser.audit.cjs`，窄屏选 `registration-390-844-en-dark` | 策略保存、建码、使用明细、作废与焦点、表格及确认框边界 |
| 用户管理和同级扩展实拍 | 复用同版 `/skiff/` 公共包，缺包时执行 `VITE_BASE_PATH=/skiff/ npm --prefix apps/web run build`。设置 NODE_PATH 指向 Playwright，执行 `SKIFF_QA_CASE=1560-light-en python3 tests/run.py tests/operations/ui/operations-users-browser.audit.cjs`，扩展用 `375-dark-en`，桌面用 `1280-light-en` | 隔离 Chrome 拦截所有请求，公共构建及仅测试时装配的两页合成扩展，核对行菜单、角色切换、撤权与焦点 |
| Web 镜像与 Nginx 边缘校验 | `python3 tests/operations/api/verify-nginx.py`（共享镜像工具 `tests/operations/api/web_image.py`） | 离线校验 local 与自托管边缘 200、首建 PNG 可解码、编辑器可用与未知路径 404 |
| 单基线升级与回滚演练 | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/operations/e2e/verify_upgrade.py` | 无网络内存盘容器验旧表移除、合成数据保留、事务回滚与 `pg_dump`/`pg_restore` |
| 账号准入与云空间配额 | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/operations/api/verify_quota_registration.py`、`tests/operations/ui/verify_quota_browser.py`、`tests/operations/ui/quota-group-browser.audit.cjs` | 验证管理员开户、云空间配额限制、配额分组与提示浮层 |
| 运维后台浏览器实测 | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/operations/ui/verify_operations_browser.cjs`、`tests/operations/ui/operations-entry-browser.audit.cjs`、`tests/operations/ui/operations-forms-browser.audit.cjs` | 验证 `/operations/` 入口边界、管理员表单提交与普通用户拒绝 |
| 服务端基线与配额原生单测 | `go test -race -count=1 ./server -run '^Test(WorkspaceBaselineFreshAndIdempotent\|TelemetryQuotaGroups\|CloudFileRefs\|CoreWithoutCloud\|HostDesktopReregistration)$'` | 核对启动拒绝错校验和、配额分组与云文件引用、开源无云管理边界与重登记 |
| 平台同步 | `python3 -m unittest scripts/test_sync_platform_base.py` | 用 `python3 -B scripts/sync-platform-base.py --check` 复查已提交快照，数量相同也要拒绝路径、模式或正文漂移 |

文件归属执行 `go -C platform/file-platform test -race -count=1 ./internal/files -run "^TestWorkload"`，核对存储归属与操作授权分开判定。

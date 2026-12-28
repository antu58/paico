# 公共运维标准

[运维总索引](../index.md) · [章程](../../OPS.md)

## 架构与交付

| 边界 | 责任与证据 |
| --- | --- |
| 南北向应用网关 | 边缘 Nginx 终止 TLS、校验 Host 并分流 Web 和 Gateway；Gateway 负责鉴权、限流和按 `runtime-contract` 契约路由。服务端复核业务权限。管理入口由边缘直探 Identity，`/operations`、`/operations/` 及后台资源匿名直接 404、不缓存，不外露内部探测。 |
| 东西向编排底座 | 本机及轻交付 Docker Compose 用后端网络与服务 DNS；测试和生产可用声明式 K8s，以 Service/DNS 发现、就绪摘流与滚动发布。支持策略的 CNI 执行 `NetworkPolicy` 默认拒绝，仅放行必要来源、目标、端口、协议及 DNS；底座或服务网格提供透明 mTLS，核工作负载身份与证书轮换。网络策略不加密，应用网关不承担内部发现和发证。 |
| 状态与并发 | [Core](../../server/main.go) 启动先校验迁移，再取会话锁 `4075141`。仅兼容的无状态服务可重叠滚动；同库旧 Core 必须先排空停机。迁移用同版单次任务。通知 SSE、离线推送和[业务事件](../../deploy/events/skiff-events.json)分别验证。 |

仓库提供 Compose；K8s 需先登记自托管方获批清单、控制器和逐实例核验入口，不能假定已有集群。按平台提升**同一镜像**，由底座适配服务发现、只读挂载、凭据引用、卷、探针与优雅退出；不因环境重建。

镜像只在本机用 Docker Buildx 从锁定提交和[平台快照](../../platform/SYNC_MANIFEST.json)构建，核目标平台与摘要。禁止 GitHub Actions 构建镜像，禁止创建或使用 GitHub PR。只同步批准的跟踪文件，不打包工作区。整栈脚本会重建本地标签，不能当作免构建提升入口；无经审查的摘要绑定与免构建路径则停止提升。桌面、移动端改核签名包、架构、版本、构建号与渠道。

## 构建与安装标识

- **兼容**：沿用[Go 模块与运行标识](../../docs/okf/产品定位与范围.md#产品用语)，保留容器与服务名、数据库表及字段、API 路由。Web、桌面、派派运行时的工程包名分别为 `@paico/web`、`@paico/desktop`、`paico-bot-runtime`。
- **配置**：以 [skiff.config.example.json](../../skiff.config.example.json) 为模板，网关、安装标识和部署地址只通过忽略的 `skiff.local.json` 或构建参数覆盖。iOS 可用 `apps/mobile/ios/Config/Local.xcconfig`，额外反代用 `deploy/dev/nginx.extra.conf`。
- **分发**：按[应用标识与分发](../../docs/okf/services/多端客户端形态.md#应用标识与分发)核对 Bundle ID、applicationId、测试后缀、FileProvider 与签名隔离；换包按[推送客户端](../../docs/okf/services/多端客户端形态.md#推送客户端)保留逻辑标识、回调和深链，安排切换窗口。
- **工程**：[macOS 打包与公证](../../apps/desktop/README.md#测试与打包)保留既有用户数据目录、Keychain 服务名、会话分区和 IPC 通道。[iOS 签名与测试](../../apps/mobile/ios/README.md#签名与测试)沿用 `PaiCo` 主模块和 Scheme。[Android 工程](../../apps/mobile/android/README.md#三步运行)源码位于 `apps/mobile/android/app/src/{main,test,androidTest}/java/com/paico/mobile/`。

## 四维漂移判据

变更前对当前 Git，切换后对目标 Git，回退后对恢复版。固定项目名、工作目录、全套编排文件顺序、渲染器版本及覆盖来源，按实例只读提取白名单字段。计划差异须逐项获批，以下计划外差异必须为零：

| 对象 | 独立比较 |
| --- | --- |
| 镜像摘要 | 将每个实例实际镜像 ID 映射回获批平台摘要；本地镜像绑定归档摘要，不能只比标签。检查迁移、Core 与通知版本配套。 |
| Core ↔ Gateway | 按[合同实检](../runbooks/deploy.md#合同实检)用 `deploy/verify_gateway_contract.py` 核对运行 Core 导出和 Gateway 实际挂载，再反查额外操作，不能只数条目。 |
| 网络策略与路由 | 核发布端口、网络成员、Host、回调、系统路由、上游和精确信任源；推送代理不得放宽到整个子网。K8s 比对有效 NetworkPolicy、允许与拒绝证据、mTLS 对端身份，不能只查 YAML。 |
| 数据库 | 按[单基线](../runbooks/database.md)核 `001_initial.sql` 原始字节 SHA-256、`schema_migrations` 唯一登记及实际结构；摘要相同不豁免结构比对。 |

差异未知立即阻断。经授权恢复声明或评审回写 Git 并重验，禁止在线改完不留声明。

## 凭据与记录

优先 OpenBao 等密钥库和短期动态凭证；K8s 可经 External Secrets 同步受控引用，限制读取范围和生命周期，按需在内存注入。只核角色、来源、版本和有效期。按登记的跳板、公钥与证书验证身份，代理失败不绕过校验。

根 `.ops.local/` 仅兜底存本地映射与受控引用，本人所有 `0700`，文件 `0600`。本地清单仅记用途、环境、来源与轮换。关闭回显与调试追踪；明文零入库、零日志，不进参数、截图、报告或构建上下文。禁止输出完整容器环境、进程参数和展开配置。存量安装保留原加密材料引用，独立推送库须与原有 `PUSH_MASTER_KEY` 配套恢复，禁止随机补值。

**Redis 认证漂移**：[共享声明](../../deploy/redis.yml)通过标准输入加载默认用户的 ACL 摘要，探针用 `REDISCLI_AUTH`。仅在内存比对进程参数、容器 Cmd/Args、探针与日志，禁止 `--requirepass`、`-a` 或明文口令；容器环境仍含凭据，限制 Docker 访问，只输出判定。未认证 PING 须返回 NOAUTH、认证返回 PONG、探针健康；不符即阻断放行。

根 `.gitignore` 精确命中 `/.ops.local/` 与 `/ops/.runs/`，实际生效、零跟踪，不忽略整个 `ops/`。隔离失败或无法重定向则拒绝落盘。用 Python 3.9+ 在 Git 根调用安装版 `engineering-ops`（`SKILL_DIR` 为其绝对目录），不复制 Skill 脚本：

```sh
ops() { python3 -B "${SKILL_DIR:?}/scripts/ops_runs.py" "$@"; }
# (umask 077; ops init) || exit 1  # 仅首次获准初始化
ops check || exit 1                # 每次连接前；不证明身份可用
```

干净检出无需初始化，直接执行 `python3 -B "$SKILL_DIR/scripts/validate_ops.py" --strict`，错误和警告均阻断。获准记录时仅由一层执行 `RUN_DIR=$(ops start) || exit 1`，取 `ID=${RUN_DIR##*/}`，各工具显式把脱敏输出指向 `ops/.runs/<ID>/`。所有写入进程退出后在 finally 中 `ops finish "${RUN_DIR##*/}"` 并保留原退出码。结束不等于通过。`ops clean "$ID"` 只预览，确认无人使用且获准后才加 `--yes`。备份原件留在受控库，测试另走 [tests/.runs/](../../tests/shared/environment.md)。

## 原生脚本登记

| Git 根入口 | 目标、权限及副作用 |
| --- | --- |
| [本机启动](../../deploy/local/up.sh)、[联调启动](../../deploy/dev/up.sh) | 固定 `skiff-local`、`skiff-dev`，构建、初始化、移除项目孤立容器并重建网关和边缘；dev 末尾实检合同。只限批准的整栈写窗口。 |
| [本机渲染](../../deploy/local/render.py)、[联调渲染](../../deploy/dev/render.py) | `--public-clients` 离线核公开回调；完整渲染会准备私密配置，`--contract` 用临时容器导出并写生成物，均非只读预检。 |
| [平台构建](../../deploy/build-platform.sh)、[事件准备](../../deploy/events/prepare.sh) | 由启动脚本加载，构建镜像、写配置卷、启动或通知 Broker，非独立巡检。 |
| [合同断言](../../deploy/contract_checks.py)、[实挂核验](../../deploy/verify_gateway_contract.py) | 前者供渲染器导入，后者须有指定容器内只读执行授权。 |
| [本机开户](../../deploy/local/register_user.py)、[本机登录](../../deploy/local/login.py)、[联调开户](../../deploy/dev/register_user.py) | 可能创建账号或会话，非健康探针；须另核源站、身份及写授权。 |

非零退出先查部分生效范围，不盲目重跑。

托管云活动回退前暂停新派发，排空复制与执行，保留活动账本和原件。恢复后核实同会话产物目录、独立读取授权与复制摘要，禁止把空目录映射为工作区根。

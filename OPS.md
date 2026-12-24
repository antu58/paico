# 派派协作（PaiCo）自托管运维

从仓库根目录执行。排障默认只读；连接前确认目标、授权和身份，写入前另确认对象、窗口、停止阈值和回退范围。部署成功不代表[业务验收](TESTING.md)通过。

## 本地隔离

安装 `engineering-ops` 后，将 `SKILL_DIR` 指向该技能目录。使用 Python 3.9+：

```sh
ops() { python3 "${SKILL_DIR:?}/scripts/ops_runs.py" "$@"; }
(umask 077; ops init) || exit 1  # 仅首次获准初始化
ops check || exit 1             # 每次连接前
```

- 根 `.gitignore` 必须精确命中 `/.ops.local/` 和 `/ops/.runs/`，两处均无跟踪项。隔离失败即停止，不换目录落盘。检查通过不代表凭据有效。
- `.ops.local/` 仅限本人（0700），文件 0600。按需保存本项目的运维与测试配置、凭据；在本地 `README.md` 登记文件名、用途、环境、来源与轮换方式，不记值。脚本要求仓库外授权文件时仍用受控外部路径。
- 关闭命令回显与调试追踪，只经内存或受控通道注入。凭据不进命令参数、日志、报告、提交或构建上下文。源码同步仅发已核对的跟踪文件，不打包整个工作区。
- 获准记录时分配独立目录，工具输出显式指向本次目录，只保留脱敏证据，不存备份原件。测试另用 `tests/.runs/`。

```sh
RUN_DIR=$(ops start) || exit 1  # ops/.runs/<ID>/
# 所有写入进程退出后再结束；结束不表示成功
ops finish "${RUN_DIR##*/}"
```

## 部署与连接

| 目标 | 入口与前提 | 操作说明 |
| --- | --- | --- |
| 本机隔离栈 | 本机独立账号、数据库和卷 | [本机联调](deploy/local/README.md) |
| 自托管 | Linux amd64、Docker Compose、域名与有效证书；仅边缘对外监听 HTTPS 443、8443 | [部署与身份配置](deploy/dev/README.md) |

按本地清单核对主机、端口、跳板、主机公钥与最小权限身份。默认代理失败时按登记方式复核，不跳过主机或 TLS 校验。缺条件时报告缺口、影响和最小补法，勿索要明文凭据。

**首次部署**：按[首次准备](deploy/dev/README.md#首次准备)提供含 `platform/` 的源码、独立私密目录、TLS 与通知配置。用 `skiff.local.json` 或 `SKIFF_PUBLIC_ORIGIN` 指定实际 HTTPS 源站，不带路径。首次初始化需提供获授权的 `IDENTITY_BOOTSTRAP_ADMIN_IDENTIFIER`。

```sh
python3 deploy/dev/render.py --public-clients  # 离线核对公开回调
./deploy/dev/up.sh                            # 获准后在部署机执行
```

[启动脚本](deploy/dev/up.sh)渲染配置、构建镜像、初始化依赖并重建网关与边缘，会移除 `skiff-dev` 项目内孤立容器。先确认项目名、工作目录和挂载未与其他实例共用。已有实例保留原源站、私密配置与卷，不用首次初始化代替升级。

## 备份、升级与回退

1. **核对基线**：记录当前提交、镜像摘要、各服务实际 Compose 文件顺序、工作目录、挂载和健康。比对目标版本、客户端兼容性、网关合同、数据库结构及空闲空间。先确认无在途任务与传输。
2. **停写并备份**：保存受影响数据库、角色与属主信息、工作区和文件卷、事件与缓存数据、私密配置、合同、源码和旧镜像。备份存受控库，标明各自时间点，不能把在线分项备份当作同点快照。
3. **验证恢复**：核对归档范围、大小与摘要；逐库完整解析逻辑备份，在隔离环境试恢复并核对属主、结构和关键行数。恢复路径不明或验证失败则停止。
4. **核对单基线**：新库由 `skiff-migrate` 应用 [001_initial.sql](server/migrations/001_initial.sql)。存量库对照已部署文件 SHA-256、`schema_migrations` 与实库结构。若目标基线变化，须单独评审、演练并授权仓库外无损增量方案；不得直接覆盖校验和、重跑建库 SQL 或累积 002+。
5. **最小切换**：保留原编排链和卷，先验证匹配镜像、迁移和合同，再切换受影响服务。标准整栈更新按[单基线数据库](deploy/dev/README.md#单基线数据库)操作；定制部署不要盲跑整栈脚本。健康、错误率或数据超出约定阈值立即暂停。
6. **回退**：重新停写，隔离不兼容节点，保留故障现场与新增数据，先对账。按已验证的恢复点配套恢复原镜像、编排、配置、合同和必要数据。禁止删表、覆盖新业务数据或 `down -v`。核验旧版结构、数据与健康后再开放流量。

**每次 Core 升级（含单服务替换）**：用同一候选镜像和部署参数执行 `python3 deploy/dev/render.py --contract`，同步更新实际挂载源并重建 Gateway。放流前以现网 Compose 链获取这两个服务的唯一容器 ID，运行 `python3 deploy/verify_gateway_contract.py "$CORE_ID" "$GATEWAY_ID"`。它重新导出运行中 Core 的全部操作，核对 Gateway 容器内配置和挂载清单，包括 `manageDeviceTool`。缺失、路由或授权不符、无法读取均停止放行；就绪探针和宿主机文件不能替代此检查。

## 独立核验与排障

从独立客户端检查真实入口（示例域名须替换），仅取状态码，不输出响应头或会话内容：

```sh
origin=https://paico.example.com
for path in / /__gateway/readyz /operations/; do
  curl -sS -o /dev/null -w "$path %{http_code}\n" "$origin$path"
done
```

- 首页、就绪探针应为 200；匿名访问管理后台应为 404 且不缓存。异常先查域名、公开端口、证书、边缘路由和网关合同。
- 用 `docker ps --filter label=com.docker.compose.project=skiff-dev` 核对当前实例、重启和健康，再查 [Compose 探针](deploy/dev/docker-compose.yml)与对应时间窗的脱敏日志。不要打印完整容器环境或展开配置。
- 宿主离线先核对本机登录、设备归属、Host v1 注册、连接代次与引擎就绪状态；消息不同步查 `skiff-notification` 和 SSE。网关健康不能证明设备执行或通知送达。
- Core 的数据库备份不包含派派的本地主本。迁移前停止对应桌面或无头 Server，按账号备份整个宿主状态目录，保护凭据和工作文件夹授权；恢复时核对网关、账号、节点、宿主代次和派派目录完整性（包括隐藏文件），只启用一份可写主本。扩展配置与[受信签发](server/README.md#受信托管宿主可选)分开验证。
- 记录环境、版本、运行 ID、差异、备份引用、预期与实测、遗留风险。另获授权后按 [TESTING.md](TESTING.md) 验证受影响旅程，分列部署与业务结论。

# 派派协作（PaiCo）· 自托管发布与恢复

[环境与手册](ops/index.md) · [凭据、签名与构建](ops/shared/standards.md) · [只读排障](ops/runbooks/diagnose.md)

以下是仓内自托管 Compose 示例，命令从对应版本的仓库根运行。先核环境、实例、账号、时间窗、费用和负责人。只读、写入、停机、回退、分发和业务验收分别授权；目标不清或恢复未演练就停。凭据由受控环境提供，本地只放 `.ops.local/`（0700），脱敏记录进 `ops/.runs/<ID>/`。

## 发布

- 按[首次准备](deploy/dev/README.md#首次准备)核证书、持久卷、身份、回调及私密目录。冻结新旧提交、镜像摘要、配置、网关合同与挂载源，核对[漂移](ops/shared/standards.md#四维漂移判据)。停写排空，留一致备份并在隔离环境试恢复。
- 仅在核准的原生 amd64 自托管主机，整栈发布用 `./deploy/dev/up.sh`。它会构建、初始化、清孤立容器并重建网关和边缘。单服务升级走[定向手册](ops/runbooks/deploy.md)，Core 和网关合同配套切换。
- 后续命令沿用脚本的项目名和私密目录，先确认 Docker 上下文及项目只含本次授权对象：

```sh
export SKIFF_SECRETS_DIR="${SKIFF_SECRETS_DIR:-$HOME/services/skiff/secrets}"
dc() (unset SKIFF_PUBLIC_ORIGIN; docker compose -p skiff-dev -f deploy/dev/docker-compose.yml --env-file "$SKIFF_SECRETS_DIR/.env" "$@")
dc ps
```

## 健康检查

执行 `python3 deploy/verify_gateway_contract.py "$(dc ps -q skiff-server)" "$(dc ps -q gateway)"` 核运行合同。设 `ORIGIN` 为已核准的公开源站，从独立客户端匿名探测，不跟随跳转：

```sh
for path in / /__gateway/readyz /operations/; do
  curl -sS -o /dev/null -w '%{http_code}\n' "${ORIGIN:?}$path"
done
```

应依次为 200、200、404，后台拒绝不缓存。核真实版本、边缘回源、通知与关键业务；完整观察窗内错误率和延迟都在预定预算内才扩量。身份异常、502、重启、数据漂移、超时或证据中断立即停止扩量并通知负责人。

## 一键停机

获准后摘流、排空并暂停外部写入者，执行 `dc stop` 停整个目标栈，保留卷。用 `dc ps --status running` 确认无运行服务，另核入口已断流、宿主在途任务和后台写入已停。任何残留先定位，不删卷。

## 回滚

优先退流量。确认旧版可读现有数据后，在上一可用版本目录恢复配套配置、合同、镜像标签与摘要，核对原项目和原卷，执行 `dc up -d --no-build --force-recreate --wait`。重做健康检查与业务对账后逐步放流。不兼容或旧镜像不齐时保持隔离，按[恢复手册](ops/runbooks/rollback.md)处理。

## 数据补救

停写并封存当前库卷、增量和脱敏审计证据。按时间、账号和任务圈定误写，未提交事务回滚；已提交的先在隔离库恢复误写前备份，逐笔核对合法新增与外部副作用。按[单基线手册](ops/runbooks/database.md)复核摘要，另获批准后补偿或切换一致库卷。复核消息、任务、文件引用、用量与通知，确认单主、差异可解释才恢复写入。发布后另按[环境清单](tests/index.md)验收。

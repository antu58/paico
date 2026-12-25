# dev · 自托管候选

[运维总索引](../index.md) · [公共标准](../shared/standards.md) · [部署声明](../../deploy/dev/README.md)

示例 `https://paico.example.com` 必须替换。默认 Linux amd64、`skiff-dev`，仅边缘开放 HTTPS 443、8443。`SKIFF_PUBLIC_ORIGIN` 优先于忽略的 `skiff.local.json`，只含 HTTPS 源站和必要端口，不附路径。

允许：获准的只读巡检、窗口内候选切换、另获授权的专用账号联调。

禁止：以首次初始化覆盖存量站点、盲跑整栈、跨账号写入、压测或故障注入。受保护主账号只能只读核验，不重登、不重新领取。

## 预检与漂移

- [只读核验] 确认主机身份、TLS、原始 Host、公开端口和回调；NAT 后站内跳转不丢公开端口，未知域名拒绝，匿名管理页直接 404、不缓存。
- [只读核验] [公开 Compose](../../deploy/dev/docker-compose.yml) 共 18 项，11 个常驻服务均健康且观察窗零重启；事件初始化、身份迁移与初始化、Core 迁移和推送三项共 7 个一次性任务均成功退出。覆盖层或集群按获批清单逐项核对，不把一次性任务算作在线容器。
- [漂移检查] 按[Redis 认证标准](../shared/standards.md#凭据与记录)核运行进程和探针无 `--requirepass` / `-a`；旧实例告警须在获准重建 Redis 并复验后才可关闭。
- [人工必核] 确认无在途任务、备份可恢复且窗口足够，整栈脚本移除孤立容器的范围已逐项批准。
- [漂移检查] 切换前后及回退后按[四维判据](../shared/standards.md#四维漂移判据)核镜像、[合同实检](../runbooks/deploy.md#合同实检)、路由与网络、单基线；K8s 加核 NetworkPolicy 和 mTLS 实效，未批准差异为零。
- [受控变更] 仅在匹配的编排链上按[部署手册](../runbooks/deploy.md)切换，存量库有差异先转[单基线维护](../runbooks/database.md)。

## 恢复与交接

保留原源站、工作目录、镜像、编排覆盖顺序、两份网关挂载和停写点库卷；异常按[回退手册](../runbooks/rollback.md)复原。另获授权后按 [dev 准出](../../tests/environments/dev.md)核业务，部署成功不代表业务通过。

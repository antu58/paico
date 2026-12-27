# 标准部署升级与网关合同核验

[运维总索引](../index.md) · [公共标准](../shared/standards.md) · [local](../environments/local.md) · [dev](../environments/dev.md) · [prod](../environments/prod.md)

## 1. 适用范围与授权前提

明确首次安装或升级、候选摘要、编排链、批次、观察窗、错误率与延迟上限、恢复时限和责任人。构建、渲染、停写、重建和回退分别核授权；只读巡检用[排障手册](diagnose.md)。

## 2. 基线与只读前检

按[公共标准](../shared/standards.md)通过隔离、Redis 和四维门禁。记录各服务实际项目名、工作路径、编排文件顺序、挂载源、镜像 ID、重启数与依赖。存量栈先做下列合同实检，计划外漂移先停。旧 Redis 口令入参仅可在明确授权的窗口重建整改，复核[认证与探针](../shared/standards.md#凭据与记录)通过后再放行。新装须证实空目标、无同名卷，不能跳过候选实检。

首次自托管按[首次准备](../../deploy/dev/README.md#首次准备)核平台源码、证书、独立私密目录、通知和获准的 `IDENTITY_BOOTSTRAP_ADMIN_IDENTIFIER`；用 `python3 -B deploy/dev/render.py --public-clients` 离线比对回调。存量保留原源站、身份、密钥引用和卷。

## 3. 备份与可恢复性核验

排空任务、定时触发与传输，在获准窗口停写。固定旧镜像、源码、编排链、配置、网关合同、库卷与宿主恢复点，核摘要与隔离试恢复。数据库变化先过[单基线手册](database.md)，不能用启动脚本追平旧库。

## 4. 最小受控变更步骤

1. 本机 Buildx 构建并锁定平台摘要。逐链静默校验配置，禁止输出展开值。仅全栈获准且满足[脚本前提](../shared/standards.md#原生脚本登记)时才可选 `./deploy/local/up.sh` 或 `./deploy/dev/up.sh`；它们会构建、初始化、移除孤立容器并重建 Gateway 与边缘，不用于定向提升。
2. 定向切换先停旧 Core。每次 Core 升级（含单服务替换）以同一候选镜像和部署参数在隔离暂存区用 `python3 deploy/dev/render.py --contract`（本机用 `python3 deploy/local/render.py --contract`）导出。核 Gateway 配置和合同两份实际挂载源，配套切换并重建 Gateway；仅替换文件不会刷新已加载清单。
3. 只切换批准的实例，保持流量隔离直到实检通过。K8s 用审批版本和受限批次，迁移单次执行，同库 Core 不重叠。边缘变更先验配置再按授权重载。

## 5. 独立回读与漂移复核

### 合同实检

在已授权部署机，按实际工作目录、项目名、完整编排链和环境引用分别取 `ps -q skiff-server`、`ps -q gateway`。核对为同一批次且各有唯一运行 ID，赋给下列变量。取证中实例变化须重取。

```sh
python3 -B deploy/verify_gateway_contract.py "$CORE_ID" "$GATEWAY_ID"
```

[脚本](../../deploy/verify_gateway_contract.py)通过 Docker exec 重新导出运行 Core，读取 Gateway 容器内 `/etc/skiff/gateway.json` 指向的 `/etc/skiff/runtime-contract.json` 并核组名。含 `manageDeviceTool` 在内，操作键（方法、路径模板、ID）唯一，服务、前缀、上游、去前缀及授权完全匹配。脚本不排除所有多余项，另按完整声明反查新增操作和系统路由。K8s 用经批准的等价只读入口逐实例核对，不能拿宿主文件、条数或 readyz 替代。

### 独立复核

按[入口判据](diagnose.md#入口与交付)从独立客户端核回调和拒绝行为。以实际服务进程的用户和组核挂载可读、必要目录可写。静态站用匿名请求核正文和资源，不能用构建账号读通代替。逐批比对[四维声明](../shared/standards.md#四维漂移判据)、探针、重启数、唯一 Core 锁、初始化退出码和未变实例，覆盖完整观察窗；业务另按环境准出。

## 6. 止损阈值与回退步骤

任一合同不可读或不符、实例异常重启、到期未就绪、错误率或延迟越限、数据异常或证据中断，立即暂停并上报。按已授权[回退预案](rollback.md)恢复上一套镜像与挂载，重做第五节；越权或超时不放流。

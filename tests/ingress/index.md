# 外部连接器与入站边界（ingress）

[总索引](../index.md) · [公共环境](../shared/environment.md) · [测试清单](checklist.md)

覆盖派派名下的飞书、企业微信与双向 Webhook 外部连接器配置、签名入站、信任模式边界（`require_approval` / `bot_judged` / `full_trust`）、同投递防重放、原卡竞答审批、密钥隔离与准入后记忆读写以及仅在真终态向原目标回发安全结论。

## 专属前置

- 编号套件 `I-1`–`I-6` 仅在独占隔离 HTTPS 栈运行（需 `PAICO_E2E_ISOLATED=1` 与在线独占宿主 `PAICO_E2E_HOST`）；`I-4` 需通知 SSE 与投递服务，`I-6` 另需仓库外独立观测器 `PAICO_E2E_EVIDENCE_FILE` 提供 `ingress_counts`。
- 使用合成签名入站请求，严禁以诊断探测替代执行、严禁接入真实外部 IM 群聊或复用个人 Webhook 密钥；本地合成回调映射仅放 `tests/ingress/.local/`。

## 定向入口

#1064 在隔离 PostgreSQL 运行 `go test -race -count=1 ./server -run '^Test(ConnectorTopic|TopicsIngress|ConnectorCannotForwardToOwnerTask|IMTerminalPublication)$'`。创建、编辑和回退由下表连接器页面及各端原生单测覆盖。

Android 预览保存后重开的回归在 `apps/mobile/android` 运行 `./gradlew :app:testDebugUnitTest --tests com.paico.mobile.MilestoneConnectorTest.reopenConnectorKeepsSeededTopic`。

在仓库根目录执行，产物统一归入 `tests/.runs/<ID>/`：

| 行为与脚本 | 命令或入口 | 核验要点 |
| --- | --- | --- |
| 入站编号套件 `I-1`–`I-6` | `python3 tests/run.py api --suite ingress --dry-run`（定义见 `tests/ingress/api/cases.py`，单条如 `--case I-6`） | 覆盖待批隔离、只读边界、拒绝提权、看屏静默与五项计数全零 |
| 连接器管理 UI（Web / 桌面） | `SKIFF_QA_CASE=390-light-zh python3 tests/run.py tests/ingress/ui/member-connectors-browser.audit.cjs` 或 `SKIFF_QA_CASE=light-zh python3 tests/run.py tests/ingress/ui/desktop-member-connectors.audit.cjs` | 核对连接器配置表单、信任模式切换、Webhook 密钥遮蔽与复制 |
| 服务端入站与权限单测 | `go test -race -count=1 ./server -run '^Test(AdmissionDuplicateAndConcurrentDecision\|IMTerminalPublication\|IngressMemoryAndSecretGrants\|IngressGrantRevocation\|ActionBridgeReplay)$'` | 核对入站并发审批、终态回发、外部入口无权操作密钥 403 与策略变更失效 |
| 移动端连接器实拍 | Android `MemberConnectorsUiTest#repeatWebhookCopy` | 核对移动端 Webhook 连续复制提示与遮蔽显示 |

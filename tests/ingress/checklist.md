# 外部连接器与入站边界 · 测试清单

[模块索引与前置](index.md) · [测试总索引](../index.md)

- [自动] #1064 `TestTopicsIsolation`、`TestTopicsIngress`、`TestConnectorCannotForwardToOwnerTask`。外部传输线程与审批、工作台落点分开，主人仍可查看话题。外部请求即使落在主人正在使用的话题，也无权读取主人项目、历史或跨话题投递，不借用主人的任务或派工权限。
- [自动] #1064 `TestConnectorTopic` 验连接器创建、回读、编辑、清空、重投和失效回退。实发合成飞书、企业微信、签名 Webhook，核对原审批卡、实际任务和回复。拒绝跨派、跨账号、外部线程、主会话 ID 和非活跃话题，切换落点不改变在途请求。`TestIMDurableBurstAndDelivery`、`TestIMCannotUseCrossSessionWorkerTools`、`TestRevokedAdmissionCleanup` 复核主会话里多请求分别审批、问题卡等回复、撤销一笔不清掉其他待处理。

本清单覆盖外部连接器入站守门红线、审批隔离、防重放与连接器配置界面。

- [自动] `tests/ingress/api/cases.py` 经 `python3 tests/run.py api --case I-1` 与 `--case I-6`（需 `ingress_counts` 独立观测证据）验证 `require_approval` 同签名重投只产唯一原卡，拒绝前后模型/工具/记忆写/设备/外发五项计数全为零。
- [自动] `tests/ingress/api/cases.py` 经 `python3 tests/run.py api --case I-2` 与 `--case I-3` 验证 `bot_judged` 签名入站可处理并写入长期记忆，Webhook 与未验证来源拒绝提权为 `full_trust`。
- [自动] `tests/ingress/api/cases.py` 经 `python3 tests/run.py api --case I-4` 与 `--case I-5` 验证看屏静默与空闲恢复 `notice.ready`，以及退役的 `event-subscriptions` 路由返回 404。
- [自动] `TestAdmissionDuplicateAndConcurrentDecision` 与 `TestIMTerminalPublication` 验证原卡并发审批仅生效一次、仅在任务真终态向仍有效的原目标回发安全结论。
- [自动] `TestIngressMemoryAndSecretGrants` 与 `TestIngressGrantRevocation` 验证 IM 与 Webhook 不授予密钥操作或挂载权（403），策略或目标变化后旧授权立即失效。
- [实拍复核] `tests/ingress/ui/member-connectors-browser.audit.cjs` 与 `tests/ingress/ui/desktop-member-connectors.audit.cjs` 核对 Chrome 与 Electron 下连接器创建、禁用、信任模式选项与密钥一次性展示。
- [实拍复核][Android][local] `MemberConnectorsUiTest#repeatWebhookCopy` 核对移动端连续复制 Webhook 信息仅显示一条提示且不泄漏历史凭据。
- [人工必核] 在隔离环境确认任何受限外部来源（未绑定 IM、变更后凭据或修改后的 Webhook 目标）均默认拒绝，不会沿用旧授权或借子工作提权。

- [自动] #1064 Android `MilestoneConnectorTest.reopenConnectorKeepsSeededTopic` 绑定预置话题后刷新工作台，用已保存的入口 ID 回读活跃话题名称。
- [实拍复核] #1064 `tests/ingress/ui/member-connectors-browser.audit.cjs`、`tests/ingress/ui/desktop-member-connectors.audit.cjs`。Web / Electron、iOS、Android 在创建和编辑连接器时核「默认入口」，主会话默认、仅本派进行中话题可选、保存后重开、可改回主会话。目标归档或删除后提示已恢复主会话并可重选。收到外部消息时当前页不跳转，原审批与外发目标不变。

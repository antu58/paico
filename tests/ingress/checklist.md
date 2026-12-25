# 外部连接器与入站边界 · 测试清单

[模块索引与前置](index.md) · [测试总索引](../index.md)

- [自动] `TestTopicsIsolation`：连接器、Webhook、外部准入会话不进入话题，外部来源和跨主人不得提议、互读或投递，内部非主会话不得提议。

本清单覆盖外部连接器入站守门红线、审批隔离、防重放与连接器配置界面。

- [自动] `tests/ingress/api/cases.py` 经 `python3 tests/run.py api --case I-1` 与 `--case I-6`（需 `ingress_counts` 独立观测证据）验证 `require_approval` 同签名重投只产唯一原卡，拒绝前后模型/工具/记忆写/设备/外发五项计数全为零。
- [自动] `tests/ingress/api/cases.py` 经 `python3 tests/run.py api --case I-2` 与 `--case I-3` 验证 `bot_judged` 签名入站可处理但长期记忆只读，Webhook 与未验证来源拒绝提权为 `full_trust`。
- [自动] `tests/ingress/api/cases.py` 经 `python3 tests/run.py api --case I-4` 与 `--case I-5` 验证看屏静默与空闲恢复 `notice.ready`，以及退役的 `event-subscriptions` 路由返回 404。
- [自动] `TestAdmissionDuplicateAndConcurrentDecision` 与 `TestIMTerminalPublication` 验证原卡并发审批仅生效一次、仅在任务真终态向仍有效的原目标回发安全结论。
- [自动] `TestIngressMemoryAndSecretGrants` 与 `TestIngressGrantRevocation` 验证 IM 与 Webhook 不授予密钥操作或挂载权（403），策略或目标变化后旧授权立即失效。
- [实拍复核] `tests/ingress/ui/member-connectors-browser.audit.cjs` 与 `tests/ingress/ui/desktop-member-connectors.audit.cjs` 核对 Chrome 与 Electron 下连接器创建、禁用、信任模式选项与密钥一次性展示。
- [实拍复核][Android][local] `MemberConnectorsUiTest#repeatWebhookCopy` 核对移动端连续复制 Webhook 信息仅显示一条提示且不泄漏历史凭据。
- [人工必核] 在隔离环境确认任何受限外部来源（未绑定 IM、变更后凭据或修改后的 Webhook 目标）均默认拒绝，不会沿用旧授权或借子工作提权。

- [人工必核] 分别打开话题时模拟飞书、企微和 Webhook 入站，主会话保留来源与原卡，话题列表无外部独立会话，当前页不跳转，原审批与外发目标不变。Webhook 设置不再提供「每次新建」入口，编辑其他字段不主动改写已有会话模式。

# 架构错题本

[返回系统全景](../../ARCHITECTURE.md) · 按改动范围选读；编号在本仓唯一，跨仓按主题核对。

- [对话与实时同步](chat-and-streaming.md)
- [记忆与上下文](memory-and-context.md)
- [任务与多派协作](tasks-and-collaboration.md)
- [设备与云端执行](devices-and-cloud.md)
- [外部入口与密钥安全](ingress-and-security.md)
- [双仓装配与平台快照](platform-and-release.md)

合流时保留共享源 AL-034。以下同号规则只改编号，原文与回放不变。

- [裁决 c79e67ae1eb9:AL-034](../../arch/reviews/shared-sources.md) 空画布发送改为 AL-035。
- [裁决 8b50f9349e32:AL-034](../../arch/reviews/shared-sources.md) 周期汇报改为 AL-036。
- [裁决 a34a71e7ca01:AL-034](../../arch/reviews/shared-sources.md) 托管执行改为 AL-037。

## 评审触发条件

新增字段、跨端状态或提示词先核生产者、权威落点与实际消费；可逆小修直接选测。协议、不可逆操作与重大跨模块改动先写[一页评审](../../arch/reviews/native-host.md)，核不做、原生替代、失败与恢复。跨派正文与附件授权见[长文评审](../../arch/reviews/long-text.md)。与红线冲突先请负责人裁决；拆旧或拦截后按新编号补记。

## 合流裁决

合流 #1024 保留本机代理的 AL-039。其余同号规则只调整编号和相对链接。

- [裁决 ab0065e0f5fe:AL-039](../../arch/reviews/chat-pull.md) 按需上下文与工具进度改为 AL-041。
- [裁决 70c7a869b916:AL-039](../../arch/reviews/topic-split.md) 拆题归属与附件改为 AL-042。

<details>
<summary>逐条核对 #976 合流前的编号、含义和证据</summary>

[规则对照和复现依据](../../arch/reviews/release-976.md)

[裁决 60029d01bb04:AL-001](../../arch/reviews/release-976.md)

[裁决 60029d01bb04:AL-002](../../arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-003](../../arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-003](../../arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-003](../../arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-003](../../arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-003](../../arch/reviews/release-976.md) · [裁决 8664181030b5:AL-003](../../arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-003](../../arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-003](../../arch/reviews/release-976.md) · [裁决 e2a76e488191:AL-003](../../arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-003](../../arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-003](../../arch/reviews/release-976.md) · [裁决 9cef703c7da7:AL-003](../../arch/reviews/release-976.md) · [裁决 a9b926bccc71:AL-003](../../arch/reviews/release-976.md) · [裁决 109c9717e59a:AL-003](../../arch/reviews/release-976.md) · [裁决 4d0dcbca512c:AL-003](../../arch/reviews/release-976.md) · [裁决 c46cf78b8312:AL-003](../../arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-003](../../arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-003](../../arch/reviews/release-976.md) · [裁决 e050522c32d6:AL-003](../../arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-003](../../arch/reviews/release-976.md)

[裁决 60029d01bb04:AL-004](../../arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-007](../../arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-007](../../arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-007](../../arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-007](../../arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-007](../../arch/reviews/release-976.md) · [裁决 8664181030b5:AL-007](../../arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-007](../../arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-007](../../arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-007](../../arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-007](../../arch/reviews/release-976.md) · [裁决 109c9717e59a:AL-007](../../arch/reviews/release-976.md) · [裁决 4d0dcbca512c:AL-007](../../arch/reviews/release-976.md) · [裁决 c46cf78b8312:AL-007](../../arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-007](../../arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-007](../../arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-007](../../arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-008](../../arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-008](../../arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-008](../../arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-008](../../arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-008](../../arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-008](../../arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-008](../../arch/reviews/release-976.md) · [裁决 e2a76e488191:AL-008](../../arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-008](../../arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-008](../../arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-008](../../arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-008](../../arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-008](../../arch/reviews/release-976.md)

[裁决 c8f55e275e14:AL-017](../../arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-017](../../arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-017](../../arch/reviews/release-976.md)

[裁决 c8f55e275e14:AL-018](../../arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-018](../../arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-018](../../arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-025](../../arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-025](../../arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-025](../../arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-025](../../arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-025](../../arch/reviews/release-976.md) · [裁决 8664181030b5:AL-025](../../arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-025](../../arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-025](../../arch/reviews/release-976.md) · [裁决 e2a76e488191:AL-025](../../arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-025](../../arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-025](../../arch/reviews/release-976.md) · [裁决 9cef703c7da7:AL-025](../../arch/reviews/release-976.md) · [裁决 a9b926bccc71:AL-025](../../arch/reviews/release-976.md) · [裁决 109c9717e59a:AL-025](../../arch/reviews/release-976.md) · [裁决 4d0dcbca512c:AL-025](../../arch/reviews/release-976.md) · [裁决 c46cf78b8312:AL-025](../../arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-025](../../arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-025](../../arch/reviews/release-976.md) · [裁决 e050522c32d6:AL-025](../../arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-025](../../arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-026](../../arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-026](../../arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-026](../../arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-026](../../arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-026](../../arch/reviews/release-976.md) · [裁决 8664181030b5:AL-026](../../arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-026](../../arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-026](../../arch/reviews/release-976.md) · [裁决 e2a76e488191:AL-026](../../arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-026](../../arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-026](../../arch/reviews/release-976.md) · [裁决 9cef703c7da7:AL-026](../../arch/reviews/release-976.md) · [裁决 a9b926bccc71:AL-026](../../arch/reviews/release-976.md) · [裁决 109c9717e59a:AL-026](../../arch/reviews/release-976.md) · [裁决 4d0dcbca512c:AL-026](../../arch/reviews/release-976.md) · [裁决 c46cf78b8312:AL-026](../../arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-026](../../arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-026](../../arch/reviews/release-976.md) · [裁决 e050522c32d6:AL-026](../../arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-026](../../arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-027](../../arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-027](../../arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-027](../../arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-027](../../arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-027](../../arch/reviews/release-976.md) · [裁决 8664181030b5:AL-027](../../arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-027](../../arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-027](../../arch/reviews/release-976.md) · [裁决 e2a76e488191:AL-027](../../arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-027](../../arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-027](../../arch/reviews/release-976.md) · [裁决 109c9717e59a:AL-027](../../arch/reviews/release-976.md) · [裁决 4d0dcbca512c:AL-027](../../arch/reviews/release-976.md) · [裁决 c46cf78b8312:AL-027](../../arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-027](../../arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-027](../../arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-027](../../arch/reviews/release-976.md)

[裁决 c8f55e275e14:AL-029](../../arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-029](../../arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-029](../../arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-029](../../arch/reviews/release-976.md)

</details>

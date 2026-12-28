# 模块边界

[架构信条与错题本](../ARCHITECTURE.md) · [分域回归](../tests/index.md)

## 准入与授权

- **入口**：IM 和 Webhook 按 [`connectors.trust_mode` 与入站策略版本](../docs/okf/integrations/连接器与飞书机器人.md#入口信任)裁决。默认 `require_approval`，待批不执行；`bot_judged` 可处理或提问，不得任意外发或借子工作提权；`full_trust` 仅限已验证的本人独占私聊。未知受限来源默认拒绝，诊断不执行。仅在原请求真正终态时向仍有效的原目标回发安全结论。
- **执行**：主人直发与已准入工作在授权内直接执行，主人名下在线就绪设备默认可用。保留账号归属、显式禁用、系统权限、物理外发目标绑定和破坏性配置确认。准入、密钥授权和外发分别裁决。
- **工具**：Core 用[同一策略 `policyMatrix` 签发和复核 `allowed_tools`](../docs/okf/services/云端大脑与调度服务.md#对话式工作台配置与自治)。实时审批只对原请求有效，[`full_auto` 不绕过业务确认](../runtime/bot-runtime/README.md#交互审批)。派派不得用 `set_device_defaults` 覆盖执行配置。工具须自述输入、权限、输出与副作用；派派和 Worker 提示词不注入密钥值、固定步骤或话术。面向用户和派派称「设备执行」「云电脑」「个人云空间」，不暴露内部执行单元名。
- **记忆**：主人在对话中要求记住、查找、更正或忘掉；准入后统一读写[本派派长期记忆](../runtime/bot-runtime/README.md#个人记忆)，不按来源或轮次降权。偏好不扩大权限，只同步已提交版本，不探测外部 CLI 私有转录。信息页[只显示最后更新时间](../docs/okf/data-models/个人工作台与任务模型.md#派派个人记忆)。
- **密钥**：主人通过[在线设备详情或 API](../docs/okf/services/密钥库与设备注入.md#主人接口)新建环境变量。只有本人在工作台主动直贴并要求 [`secrets.save`](../docs/okf/services/密钥库与设备注入.md#派派与设备执行) 时，才可在指定设备新建本派派专用变量。直贴进入原消息和当轮模型输入，保存时隐藏来源。长期记忆只记代号；设备按 `secret_refs` 本机注入，原值不回流模型、不写入持久作业。IM 和 Webhook 不授予密钥操作或挂载权。

## 任务与同步

- [任务与动态](../docs/okf/data-models/个人工作台与任务模型.md#任务与动态)以 `items` 为准。任务写工具仅供主人直发与受控内部轮次，派派只更新自己的任务。[定向来信](../docs/okf/data-models/Bot协作与节点执行.md#任务卡与路由)优先按 `target_task_id` 路由，外部来源不得提权。单次设备执行或协作完成不自动结束显式父任务，主人结项不隐式停止设备进程。
- [工作台](../docs/okf/services/工作台事件广播与通知服务.md#局部同步与短离线对账)用独立 `tasks` 域同步未完成任务，历史按需查询。客户端展示 `tasks[].activities`，以会话 `needs_you` 汇总待办，按[原卡](../server/README.md#会话决策)的 `task_id + activity_id` 提交决定。
- [系统提醒](../docs/okf/services/工作台事件广播与通知服务.md#离线消息推送)只认服务端 `notification_intents`。待决原卡与主人可见的重要结果同轮合并，卡优先，纯卡允许空正文；按 `notice_id` 去重。仅实际查看目标会话时静默（Web/桌面还须 60 秒内真人活跃），两分钟仍待决的静默卡只补推手机一次。其他变化走 SSE。连接就绪、恢复前台或收到事件时按需补同步。
- 四端按差异同步[系统时区](../docs/okf/data-models/个人工作台与任务模型.md#用户资料与自定义头像)，`profile.updated` 只触发回读。设置不提供个人对话模型或手动时区入口。

## 设备与云电脑

- **实体设备**独立登录，零引擎也可上线。Codex、Agy、Claude Code 和 Gemini CLI 只用[本机托管版本](../node-runner/README.md#本机托管工具箱)，其余适配器按设备配置和探测启用。客户端不得合成引擎、代理推理或注入供应商密钥。[原生执行](../node-runner/README.md#本机原生执行)与受限对话、云端容器隔离，文件外发单独授权。
- **云电脑**只展示个人云空间、智能体（每次只写一个 `agent` 动作）和 GitHub 等按设备授权的第三方工具，不调用实体机托管 CLI、探测或智能体写接口。账号级远程 MCP 与技能同级，宽屏走主导航，手机走「我的 → 扩展」，不依赖云节点。
- **托管选模**：开源与商业共用服务提供商池。OAuth、API Key、系统对话与执行默认及套餐额度仅由管理员在 `/operations/` 管理，普通用户接口不返回云端额度或凭据。[托管对话](../server/README.md#受信托管宿主可选)优先取单派派「信息」中的设置，否则取平台默认；清空 `chat` 即恢复继承。执行只用本人启用的就绪来源，首次可继承平台默认，显式全关后新任务不得回落；会话仅记录实际选择。Google 登录用 Agy，其他 OAuth 和全部 Key 用原生 Pi，授权仅驻留单作业内存，不下发刷新票。

## 云空间配额

启用统一配额表的部署由 `skiff-server` 统一核算派派和 Worker 占用、协调短写租约并发布 `cloud_storage.updated`。仅首次初始化 `platform_settings.default_cloud_storage_quota_bytes` 时读取 `SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES`，默认 5 GiB（5368709120 字节），范围 64 MiB 至 10 TiB。重启或修改环境变量不覆盖已保存值。

管理员在 `/operations/#skiff-cloud-storage-panel` 调整默认容量或单用户覆盖。单用户调容和恢复默认时，目标容量均须严格大于该用户已用空间。下调全局默认不删除文件，超额用户可先释放空间。

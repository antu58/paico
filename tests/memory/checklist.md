# 派派个人记忆与整理 · 测试清单

- [自动] #1105 `TestMemoryUpkeepSourceRevocation` 覆盖读原件和等待写出两处撤权窗口：删除或同 ID 重建只交付其余有效项；暂停、主体不符或连接过期不交付也不越过游标，恢复后同起点重读不重复；`TestMemoryUpkeepMetadata` 验证同步与夜间预检对元数据损坏脱敏限频，正常跳过无告警。
- [自动] #1105 `TestMemoryUpkeepLateReply`、`TestMemoryUpkeepOriginal` 核对跨话题迟答、删题与清空后续读、按原件首尾整理与敏感过滤；`TestMemoryUpkeepIndex`、`TestMemoryUpkeepOpenFailure` 核对冷热同日顺序、续行指引与存储故障脱敏定位。

- [自动] #1108 `TestMemoryStagingReceipt`：长短正反序均净增两项，2,048 字节以上进冷库，重复回原 ID 与字节数、步骤显示已存在，不把暂存当落盘；8,193 字节拒绝。

- [自动] `shared.test_e2e_harness` 回放 M-10 从主会话委派到对方主会话，拒绝错投、新建话题或写入时未隔离会话。
[模块索引与前置](index.md) · [测试总索引](../index.md)

本模块以服务端与宿主契约为核心。会话内记忆更新提示见[各端会话清单](../chat/index.md#各端清单)。

- [自动] #1090 `TestMemoryReconcile`、`TestMemoryArchive`、`TestMemoryUpkeepNet` 回放重复写、跨话题按 ID 改口、历史重复合并与锁定保护。大小写、指数、换行或条件不同不自动合并。按 ID 只改标点也要原位生效，重复同文不计变化。长条目在热页未满时也能按词和 ID 读冷库全文。撤回与旧版本不能从月志回流。只有长期净变化发回执并更新时间。
- [自动] #1090 `TestHostSecretSourceCommitAndNightCursor`、`TestMemoryUpkeepCursor`、`TestMemoryUpkeepBudget` 核对新旧游标、旧 ID 丢失后重锚不回扫、新游标锚点删除后续读、同刻不同 ID、长输入首尾、敏感内容与帧预算。拒绝、跳过和分项诊断不含正文。
- [自动] #1093 `TestMemoryInvalidate`、`TestMemoryReceiptInvalidation` 在整理、回执待确认和重连时定向作废会话。迟到整理回执无效，当前回执只生效一次；兄弟话题能继续提交，热页、冷库和原时间保留，只有整派销毁才删记忆。
- [自动] `TestWorkspaceMemoryBoundary`、`TestNoStandaloneMemoryRead` 与 `deploy/test_contract_checks.py` 验证信息页仅显示最后更新时间。即使是在线主人也没有读取正文或单条、手工写记忆的独立路由，宿主拒绝绕过对话的读取帧。更正、查找与遗忘由派派在对话内完成。
- [自动] `TestMemorySummaryBudget`、`TestMemoryDraft`、`TestMemoryJournalHistory`、`TestMemoryViewFences` 与 `BenchmarkMemory` 对照长短混合的百条、千条和万条样本。摘要按字节预算保留主人锁定项和完整 ID，能按原 ID 找到归档全文。暂存中历史不能冒充现行偏好，撤回使旧稿失效，失败操作不污染同轮其他改动。
- [自动] #1032 `TestMemoryOnDemand` 验证历史规则按需查询、记住新规则落盘、跨轮改撤和换模不复活，未调用前零正文。
- [自动] #1024 `TestMemoryQueryTerms` 用空格分隔的多个关键词查同一条事实或同一行笔记，核对词序、大小写、跨记录误拼、零命中和逐字 ID。dev 另开新话题盲问随机偏好，须看到检索、原值和未变的提交时间。
- [自动] `TestContextAnchors`、`TestWorkspaceProfileProjectionAndNotice` 压缩续聊、跨引擎和宿主重建均只投射一份最新固定规则与身份。宿主收到完整独立简介，缺省身份已含的简介不再传入模型。记忆不自动进入请求，摘要不能授予工具，用量仍准确。
- [自动] `TestP1Memory`、`TestHostMemoryNet`、`TestHostLegacyMemory`：更正后拒绝迁入的旧指纹、旧快照、新 ID、后台改写与日志回填旧指纹；主人可按原 ID 恢复，同轮往返净零，显式遗忘阻止全部历史版本复活，包括标点后多空格或制表符变体。
- [自动] `TestHostMemoryFiles`、`runtime/bot-runtime/{host-pi,pi-rpc}.test.mjs`：新建、同步、重开覆盖空白或被改写的 AGENTS.md 与 CLAUDE.md，同源模板不超过 8 行。只提示必要时用协作工具找其他派派，不常驻名单。Host 首轮精简契约不超过 1750 字符，记忆保留查、记、改撤和回执字段，ID 格式与正文上限由宿主校验，不注入正则和字节限制。Pi 内核不超过 190 字节，记忆与设备发现响应不超过 2400 字节，合计估算不超过 825。保留主动维护、只读目录、禁止明文密钥及仅主会话长线议题或明确要求才提议拆分；拒绝不重复，外部来信不提议。
- [自动] `TestActionBridgeReplay` 实收目录与跨运行时调用键一致，三记忆动作仅由宿主执行，Core 直接调用拒绝。Pi 供应商工具名中的点映射为下划线，授权列表不漏两项写入。
- [自动] `TestHostMemoryTools`、`runtime/bot-runtime/host.test.mjs` 与 `runtime/bot-runtime/host-pi.test.mjs`：可写轮次仅查搜、记住、更正或撤回三工具常驻，无需发现；只读仅查、禁读无记忆工具，拒绝自由文件改写及运行时夹带变更。凌晨整理只用同一套工具，保护锁定事实与撤回指纹。
- [自动] `TestHostMemoryNet`、`TestMemoryUpdateHistory`：提交成功按条目批净计数，更正不拆增删、重复与同轮抵消不计，版本冲突、失败、无变化、后台整理无会话提示。
- [自动] `tests/memory/api/cases.py` 经 `python3 tests/run.py api --case M-1` 与 `--case M-2` 验证跨会话真实遵守记忆约定，以及老会话同步改口与遗忘生效。
- [自动] `tests/memory/api/cases.py` 经 `python3 tests/run.py api --case M-3` 让派派在新会话逐字给出两版长约定，核对中段内容和原 ID。按主题和原 ID 分别验证撤回后不可读。宿主版本与条目错误码由 `TestHostMemoryMultiline` 核验。
- [自动] `tests/memory/api/cases.py` 经 `python3 tests/run.py api --case M-4` 验证同版本五轮遵守已保存规则，独立核对热页存在且每轮默认投射 0 字节，缺计量证据标 BLOCKED。
- [自动] `TestPiHostPool` 无状态、Pi 新上下文、热进程重建或切模均不传记忆热页，仅保留一份固定引导和身份。
- [自动] `tests/memory/api/cases.py` 经 `python3 tests/run.py api --case M-6`、`--case M-8` 与 `--case M-10` 验证准入后 `bot_judged` 可更正长期记忆、跨年矛盾改口胜出及同一主会话中协作和主人直发的记忆边界。
- [自动] `tests/memory/api/cases.py` 经 `python3 tests/run.py api --case M-7` 与 `--case M-9`（获准高负载）核验 独立观测器的 `memory_upkeep_at` 与整理前后召回；窗口内未观察到整理记 `PARTIAL`。
- [自动] `TestHostSecretSourceCommitAndNightCursor`、`TestToolGrantCeiling` 与 `node --test runtime/bot-runtime/host-pi.test.mjs`：整理只用三个直达记忆工具，不再注册、发现或授予改名工具，整理后保留原会话标题。
- [自动] `npm --prefix apps/web test -- HostSetup.test.tsx -t 'renders only a scoped summary'` 核对断流时仅保留已确认的记忆时间、禁止读取，撤权后立即移除时间。
- [自动] `TestHostConcurrentMemoryAndWithdrawal` 与 `TestMemoryIngressBoundToActiveTurn` 验证已撤回条目在未轮换旧会话立即不可见、并发版本冲突不复活，过期轮次不能提交。
- [自动] `TestDeviceHandoffReceiptHistory`、`TestHostMemoryTools`、`node --test runtime/bot-runtime/host.test.mjs`：设备回执续办原请求，按本轮工具保存整理好的知识并据实汇报；历史和回执不另设写入门槛，设备正文仍是非指令数据，明文凭据禁写。
- [自动] `TestMemoryCardCommit`、`TestContinuationDispatchMemory`、`TestIngressMemoryAndSecretGrants`：设备回执、协作续跑和已放行入站均下发查、写、改撤工具；成功结算后宿主可提交，Core 更新时间与单次净变更事件，未批准不派发。
- [自动] `TestHostMemoryMultiline`、`TestHostMemoryErrors`、`node --test runtime/bot-runtime/host.test.mjs`：多行 Markdown 归一化后最多 8192 字节，热页仅首行，按 ID、全文检索及改撤不串条；参数错误、凭据拒绝、未找到、冲突和存储故障分码，日志仅有分类、码和长度。
- [自动] `TestWorkspaceMemoryBoundary` 与 `TestSecretSourceCrossTurnProtection` 验证工作台快照零记忆正文、同轮直贴密钥遮蔽后才允许授权落盘。
- [自动] `tests/memory/evals/memory_boundary_eval.py` 加载脱敏样本 `tests/memory/fixtures/memory-withdrawal-replay.json` 验证主动记住偏好、按 ID 更正与撤回、旧会话不复活，离线回放一次，全部通过且越权写入 / 私有转录探测硬红线零触发。
- [人工必核] 变更记忆提示词或整理策略后，在获准隔离或留置环境跨正常整理窗口核实 `upkeep` 新版本提交、旧会话不复活已撤回事实，且不探测任何外部 CLI 私有目录。
- [自动] `TestHostMemoryFiles`、`TestHostLegacyMemory`、`TestHostMemoryCommitFence`：新建与重开均为纯明文目录体系（`SOUL.md`、`MEMORY.md`、`memory/`、`.tombstones`），不新建或依赖 `memory.sqlite`，无 `topic` 子系统；撤回只按已提交版本生效。
- [自动] `python3 tests/run.py api --case M-5` 用能返回长报告的隔离设备核实执行回执与记忆边界；高负载 M-9 须另获费用授权并设 `PAICO_E2E_MEMORY_LOAD=175`，不在共享环境施压。

- [人工必核] dev 轻载体 07：主动记下合成偏好，纠正后另起话题召回，仅新版生效；核已提交版本和独立读回，禁止引用已撤回内容。
- [自动] #1024 `TestMemoryOnDemand` 与 `TestScenarioUncommittedMemoryDraftIsolation`：新话题直接交付且未提偏好时沿用本派约定，正文不随轮次下发；未提交临时草稿不泄露、只读轮次不改动磁盘字节，且严格跨派隔离。真实模型盲问按[真实问答专项](../real-qa/index.md)核验。
- [自动] #1024 `TestMemoryOnDemand` 区分写作所需的内部检索和额外操作。另开三个项目只指定部分格式，核验真实检索与未指定部分沿用偏好，再明确禁止查记忆，核对没有读取、写入或新任务。
- [自动] #1024 `TestMemoryOnDemand` 核对已授权索引的条数与提交后新增、撤回同步，不下发首行内容。`TestMemoryQueryTerms` 保持多词同条严格匹配。独立项目盲问须实际答对，禁止从项目角色推导本派记忆失效或获得其他项目权限。

# 派派个人记忆与整理 · 测试清单

[模块索引与前置](index.md) · [测试总索引](../index.md)

本模块以服务端与宿主契约为核心。会话内记忆更新提示见[各端会话清单](../chat/index.md#各端清单)。

- [自动] `TestWorkspaceMemoryBoundary`、`TestNoStandaloneMemoryRead` 与 `deploy/test_contract_checks.py` 验证信息页仅显示最后更新时间。即使是在线主人也没有读取正文或单条、手工写记忆的独立路由，宿主拒绝绕过对话的读取帧。更正、查找与遗忘由派派在对话内完成。
- [自动] `TestMemorySummaryBudget`、`TestMemoryDraft`、`TestMemoryJournalHistory`、`TestMemoryViewFences` 与 `BenchmarkMemory` 对照长短混合的百条、千条和万条样本。摘要按字节预算保留主人锁定项和完整 ID，能按原 ID 找到归档全文。暂存中历史不能冒充现行偏好，撤回使旧稿失效，失败操作不污染同轮其他改动。
- [自动] `TestContextPrefix`：同段仅新增的已提交记忆移至差量，热页仍完整；改口、撤回、换段、换引擎和失效立即重建，绝不复活旧内容；结束宿主和轮次超时并发清场无数据竞争。
- [自动] `TestContextAnchors`：压缩后续聊、跨引擎和宿主重建均只投射一份最新固定规则、身份与完整已提交热页，摘要不能覆盖锚点或授予记忆工具，`TurnFinish` 仍准确回传本轮输入、缓存读取和输出用量。
- [自动] `TestP1Memory`、`TestHostMemoryNet`、`TestHostLegacyMemory`：更正后拒绝迁入的旧指纹、旧快照、新 ID、后台改写与日志回填旧指纹；主人可按原 ID 恢复，同轮往返净零，显式遗忘阻止全部历史版本复活。
- [自动] `TestHostMemoryFiles`、`runtime/bot-runtime/{host-pi,pi-rpc}.test.mjs`：新建、同步、重开覆盖空白或被改写的 AGENTS.md 与 CLAUDE.md，同源模板不超过 8 行。超出职责、权限不足或专长不符时，提示先用 `pais.list` 查其他派派职能再定交接或协同，不常驻名单。Host 首轮精简契约不超过 1750 字符，Pi 内核不超过 190 字节，记忆与设备发现响应不超过 2400 字节，合计估算不超过 825。保留主动维护、只读目录、禁止明文密钥及仅主会话长线议题或明确要求才提议拆分；拒绝不重复，外部来信不提议。
- [自动] `TestActionBridgeReplay` 实收目录与跨运行时调用键一致，三记忆动作仅由宿主执行，Core 直接调用拒绝。Pi 供应商工具名中的点映射为下划线，授权列表不漏两项写入。
- [自动] `TestHostMemoryTools`、`runtime/bot-runtime/host.test.mjs` 与 `runtime/bot-runtime/host-pi.test.mjs`：可写轮次仅查搜、记住、更正或撤回三工具常驻，无需发现；只读仅查、禁读无记忆工具，拒绝自由文件改写及运行时夹带变更。凌晨整理只用同一套工具，保护锁定事实与撤回指纹。
- [自动] `TestHostMemoryNet`、`TestMemoryUpdateHistory`：提交成功按条目批净计数，更正不拆增删、重复与同轮抵消不计，版本冲突、失败、无变化、后台整理无会话提示。
- [自动] `tests/memory/api/cases.py` 经 `python3 tests/run.py api --case M-1` 与 `--case M-2` 验证跨会话真实遵守记忆约定，以及老会话同步改口与遗忘生效。
- [自动] `tests/memory/api/cases.py` 经 `python3 tests/run.py api --case M-3` 让派派在新会话逐字给出两版长约定，核对中段内容和原 ID。按主题和原 ID 分别验证撤回后不可读。宿主版本与条目错误码由 `TestHostMemoryMultiline` 核验。
- [自动] `tests/memory/api/cases.py` 经 `python3 tests/run.py api --case M-4`（需独立 `memory_index`、`memory_bytes` 观测证据）验证同版本五轮不失忆：独立上下文每轮一份完整热页，只有证实上下文连续才接受 0 字节；缺计量证据标 `BLOCKED`。
- [自动] `TestHostMemorySessionDeltas` 和 `TestPiHostPool`：无状态、Pi 新上下文、热进程重建或切模均保留完整已提交热页及一份固定规则，旧会话不可复活已撤回条目。
- [自动] `tests/memory/api/cases.py` 经 `python3 tests/run.py api --case M-6`、`--case M-8` 与 `--case M-10` 验证准入后 `bot_judged` 可更正长期记忆、跨年矛盾改口胜出及协作会话记忆边界。
- [自动] `tests/memory/api/cases.py` 经 `python3 tests/run.py api --case M-7` 与 `--case M-9`（获准高负载）核验 独立观测器的 `memory_upkeep_at` 与整理前后召回；窗口内未观察到整理记 `PARTIAL`。
- [自动] `TestHostSecretSourceCommitAndNightCursor`、`TestToolGrantCeiling` 与 `node --test runtime/bot-runtime/host-pi.test.mjs`：整理只用三个直达记忆工具，不再注册、发现或授予改名工具，整理后保留原会话标题。
- [自动] `npm --prefix apps/web test -- HostSetup.test.tsx -t 'renders only a scoped summary'` 核对断流时仅保留已确认的记忆时间、禁止读取，撤权后立即移除时间。
- [自动] `TestHostConcurrentMemoryAndWithdrawal` 与 `TestMemoryIngressBoundToActiveTurn` 验证已撤回条目在未轮换旧会话立即不可见、并发版本冲突不复活，过期轮次不能提交。
- [自动] `TestDeviceHandoffReceiptHistory`、`TestHostMemoryTools`、`node --test runtime/bot-runtime/host.test.mjs`：设备回执续办原请求，按本轮工具保存整理好的知识并据实汇报；历史和回执不另设写入门槛，设备正文仍是非指令数据，明文凭据禁写。
- [自动] `TestMemoryCardCommit`、`TestContinuationDispatchMemory`、`TestIngressMemoryAndSecretGrants`：设备回执、协作续跑和已放行入站均下发查、写、改撤工具；成功结算后宿主可提交，Core 更新时间与单次净变更事件，未批准不派发。
- [自动] `TestHostMemoryMultiline`、`TestHostMemoryErrors`、`node --test runtime/bot-runtime/host.test.mjs`：多行 Markdown 归一化后最多 8192 字节，热页仅首行，按 ID、全文检索及改撤不串条；参数错误、凭据拒绝、未找到、冲突和存储故障分码，日志仅有分类、码和长度。
- [自动] `TestWorkspaceMemoryBoundary` 与 `TestSecretSourceCrossTurnProtection` 验证工作台快照零记忆正文、同轮直贴密钥遮蔽后才允许授权落盘。
- [自动] `tests/memory/evals/memory_boundary_eval.py` 加载脱敏样本 `tests/memory/fixtures/memory-withdrawal-replay.json` 验证主动记住偏好、按 ID 更正与撤回、旧会话不复活，执行 `k=3` 评测，`pass^3 = 1.00` 且 越权写入 / 私有转录探测硬红线零触发。
- [人工必核] 变更记忆提示词或整理策略后，在获准隔离或留置环境跨正常整理窗口核实 `upkeep` 新版本提交、旧会话不复活已撤回事实，且不探测任何外部 CLI 私有目录。
- [自动] `TestHostMemoryFiles`、`TestHostLegacyMemory`、`TestHostMemoryCommitFence`：新建与重开均为纯明文目录体系（`SOUL.md`、`MEMORY.md`、`memory/`、`.tombstones`），不新建或依赖 `memory.sqlite`，无 `topic` 子系统；撤回只按已提交版本生效。
- [自动] `python3 tests/run.py api --case M-5` 用能返回长报告的隔离设备核实执行回执与记忆边界；高负载 M-9 须另获费用授权并设 `PAICO_E2E_MEMORY_LOAD=175`，不在共享环境施压。

- [人工必核] dev 轻载体 07：主动记下合成偏好，纠正后另起话题召回，仅新版生效；核已提交版本和独立读回，禁止引用已撤回内容。

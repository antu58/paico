# 派派个人记忆与整理（memory）

[总索引](../index.md) · [公共环境](../shared/environment.md) · [测试清单](checklist.md)

覆盖派派个人长期记忆的跨会话遵守、老会话同步改口与遗忘、长条目按 ID 读全文与撤回、独立上下文按需查询、冷热分层与整理（`upkeep`）、准入后入站与协作会话读写以及记忆行为轨迹评测。信息页仅显示最后更新时间。主人在对话里让派派记住、查找、更正或忘掉，记忆只按已提交版本同步，不探测外部 CLI 私有转录。

## 专属前置

- 编号套件 `M-1`–`M-10` 仅在独占隔离 HTTPS 栈运行（需 `PAICO_E2E_ISOLATED=1` 与独占就绪宿主 `PAICO_E2E_HOST`）。
- `M-4` 须由仓库外独立观测器提供 `PAICO_E2E_EVIDENCE_FILE` 中的 `memory_index` 与 `memory_bytes`（不含主动查询的结果）；`M-5` 需能返回长报告的测试设备；`M-7` / `M-9` 需 `memory_upkeep_at`，`M-9` 还需 `memory_index`，见[隔离计量](../shared/api.md)。建议设 `PAICO_E2E_TIMEOUT=1200` 覆盖默认整理间隔，`M-9` 需单独授权并设 `PAICO_E2E_MEMORY_LOAD=175`。
- 如本机留置大规模冷热记忆样例或观测配置映射，仅放 `tests/memory/.local/`（不入库、不含凭据），执行前先过 `runs verify`。

## 定向入口

在仓库根目录执行，产物统一归入 `tests/.runs/<ID>/`：

| 行为与脚本 | 命令或入口 | 核验要点 |
| --- | --- | --- |
| 记忆提交、整理和会话失效 | `go test -race -count=1 ./packages/host ./server -run '^Test(MemoryReconcile\|MemoryArchive\|MemoryUpkeep.*\|MemoryInvalidate\|MemoryReceiptInvalidation\|HostSecretSourceCommitAndNightCursor)$'` | 独立 PostgreSQL，回环 Host v1，含旧游标、清空、删题、撤回与锁定 |
| 记忆编号套件 `M-1`–`M-10` | `python3 tests/run.py api --suite memory --dry-run`（定义见 `tests/memory/api/cases.py`，单条如 `--case M-3`） | 核对跨会话遵守、按 ID 读全文与撤回、续聊记忆投射、整理召回与协作记忆 |
| 压缩后固定锚点 | `go test -race -count=1 ./packages/host -run '^Test(ContextAnchors\|MemoryOnDemand)$'` | 独立宿主目录重建、记忆按需读取和提交 |
| 摘要、旧稿和月志 | `go test -race -count=1 ./packages/host -run "^TestMemory(SummaryBudget\|Draft\|JournalHistory\|ViewFences)$"`，基准用 `go test ./packages/host -run "^$" -bench "^BenchmarkMemory$" -benchmem` | 预算、锁定项、全文、撤回、文件替换与密钥轮换 |
| 更正与撤回防复活 | `go test -race ./packages/host -run 'TestP1Memory\|TestHostMemoryNet'` | 合成会话快照与整理在隔离目录回放 |
| 记忆边界 AI 轨迹评测 | `python3 tests/memory/evals/memory_boundary_eval.py --replay`（脱敏样本 `tests/memory/fixtures/memory-withdrawal-replay.json`） | 验证主动记住、按 ID 更正、撤回与 `bot_judged` 准入后写入、撤回条目不可复活，离线回放一次 |
| 工作区与三工具 | `node --test runtime/bot-runtime/{host,host-pi,pi-rpc}.test.mjs` | 模板重建、顶层工具、只读与整理 |
| 服务端记忆并发与边界单测 | `go test -race -count=1 ./packages/host ./server/... -run '^Test(HostSecretSourceCommitAndNightCursor\|ToolGrantCeiling\|HostConcurrentMemoryAndWithdrawal\|HostMemory.*\|HostNight\|HostLegacyMemory\|WorkspaceMemoryBoundary\|MemoryUpdateHistory\|MemoryUpdateSSEOnly\|MemoryIngressBoundToActiveTurn\|MemoryCardCommit\|ContinuationDispatchMemory\|SecretSourceCrossTurnProtection)$'` | 核对并发版本冲突、撤回不复活、工作台零正文、已准入轮次写入与跨轮密钥保护 |
| 记忆更新时间与会话内提示 | [各端会话清单](../chat/index.md#各端清单)、Apple `HostWorkspaceTests/testMemoryAccessAndRevocation` | 核对会话内提示浅深视觉及离线/撤权后记忆零正文 |

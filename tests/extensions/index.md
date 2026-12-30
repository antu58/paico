# 技能资产与账号级远程 MCP（extensions）

隔离 PostgreSQL 运行 `go test -race -count=1 ./server -run '^TestWorkerRoundTrips$'`，同一批派工固定最新技能版本、内容摘要及引用，排除内置、已删、未挂载和仅对话技能。

[总索引](../index.md) · [公共环境](../shared/environment.md) · [界面定点选测](../shared/environment.md#界面定点选测) · [测试清单](checklist.md)

覆盖三层技能资产（内部技能、平台推荐技能、个人副本）、派派技能挂载与原会话热换版、节点只读技能缓存，以及账号级远程 MCP 服务注册、刷新、停用、删除、工具发现分页、结果容量与独立账本反证。账号级远程 MCP 与技能同级（宽屏主导航、手机「我的 → 扩展」），不依赖云节点。

## 专属前置

- 编号套件 `SK-1` 仅在独占隔离 HTTPS 栈运行（需 `PAICO_E2E_ISOLATED=1` 与在线独占宿主 `PAICO_E2E_HOST`）。
- 真实问答 `MCP-1` 另需经批准的独占公网 HTTPS 测试端点 `PAICO_DRAW_URL`（有效证书、禁止重定向）、内存注入 `PAICO_DRAW_KEY`（至少 32 位）、只读同步空账本 `PAICO_DRAW_LEDGER` 及独立观测器 `PAICO_E2E_EVIDENCE_FILE`；严禁为验收放宽内网防护或证书校验。
- 本机协议单测 `api/test_draw.py` 与 `tests/fixtures/mcp/draw.py` 全程在回环随机端口离线运行，不触网。本地 MCP 沙箱端点映射（不含密钥值）可存放在 `tests/extensions/.local/`。

## 定向入口

在仓库根目录执行，产物统一归入 `tests/.runs/<ID>/`：

| 行为与脚本 | 命令或入口 | 核验要点 |
| --- | --- | --- |
| 技能与 MCP 编号套件 | `python3 tests/run.py api --suite skills --dry-run`（`tests/extensions/api/skills_cases.py`）与 `--suite mcp --dry-run`（`tests/extensions/api/mcp_cases.py`） | 核对 `SK-1` 换版/卸载无泄漏、`MCP-1` 单次随机回执与停用后 404 |
| MCP 协议与账本离线单测 | `(cd tests && python3 -B -m unittest extensions.api.test_draw -v)`（夹具 `tests/fixtures/mcp/draw.py`） | 校验握手、工具列表、短窗口单次调用、错授权 401 与未尝试拒绝反例 |
| MCP 与技能界面实拍 | `python3 tests/run.py tests/extensions/ui/mcp-browser.audit.cjs chrome dark refresh`、`tests/extensions/ui/skills-browser.audit.cjs`、`tests/extensions/ui/skill-detail-browser.audit.cjs`、`tests/extensions/ui/member-skills-browser.audit.cjs`、`tests/extensions/ui/skill-cache-browser.audit.cjs` | 覆盖 MCP 空态/本机地址拒绝/刷新保旧/删除确认、技能列表与缓存状态 |
| 官方推荐技能 | `make check-skills`；扩展选测 `go test -race -count=1 ./server -run 'Skill\|Recommended\|DesignSeed\|Tag\|PaiBootstrapAndCleanup'` | 独立库，核对双语目录、工程三件套、旧种子升级和退场、个人副本与标签检索 |
| 服务端与运行时原生单测 | `go test -race -count=1 ./server ./node-runner -run '^Test(OwnerSkillActions\|PlatformSkillsIsolationAndCopy\|SkillReferenceCache\|MCPResourceAndActions\|ToolGrantCeiling)$'` 与 `node --test runtime/bot-runtime/host-pi.test.mjs` | 覆盖技能三层隔离与拷贝、节点只读缓存、跨账号 MCP 保护与 Host 动作发现 |
| Web 与移动端原生入口 | `npm --prefix apps/web test -- McpPage.test.tsx`、Apple `MCPServersUITests/testManagement`、Android `McpUiTest` | 覆盖 MCP 失败重试、空态单新增入口、宽屏分栏与手机返回「我的」 |
| 首派与个人技能 | `go test -count=1 ./server -run '^TestPaiBootstrapAndCleanup$'` | 独立库，新建、空目录、重启和清理 |

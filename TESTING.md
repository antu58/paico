# 派派协作测试

从仓库根目录执行。先看差异和调用方，列出 **变更 → 受影响行为与风险 → 最小可靠用例和断言**。分组只用来找入口，按需打开对应小节或脚本，不按模块数决定测试量。单条足够就只跑该条。

- 改共享依赖、鉴权、协议或数据模型，沿调用链补测兼容、拒绝、恢复和关键旅程。例如改权限对照主人与受限入站（I-2）；改 SSE 在受影响端各抽一条保存 → 同步 → 重开。
- 范围不清就说明疑点，补查调用方和契约再选测，列出剩余风险。真实线上或集成 Bug 必须[追加独立编号](tests/api/README.md#追加回归条款)，确认修前失败、修后通过，不重排旧编号。

## 预检与补齐

- 只查所选用例需要的版本、服务、设备、样例与授权是否就绪。实跑独占可丢弃的隔离栈和专用账号，串行执行；不碰共享 dev、生产、个人会话、真实密钥或业务回调。开户、外访、写入、模型费用另获授权。
- 编号接口按[隔离实跑](tests/api/README.md#隔离实跑)确认 HTTPS 网关 `/__gateway/readyz` 就绪、仓库外授权文件和双引擎可用，再设 `PAICO_E2E_ISOLATED=1`。按编号核对[整理、计量与设备条件](tests/api/README.md#怎样读成绩单)。UI 用独立存储，确认驱动、构建与截图能力。
- 条件不足时，**主动一次列出缺口、受阻用例和推荐补法**，只询问必要信息或授权，敏感值由用户安全注入，不索取或展示。必测项保留 `BLOCKED`，独立项继续；补齐后复检并补跑原项。

## 常用命令

[项目入口](tests/run.py)需 Python 3.9+。以下只查范围和契约，不访问业务服务。确认环境后才去掉 `--dry-run` 实跑。单独脚本用 `python3 tests/run.py <模式/业务/脚本>`。

```sh
python3 tests/run.py api --suite memory --list
python3 tests/run.py api --case M-1 --dry-run
python3 tests/run.py e2e/lifeline/beta-lifeline-smoke.mjs --case C1 --dry-run
```

## 分组索引

| 要验证的行为 | 选测入口 |
| --- | --- |
| 编号接口 | [记忆 M-1](tests/api/memory/cases.py) · [任务 T-1](tests/api/tasks/cases.py) · [入站 I-1](tests/api/ingress/cases.py) · [密钥 S-1](tests/api/secrets/cases.py)，替换 `--case` 后的编号 |
| 手工 API / 真实问答 | [公共步骤](tests/api/README.md#手工验收)、[Skill](tests/api/README.md#skill-加载)、[记忆](tests/api/README.md#记忆)、[MCP](tests/api/README.md#mcp) |
| [界面](#ui) | 交互和视觉分判。Web / Electron [按业务找脚本](tests/ui)；移动端按类或方法筛选 |
| 跨功能 E2E | [记忆与设备](tests/e2e/lifeline/README.md)（Node 20+，M1–M4、C1–C6 不同于 API 编号）· [本机工作台](deploy/local/README.md) · [排队与打断](deploy/local/README.md#连发排队停止与打断验收) · [事件](tests/e2e/events/verify.py) |
| Go / Node 单测 | [服务](server) / [设备](node-runner) / [协议](packages/protocol) 按 Go 包和 `-run`；[派派引擎](runtime/bot-runtime) / [桌面](apps/desktop/test) 用 `--test-name-pattern` |
| 客户端单测 | [Web](apps/web/src) 用文件名和 `-t`；[Apple](apps/mobile/ios/PaiCoTests) 用 `-only-testing`，[Android](apps/mobile/android/app/src/test) 用 `--tests` |
| 专项 | [网关与钥匙串](tests/security) · [Linux 沙箱](runtime/bot-runtime/test-linux.sh) · [部署契约](deploy/test_contract_checks.py) · [平台同步](scripts/test_sync_platform_base.py) · [图标](tests/ui/branding/verify-icon-pack.py)。容器、数据库和 macOS 测试用户须隔离 |

## MCP 选测示例

**只改 Web 列表加载失败提示**：选[组件测试](apps/web/src/components/McpDialog.test.tsx)一条，核对不显示上游诊断、重试后显示空态。界面改动另按 [UI](#ui) 看目标状态截图；只改排版就只看受影响端的视觉，不测工具调用。

```sh
npm --prefix apps/web test -- src/components/McpDialog.test.tsx -t 'retries list failures'
```

**改共享 `findActions` 分页**：选[运行时测试](runtime/bot-runtime/skiff-mcp.test.mjs)两条，覆盖内置动作排序与翻页、远程 MCP 混排与停用，不跑管理界面。

```sh
node --test --test-name-pattern='discover live account MCP|discovery pages bounded' runtime/bot-runtime/skiff-mcp.test.mjs
```

桥接模拟不证明第三方调用。发现或调用链变更还要按 [MCP 真实问答](tests/api/README.md#mcp)核对启用、实际调用随机码和停用反证；影响技能装载时再补 [Skill 问答](tests/api/README.md#skill-加载)。两端都改，用 UI 创建、停用同一服务，接口回读。

## UI

按 [DESIGN.md](DESIGN.md) 用真实 Chrome、模拟器或真机看深浅色、宽窄屏和浮层边界。交互另验操作前后、失败重试与重开。拦截或预览样例不证明后端生效。

- Web / Electron：按脚本开头准备本机预览、`SKIFF_QA_URL` 和能解析 Playwright 的 `NODE_PATH`。入口：[技能挂载](tests/ui/skills/member-skills-browser.audit.cjs) · [任务编号](tests/ui/tasks/task-codes-browser.audit.cjs) · [入站](tests/ui/ingress/member-connectors-browser.audit.cjs) · [会话与模型](tests/ui/chat/session-switch-browser.audit.cjs)。
- 头像菜单或「我的 / 设置 → 扩展 → MCP 服务」：[Web + Electron](tests/ui/mcp/mcp-browser.audit.cjs) 共用脚本，构建桌面并按文件头启动预览后运行 `python3 tests/run.py ui/mcp/mcp-browser.audit.cjs`。只看局部状态可在隔离预览手工取图，不必跑整个交互矩阵。
- [iOS / iPadOS](apps/mobile/ios/README.md#签名与测试)：把单测参数替换为 `-only-testing:PaiCoUITests/MCPServersUITests/testManagement`。
- [Android 定向截图](apps/mobile/android/README.md#定向截图)：选 `McpUiTest`、`MemorySaveHintUiTest#captureAndVerifyMemorySaveHintsInLightAndDark` 或 `SecretsUiTest`。

## 记录与验收

- 项目入口按次分配 Git 忽略的 `tests/.runs/<ID>/`，也可接入个人 `engineering-test` 的活动 `RUN_DIR`。其他工具先 `OUT=$(python3 tests/run.py --start) || exit 1`，将脱敏报告、截图写入 `"$OUT"`。
- 不存原始日志或敏感内容，不能隔离就停止采集。默认保留记录，获准才按 ID 清理，审定的脱敏基线另存。只回收本轮测试资源并恢复偏好。
- 记录版本、环境、运行 ID、命令、用例、预期与实测、证据和补跑计划。`PASS` 要有实证，断言失败记 `FAIL`，部分验证记 `PARTIAL`；`SKIP` 须注明不适用或豁免原因。零命中、模拟、dry-run 不替代实跑，必测未验完不报全绿。
- **发布**：仅正式发版准备或负责人、开发者明确要求时按门禁跑全量；`--suite all` 只覆盖对应套件。发布后另获授权，在隔离栈核对目标版本、网关健康及实际模型，跑 M-1 与受影响核心旅程，单列结果，不替代发布前验收。

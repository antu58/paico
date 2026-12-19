# 派派协作测试

从变更和调用方列出「行为 → 失败影响 → 必测断言 → 定向命令」，再核对[环境与授权](#预检与补齐)。日常只跑命中的路径，命令从仓库根目录执行。

| 模式 | 业务 |
| --- | --- |
| [接口](#接口) · 直接 API / 真实问答，不开 UI | [Skill 加载](#skill-加载) · [记忆](#记忆) · [MCP](#mcp) · [任务 / 入站 / 密钥](#其他接口) |
| [UI](#ui) · 交互 / 视觉，不必调用模型 | [Skill 加载](#skill-加载-ui) · [记忆](#记忆-ui) · [MCP](#mcp-ui) · [任务 / 入站 / 密钥](#其他-ui) |
| [E2E](#e2e) · 跨功能旅程 | [记忆与任务操控](tests/e2e/lifeline/README.md) · [工作台](tests/e2e/workspace) · [排队与打断](tests/e2e/chat) · [事件](tests/e2e/events) |
| [原生与专项](#原生与专项) | 规则与持久化单测 · 客户端契约 · 网络与凭据边界 |

- **以 MCP 为例**：只改排版看 UI；改表单或开关，加测交互。只改工具发现或调用，跑接口配置和真实问答。两端都改，用 UI 代替接口步骤中的创建和停用，对同一服务做接口回读和正反问答。
- **跨模块按风险加测**：改共享工具发现或上下文装载，联测 Skill 加载与 MCP；改权限或会话边界，对照主人直发与受限入站（I-2）、新旧会话（M-2）或未授权派派（S-1）。改基础协议或 SSE，在受影响客户端各抽一条保存→同步→重开旅程。
- **发布门禁**：仅正式发版前或负责人、开发者明确要求时按需跑 `--suite all`（各套独立，不等于全项目）。发布后另获授权，在隔离栈核对目标版本、网关健康和实际模型，跑 M-1 和受影响的核心旅程，单列结果。部署成功、预发布测试或冒烟不替代其他门禁。
- **真实线上或集成 Bug**：在对应业务追加独立编号用例，复现旧行为、核对修复及关联链路；不改旧编号。见[追加条款](tests/api/README.md#追加回归条款)。

## 预检与补齐

**实跑只用获授权、可丢弃的独立栈和专用账号，独占串行。** 禁止指向共享 dev、生产、个人设备、真实密钥或业务回调。开户、外部访问、写操作和费用须另获授权。只检查可用性信号，不展示密钥。失败也只清理本轮标记资源，核对偏好已恢复。

| 命中范围 | 先检查，缺少时这样补 |
| --- | --- |
| 编号接口 / 发布版问答 | 由测试环境维护者提供可信 HTTPS 栈和专用主人，确认 `/__gateway/readyz` 就绪、双引擎可用。按[隔离实跑](tests/api/README.md#隔离实跑)安全注入 `PAICO_E2E_BASE_URL` 和 `PAICO_E2E_AUTH_FILE`（仅运行者可读的仓库外文件），核对完成才设 `PAICO_E2E_ISOLATED=1`。真实模型需确认账号、模型版本、用量授权。 |
| MCP / 记忆 / 设备 | 申请[可独立核对调用的测试服务](#mcp)。M-7/M-9 需开启整理；M-4/T-3 需接入[只读计量](tests/api/README.md#怎样读成绩单)。派工需云电脑就绪，T-5 另备离线测试设备；跨设备冒烟按[专用设备与工程](tests/e2e/lifeline/README.md#准备)配置。 |
| UI | 先确认隔离样例、对应构建、驱动和截图能力。缺 Chrome、Electron、Playwright 或模拟器，补齐对应端工具链和独立存储；不借用日常会话。 |

缺口集中说明「缺什么 → 哪些用例 BLOCKED → 推荐补法」，只请用户确认必要环境或授权，勿索取凭据。独立项继续；补齐后复检、补跑原项。模拟、dry-run 和其他通过项不能抵消阻塞。

## 记录与验收

- [项目入口](tests/run.py)（Python 3.9+）每次验证根 `/tests/.runs/` 忽略生效且无跟踪项，再分配唯一目录；见 stderr 的 `RUN_DIR`。仅留目标与退出码、脱敏接口报告和截图。其他工具用 `OUT=$(python3 tests/run.py --start) || exit 1` 后把报告、截图、覆盖率等定向到 `"$OUT"`。不保存原始日志、凭据、请求正文或敏感截图。隔离或脱敏无法保证时停止对应采集。
- 已安装个人 `engineering-test` 可在根目录用其 `scripts/runs.py`：`init` 校验，`start` 后导出活动 `RUN_DIR`，项目入口在其下按次分目录；写入全部结束后 `finish ID`、`list`，`clean ID` 仅预览，核对并获准才加 `--yes`。未安装也可独立执行项目命令。默认保留记录，不批删、不强制入库；审定的脱敏基线另行版本化。
- 按版本、环境、运行 ID、命令、用例、预期/实测和证据路径汇总。PASS 必须有实证；FAIL 是断言失败，PARTIAL 是仅部分验证，BLOCKED 是缺条件，SKIP 仅限明确不适用或获豁免且写明原因。零命中、未跑不算通过；列出缺口、风险与补跑计划，必测未验完不报全绿。

## 接口

[离线查例](tests/run.py)（Python 3.9+）：`python3 tests/run.py api --list`；`python3 tests/run.py api --suite memory --case M-1 --dry-run`。仅检查编号、参数和本地路由；下文不带 `--dry-run` 的套件命令是实跑，需双引擎、云电脑就绪。脚本自建并清理临时资源，按[成绩单](tests/api/README.md#怎样读成绩单)判定。

**手工公共步骤**（Skill、MCP 无对应 `--suite`）：用已认证的隔离网关客户端，以下路径相对 `/api/v1`，字段示意按 JSON 发送，参照 [Client 与 Fixture](tests/api/common.py)。

1. **直接 API**：需派派时 `POST /bots` 传 `{name:本轮唯一名}`，取 `id` 为 B。只验配置时做写入、回读和清理，不发消息。
2. **真实问答**：主人直发。每个新会话 `POST /bots/{B}/sessions` 传 `{}` 取 `id` 为 S；`POST /bots/{B}/chat` 传 `{session_id:S,message:问题,client_message_id:新32位小写十六进制串,delivery:"queue"}`。用返回的 `message_id` 匹配 `GET /sessions/{S}/messages` 中 `reply_to_message_id` 对应的已发送回复。若需审批，仅对已核准的测试动作按[原卡契约](server/README.md#会话决策)向 `POST /sessions/{S}/approvals/{approval_id}` 提交 `{task_id,activity_id,decision:"allow"}`。超时或只有口头承诺不算成功。
3. **收尾**：停止本轮未完活动、取消未结任务，按业务小节移除临时配置，再 `DELETE /sessions/{S}`（逐个）和 `DELETE /bots/{B}`。

### Skill 加载

- **手工 API**：`POST /skills` 传 `{name:唯一名,scope:"bot",content:"生成验收简报时，首行单独写 <随机码A>"}`，取 ID K。`POST /bots/{B}/skills` 传 `{skill_id:K}`；`GET /bots/{B}/skills` 核对 K 和版本。
- **手工问答**：新会话问「写一份两行验收简报」。首行必须精确命中仅写在技能正文的 A。`PATCH /skills/{K}` 用 `content` 换成新码，核对版本递增、新会话同问只命中新码。
- **卸载**：`DELETE /bots/{B}/skills/{K}` 后列表无 K；若测问答，新会话同问两个码均不出现。最后 `DELETE /skills/{K}`。

### 记忆

- **手工 API**：向临时派派 `POST /bots/{B}/memory` 传 `{content:带随机码的短约定}`，同路径 GET 的 `content` 应含该码；按公共步骤清理。
- **自动问答**：`python3 tests/run.py api --suite memory --case M-1`。核对记忆首页已提交，另开会话不给提示写简报，首行须精确遵守。改同步或撤回，换 [M-2 / M-3](tests/api/memory/cases.py) 验旧会话改口、全文版本和撤回后不可读。

### MCP

前置：经授权的[公网 HTTPS 测试端点](server/README.md#账号级远程-mcp)，只提供无副作用的测试工具（例 `draw`，接受批次号，每次调用才生成随机码，可按批次核对调用次数和结果）。这不是内置服务；没有独立调用证据就不能判通过。

1. **手工 API**：`POST /mcp-servers` 传 `{name:唯一名,url:测试端点,enabled:true}` 取 ID R。`GET /mcp-servers` 核对 R 已启用、`tools` 含 `draw`、无认证值。改刷新逻辑时再 `POST /mcp-servers/{R}/refresh` 核对清单和版本递增。
2. **手工问答**：新会话问「查找服务〈名称〉的 draw，传批次〈新编号〉调用一次，只报返回码」。核对测试端该批次恰有一次 `tools/call`，回复与现场生成的随机码一致。`tools/list`、工具名或“已调用”都不算。
3. **停用反证**：`PATCH /mcp-servers/{R}` 传 `{enabled:false}`，回读确认。若测问答，新会话换批次再查，原会话再用另一批次重调原工具。核对服务仍健康、两批次均无 `tools/call`，不得复述旧码。要判定发现或拒绝逻辑，还须有脱敏调用记录证明 `find_actions` 不再命中或旧动作被拒，模型没尝试不能算拒绝。最后 `DELETE /mcp-servers/{R}` 并清理测试端批次。

可先跑[桥接测试](runtime/bot-runtime/skiff-mcp.test.mjs) `node --test --test-name-pattern='discover live account MCP' runtime/bot-runtime/skiff-mcp.test.mjs`，模拟回调不替代发布版问答。

### 其他接口

| 自动用例 | 最小实跑 | 验收证据 |
| --- | --- | --- |
| [任务](tests/api/tasks/cases.py) | `python3 tests/run.py api --suite tasks --case T-1` | 云电脑回执与原任务关联，结果正确，静观 45 秒不复读 |
| [入站](tests/api/ingress/cases.py) | `python3 tests/run.py api --suite ingress --case I-1` | 签名 Webhook 仅一张待批原卡，拒绝后无派工、记忆不变；换 I-2 验直接处理但只读 |
| [密钥](tests/api/secrets/cases.py) | `python3 tests/run.py api --suite secrets --case S-1` | 仅用无实际权限的随机值，未授权派派被拒，授权挂载哈希一致，公开投影无明文 |

## UI

- **只看界面**：用隔离样例停在目标状态，按 [DESIGN.md](DESIGN.md) 逐张看深浅色、宽窄屏截图。Web/Electron 用真实 Chrome，原生用模拟器或真机；查裁切、遮挡、浮层越界及多余说明。
- **测交互**：只跑对应入口，核对操作前后、取消或失败重试、重开状态，留断言和关键截图。样例不证明后端生效。用临时浏览器配置或独立测试包；结束关闭预览，丢弃本轮样例、恢复视口，不动日常登录态。
- **脚本前置**：Web 需已装依赖、Chrome 和可解析 `playwright` / `playwright-core` 的 `NODE_PATH`。以下预览用于技能、任务、入站；MCP 另见[四端样例](#mcp-ui)。

```sh
# 终端一：按业务二选一构建，然后启动预览
VITE_MODE=remote VITE_API_BASE=/ npm --prefix apps/web run build  # 技能（脚本拦截接口）
# npm --prefix apps/web run build:preview                       # 任务或入站（样例）
npm --prefix apps/web run preview -- --host 127.0.0.1 --port 4173 --strictPort

# 终端二：设置后只执行下列对应的定向命令
export SKIFF_QA_URL=http://127.0.0.1:4173
```

### Skill 加载 UI

[Web 挂载脚本](tests/ui/skills/member-skills-browser.audit.cjs)：`python3 tests/run.py ui/skills/member-skills-browser.audit.cjs`。派派详情→信息→添加技能；保存中防重复提交，失败保留选择，重试成功后重开仍勾选。只证明选择和反馈，不代表模型已加载。

### 记忆 UI

[Android 保存提示](apps/mobile/android/app/src/androidTest/java/com/paico/mobile/MemorySaveHintUiTest.kt)：按下方 Android 命令将类名换为 `MemorySaveHintUiTest#captureAndVerifyMemorySaveHintsInLightAndDark`。模拟保存中→已保存，输入可用、提示消退，切会话不串提示。

### MCP UI

**交互与视觉独立验收**：头像菜单或「我的 / 设置 → 扩展 → MCP 服务」。核对空态、新增、工具预览、刷新失败保留旧清单、开关和删除确认；已存认证只见名称。以下使用拦截或预览数据，不证明真实第三方调用；联测另用隔离栈按[接口步骤](#mcp)验同一服务。

- [Web + Electron](tests/ui/mcp/mcp-browser.audit.cjs)：先 `npm --prefix apps/desktop run build`；终端一 `VITE_MODE=preview VITE_GATEWAY_URL=http://127.0.0.1:1 npm --prefix apps/web run dev -- --port 46119 --strictPort`。终端二 `SKIFF_QA_URL=http://127.0.0.1:46119/ python3 tests/run.py ui/mcp/mcp-browser.audit.cjs`。
- [iOS / iPadOS](apps/mobile/ios/PaiCoUITests/MCPServersUITests.swift)：按 [Xcode 串行命令](apps/mobile/ios/README.md#签名与测试)，选 `-only-testing:PaiCoUITests/MCPServersUITests/testManagement`，逐个复用已有模拟器，结束关闭。
- [Android](apps/mobile/android/app/src/androidTest/java/com/paico/mobile/McpUiTest.kt)：按[隔离测试包](apps/mobile/android/README.md)连接唯一测试设备；每次新建记录，拉取本次截图（换平板视口后恢复）。其他 Android 条目替换末尾类名或 `类名#方法`。

```sh
OUT=$(python3 tests/run.py --start) || exit 1
(cd apps/mobile/android && ./gradlew :app:connectedUiTestAndroidTest \
  -Pandroid.testInstrumentationRunnerArguments.runId="${OUT##*/}" \
  -Pandroid.testInstrumentationRunnerArguments.class=com.paico.mobile.McpUiTest)
adb pull "/sdcard/Download/paico-tests/${OUT##*/}" "$OUT/android"
```

### 其他 UI

| 入口 | 定向脚本 | 交互证据 |
| --- | --- | --- |
| [任务](tests/ui/tasks/task-codes-browser.audit.cjs) | `python3 tests/run.py ui/tasks/task-codes-browser.audit.cjs` | 项目中开始任务，全局列表同编号、同状态 |
| [入站](tests/ui/ingress/member-connectors-browser.audit.cjs) | `python3 tests/run.py ui/ingress/member-connectors-browser.audit.cjs` | 添加 Webhook，关闭收发方向不能创建，切换后字段匹配方向 |
| [密钥](apps/mobile/android/app/src/androidTest/java/com/paico/mobile/SecretsUiTest.kt) | [Android 命令](#mcp-ui)选 `SecretsUiTest` | 样例新建、授权，二次确认停用后列表显示已停用 |

其他 [UI 业务](tests/ui)同样用 `python3 tests/run.py ui/<业务>/<脚本>`，先核对文件头的构建与预览条件。输入框模型选择复用[会话切换矩阵](tests/ui/chat/session-switch-browser.audit.cjs)，仅 Chrome 时设 `SKIFF_QA_TARGET=chrome`。

## E2E

- [跨功能冒烟](tests/e2e/lifeline/README.md)：Node 20+。先 `python3 tests/run.py e2e/lifeline/beta-lifeline-smoke.mjs --list`，可按 `--case C1 --dry-run` 离线检查。按独立说明配置授权后去掉 `--dry-run`，核对建项目→任务→指定设备回执→任务完成。M1–M4、C1–C6 与 API 的 M-1 等编号不同，不互相替代。
- [本机隔离栈](deploy/local/README.md)：明确允许临时开户、数据写入及所需 CLI 后设 `PAICO_E2E_ISOLATED=1`，按需用 `python3 tests/run.py e2e/workspace/verify_all.py` 或加 `--browser`。只测排队用 `e2e/chat/verify_chat_queue.py`，核对消息与双 SSE；事件服务用 `e2e/events/verify.py`（独立 Docker 项目）。单域脚本见 [API](tests/api) 和 [UI](tests/ui)，用例用的[合成夹具](tests/fixtures/chat)和[共享驱动](tests/shared)不单跑。只回收本次创建的资源。

## 原生与专项

下列保留原位以维持包内访问、测试发现、构建和隔离机制。第三方依赖、同步平台快照、生产构建校验不搬迁，不计入项目验收覆盖。

| 入口 | 定向检查 |
| --- | --- |
| [Go 服务](server) / [设备](node-runner) / [协议](packages/protocol) | Go 1.26，按包和 `-run` 选测，如 `go test ./server -run '^TestMCP' -v`。资源集成需专用 PostgreSQL（`SKIFF_TEST_DATABASE_URL`），跳过不算通过。 |
| [派派引擎](runtime/bot-runtime) / [Linux 沙箱](runtime/bot-runtime/test-linux.sh) | `node --test runtime/bot-runtime/skiff-mcp.test.mjs`；沙箱测试依赖隔离容器。 |
| [Web](apps/web/src) / [Electron](apps/desktop/test) | `npm --prefix apps/web test -- src/api/mcp.test.ts src/components/McpDialog.test.tsx`；桌面需已构建与 Electron，`node --test apps/desktop/test/auth-session-harness.test.cjs`。 |
| [Apple](apps/mobile/ios/PaiCoTests) / [Android](apps/mobile/android/app/src/test) | 复用各端工程：`-only-testing:PaiCoTests/MCPServersTests`、`./gradlew :app:testDebugUnitTest --tests com.paico.mobile.McpApiTest`；原生交互见 [UI](#ui)。 |
| [部署契约](deploy/test_contract_checks.py) / [平台同步](scripts/test_sync_platform_base.py) | `python3 -B -m unittest discover -s deploy`，或将目录换成 `scripts`。 |
| [安全](tests/security) / [图标](tests/ui/branding/verify-icon-pack.py) | `python3 tests/run.py security/gateway/verify-nginx.py` 需 Docker；Keychain 仅在隔离 macOS 测试用户下验。图标用 `python3 tests/run.py ui/branding/verify-icon-pack.py <交付包>`。 |

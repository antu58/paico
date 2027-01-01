# 公共环境与离线自检

[总索引](../index.md) · [编号 API 与观测器](api.md) · [运维隔离](../../ops/shared/standards.md#凭据与记录)

## 预检与补齐

从仓库根执行，Python 3.9+。先定清单与断言，再核版本、端、目标、隔离、角色、费用、读写授权与清场责任。缺项列明补齐办法，保留 BLOCKED，先跑独立项；不得以回放、编译或其他端的结果代替实测。

- 每项记录提交、端、环境、运行 ID、命令、预期、实测、脱敏证据和下一步。对照命中数、退出状态、业务断言和预算，零命中为 FAIL。分别汇总 PASS、FAIL、PARTIAL、BLOCKED 与有依据的 SKIP；保留首次失败和波动。
- 事故只在获准环境提取最小顺序和状态，替换身份与正文、去凭据、固定时钟和外部依赖，复审后进模块夹具。回放不触达生产，漏测原因记入[漏测记录](../escapes.md)。
- 提示词、上下文、记忆、技能注入、模型路由或工具契约变更，先跑对应轨迹评测，再在获准环境用真实模型核多派接力、单轮切档与回落。上下文、提示词或流式改动固定模型和样本，对比注入字符与 Token、首进度、首正文 Token 和整轮耗时。回放与实测分列。
- 发版逐模块、逐端核对[真实问答专项](../real-qa/index.md)和环境准出清单。固定提交、渠道、签名包与镜像摘要；组装或路由改变重验相关链路。供应商执行、计量和送达各取独立证据，安全与计量另行复核。必测项未全过不放行，准出不授权部署或线上复验。

## 运行记录：只由一层管理

```sh
runs() { python3 -B scripts/check/runs.py "$@"; }
python3 -B scripts/check/validate_tests.py --strict
```

`start` 自动核验隔离，单独自查才跑 `runs verify`。根规则 `/tests/.runs/`、`tests/**/.local/` 实际生效且无跟踪项。检查失败或输出不可重定向时不落盘。模块 `.local/` 只放本机角色映射、外部引用名与非公开样例，不放明文凭据。禁止强制跟踪、软链借道和提交追踪原件。

- 单跑：`python3 tests/run.py <业务>/<层>/<脚本> [参数]` 或编号 API。无父记录时调度器调用仓内 runs start → 传 RUN_DIR → 写入进程退出后 finally 中 finish，返回子任务状态。旧的技术层在前的路径只作命令别名，不恢复已退役套件。
- 批跑或原生工具：先 `RUN_DIR=$(runs start) || exit 1`，再 `export RUN_DIR`。调度器仅复用本仓活动记录，在其中为每条命令建独立子目录，不再创建或结束父记录。旧 `python3 tests/run.py --start` 等同分配父记录，由调用者收尾。
- 工具不会自动重定向。显式将报告、截图、追踪指到 `$RUN_DIR/<工具>/`；采集前脱敏。调度器设 `SKIFF_QA_DIR`，只保存退出状态及编号 API 的脱敏成绩单，不归档原始控制台、账号、凭据、模型输入输出或会话。运维证据另存。
- 外层在 finally 中等所有写入进程退出，保留首个失败及退出码，执行 `runs finish "${RUN_DIR##*/}"` 后 unset RUN_DIR。中断先核实进程，按原 ID 收尾；finish 不是通过。默认保留，确认无人使用后 `runs clean "$ID"` 预览，另获准才加 `--yes`，禁止按时间或通配符清理。

## 界面定点选测

改一处看一处，只看本次实际受影响的页面、组件和状态。共享组件只扩测受波及的局部。开源仓和商业仓界面相同时只看一仓，商业专属或确有差异才补看。各端必要的功能和发布验收照常执行。

- 纯状态跑单测。功能、遮挡、误触、崩溃和白屏用轻量断言检查，如核对操作结果、实际点击目标和正文可见性，不留全流程截图。
- 对清单中的视觉场景做正交抽样，按需选默认态、关键操作后态和深色＋窄屏＋大字号等叠加极端态，不把仓、端、主题、字号、方向和操作步骤逐一排列组合。
- 「实拍复核」只截需目视的关键画面，由执行者逐张检查排版、对齐和多余元素。截图不设数量上限，额外补图时说明要排查的风险。
- 模糊、渐隐、操作手感和动画流畅度等主观质感由人用真机或本机体验，不为此自动截图或设像素门禁。混合用例仍须执行导航、触控、滚动锚点和性能等客观断言。

优先无头 Chrome 和已预热的隔离进程，换用例换上下文。入口退出只收本次临时会话，截图留在运行记录。等界面条件，不盲等。不借用个人窗口、设备或正式登录态。

- 记忆提示选 `chrome-zh-light-split` 或 `chrome-en-light-large`，粘贴选 `chrome` 或 `electron`，话题状态选 `light-390`。独立任务与成员信息分开选 `tasks-light-1440-920`、`members-dark-390-844`。
- 多组合脚本按启动前给出的 `SKIFF_QA_CASE` 精确选一项，例如 `SKIFF_QA_CASE=chrome-light-zh-1440 python3 tests/run.py tests/chat/ui/chat-queue-browser.audit.cjs typing`。缺选择、拼错或零命中不通过。设备重置用 `DEVICE_CASE=chrome-light`。
- 任务卡选 `SKIFF_QA_CASE=web-zh-light python3 tests/run.py tests/chat/ui/first-person-cards.audit.cjs --actions`。远程工作台使用本机生产包和合成数据，指定回环预览地址 `SKIFF_QA_URL` 后选 `SKIFF_QA_CASE=1440x900-dark-model-save python3 tests/run.py tests/workspace/ui/remote-surfaces.audit.js`。
- MCP 与会话切换用“平台 主题 动作”，如 `python3 tests/run.py tests/extensions/ui/mcp-browser.audit.cjs chrome dark refresh`。只有共享外壳大改或最终发版才显式选 `--all`，上面的环境变量入口用 `all`。全量不能混用旧的端或语言过滤。定点通过只代表所选项。
- 原生用方法名点测，例如 iOS `-only-testing:PaiCoUITests/MCPServersUITests/testEmptyLightChinese`、Android `McpUiTest#retryEmptyLightChinese`。同一次检查不叠跑整类与其中的单例。截图命令失败时旧图不算证据。发布另按受影响端核验。

- 搜索选 `SKIFF_QA_CASE=chrome-light-zh-390`，勿和旧 `SKIFF_QA_MATRIX` 混用。标题选 `SKIFF_QA_CASE=chrome-1360-light-zh`，话题单项选 `chrome-390-light-zh`，完整手机流程选 `chrome-360-light-zh`，设备帮助选 `chrome-zh-1280-light`。安装菜单选 `SKIFF_QA_CASE=chrome-zh-1280-light` 加 `--agent-menu`。真实重开用 `SKIFF_QA_CASE=reopen` 运行 `runner-reopen.audit.cjs`，自动先做一次初启。

- 只查一个表单可选 `skill-1440-900-light-zh`、`schedule-390-844-dark-en` 或 `device-390-844-light-zh`。手机触控用 `search-390-844-zh-light`，也可把首段改为 `tasks`、`account` 或 `pai`。技能详情用 `390-dark-zh`，目录用 `catalog-web-1440-light-zh`，成员用 `member-web-390-dark-en`。
- 桌面启动和成员技能保存用根路径正式构建的本机预览，设备状态和表单用 `VITE_MODE=preview` 的 Vite 服务。运营公开页使用 `VITE_BASE_PATH=/skiff/` 成品，扩展、桌面标志用一次性夹具。

- 消息时间与复制按钮位置选 `390-dark-zh`，桌面可选 `1280-light-en`，复制行为只走 `repeat-copy.audit.cjs chrome dark copy` 的隔离剪贴板。键盘收起与旋转选 `zh-dark`。
- 设备快捷菜单用 `web-light-zh`、`narrow-dark-en` 或 `electron-light-zh`。设置与点对点脚本只选 `settings-light-zh`、`transfer-dark-en` 或 `compact-light-zh`，页头布局由工作台对应页面检查。
- 任务布局、重开、完整流和设备别名可选 `chrome-390-light-zh`，布局语言按固定案例选择。任务标签用 `mobile-light`，运行标记用 `chrome-390-light-zh`。只验任务不用连带启动桌面端。

## 固定资源与安全边界

| 资源 | 隔离与准入 | 结束条件 |
| --- | --- | --- |
| 集成栈 | Go 1.26、Node 24、Docker Compose v2；[本机网关](../../deploy/local/README.md)用独立项目、网络、临时端口和前缀，一次性 PostgreSQL 16 与 Redis 7.4。只向本轮进程注入 `SKIFF_TEST_DATABASE_URL`、`SKIFF_TEST_REDIS_ADDR`。 | 只回收本轮容器、端口、卷、库与合成数据；不能证明归属就停下报告。严禁共享 dev、生产库或人工工作区。 |
| Web / Electron | 本机回环预览 `SKIFF_QA_URL`，真实 Chrome，独立 userData、临时 profile 和存储分区；通过 `NODE_PATH` 提供 Playwright；离线选择器反例也需要 Web 锁定依赖中的 `fflate`。桌面先构建 Web 与 Electron。 | 不连接运行中 App，绝不覆盖、退出或清空开发者正式登录态、Keychain 和浏览器数据。关闭本轮进程，回收临时配置。 |
| [iOS / iPadOS](../../apps/mobile/ios/README.md#签名与测试) | 固定串行复用已有 `iPhone 17`、`iPad Pro 11-inch (M5)`，核型号与 UDID，独立测试 Bundle ID 和隔离存储，禁并发克隆。严禁 `xcrun simctl create`。 | 结束时关闭本轮启动的设备，核对占用回到基线，手机与平板不同时启动。最低 17.0、18 回归点与当前系统分别取证；缺系统记 BLOCKED。 |
| [Android](../../apps/mobile/android/README.md#定向截图) | 只复用唯一 `Medium_Phone_API_36.1`，禁止新建 AVD。锁定序列号、独立 `uitest` 包（`.uitest`），只用 `adb install -r` 更新，严禁 `pm clear`。 | 先记初始大小、密度、旋转与覆盖值，宽窄屏后逐项恢复并回读，只关本轮启动的设备，核对 adb 与 qemu 回到基线。最低与当前系统分列。 |
| 宿主与外部依赖 | 临时 HOME、空 state_dir、专用测试宿主和随机前缀；绝不读取 `~/.codex` 或个人 CLI 私有转录。真实模型、搜索、MCP、推送须单独核授权与限额。 | 逆序清本轮合成资源，撤销一次性授权；缺独立计量不能判通过。 |

设备已被占用、缺失或有其他实例时不抢占、不新建、不批量关停。绝不触碰非指定真机。记录实际选测的端、设备、视口、主题和语言，截图存在不等于通过。镜像仅用本机 Docker Buildx，严禁 GitHub Actions 构建镜像；严禁创建或使用 GitHub PR。

## 离线命令与共享脚本

`--list`、`--dry-run` 不分配记录、不读取凭据、不访问服务。负选择器自测需先在 apps/desktop/ 安装依赖并执行 `npm run build`，再通过 NODE_PATH 提供 Playwright、fflate，只对非法参数验证拒绝，不能启动浏览器。Python 回环夹具只绑定临时本机端口。同进程复用同一份模拟宿主程序，进程、账号与数据目录仍按用例隔离。

```sh
python3 -B tests/check_release_exit.py
python3 tests/run.py api --list
python3 tests/run.py api --dry-run
python3 tests/run.py api-read --case P-1 --dry-run
(cd tests && python3 -B -m unittest shared.test_e2e_harness shared.test_selection shared.test_eval_harness chat.api.test_dev extensions.api.test_draw devices.api.test_secret_replay operations.api.test_redis_auth)
python3 -B -m unittest discover -s deploy -p 'test_*.py'
python3 -B -m unittest discover -s scripts -p 'test_*.py'
```

| 共享实现 | 使用与核验 |
| --- | --- |
| [编号调度](api_runner.py)、[脱敏客户端](api_common.py)、[回环宿主](host_fixture.py) | 编号只追加；[隔离与清场自测](test_e2e_harness.py)核参数、互斥、证据和回收。实跑另核 HTTPS、仓外 0600 授权文件、独占标志与宿主。 |
| [浏览器驱动](browser.cjs)、[宽窄屏任务入口](task-navigation.cjs)、[选择器反例](test_selection.py) | 页面脚本使用独立回环上下文；非法选择器不能回退为整组，零命中不通过。 |
| [轨迹判分器](eval_harness.py)、[评测自测](test_eval_harness.py) | `--replay` 每例只读一份，只验判分器。`--trajectories <脱敏文件>` 只判提交的内容。 |
| [共用只读夹具](../fixtures/) | 保留构建和原生工程依赖的画布、回环 CLI、设备与 MCP 合成样本，不写入真实配置。 |

### 轨迹验收

预注册固定模型版本、温度、k 和阈值；逐样本逐次重置状态，不挑选成功轮次。外部 JSON 含 `config`（与样本同结构，实际模型与温度）、`trajectories`（样本 ID → 独立轮次数组），每轮含唯一 `run`、有序动作及脱敏参数和最终状态。仅使用获准的合成标识，不把真实文本、凭据或原始追踪交给判分器。样本只认全部 k 次通过；缺次不报达标，越权或泄漏一次即失败。轮号只是序号。实测须独立核对实际版本与每轮观测来源。改名、改轮号或复制同一次执行都不增加独立次数。

# 纸舟馆 · 跨模块真实会话回归

[总索引](../index.md) · [对话剧本和反例](checklist.md) · [停工与恢复对照](coordination.md) · [公共环境](../shared/environment.md) · [dev 约束](../environments/dev.md) · [身份核验](../shared/api.md#dev-定向问答)

[纸舟馆](fixtures/card.json)只有一张可借还的[卡片](fixtures/card.html)。每个共享环境场景在 `/tmp` 单独复制样本并创建带 `[回归沙箱]`、场景号和随机后缀的派派与话题。期望通过跨轮数据、独立回读和视觉交互验证协作机制。取证后回收副本，不在工作项目目录派工。

## 运行入口

从仓库根运行，先看清单与反例。前五条离线命令不登录、不启用设备。

```sh
python3 -B tests/scenarios/e2e/verify.py --list
python3 -B tests/scenarios/e2e/verify.py --all --dry-run
python3 -B tests/scenarios/e2e/verify.py --release --dry-run
python3 -B tests/scenarios/e2e/test_events.py
python3 -B tests/scenarios/e2e/test_scenarios.py
python3 tests/run.py tests/scenarios/e2e/verify.py --check
python3 tests/run.py tests/scenarios/e2e/verify.py --scene S10 --live
python3 tests/run.py tests/scenarios/e2e/verify.py --scene S02 --scene S03 --live --temporary
python3 tests/run.py tests/scenarios/e2e/verify.py --all --live --temporary
python3 tests/run.py tests/scenarios/e2e/verify.py --release --live --temporary
```

`--scene` 可重复指定不同场景，`--all` 按编号串行创建、验证、清场。用 `--check --temporary` 先核对新版本能否声明临时保留策略。仅在明确授权留存终态编号的专用账号上，旧环境才可将 `--temporary` 换为 `--allow-history`。同一时间只跑一套，同账号的其他写入也会触发对账失败。

`--all` 只跑所选环境。**发版前整套**用 `--release --live --temporary`。先串跑 dev 全部会话，清场对账后再用不含 dev 凭据的子进程跑 `--local --all`，固定到开跑时的本地提交。授权不符、中途安全中止或未能清场时，后段保留 `NOT_RUN`。两层有一项未过就不放行。浏览器离线回放是单独的对照，用来定位截图和交互问题，不计作真实会话。

## 真机上又遇见一道必考题

1. 把用户遇到的问题改写成纸舟馆的例子，不带原名、地址、账号或原文。普通多轮问答只需复制 [S24](e2e/daily/s24_once.json)，同目录改为 `s27_example.json` 等新编号。修改题名、话题、提问及必须出现和不得出现的内容。话题同名就继续对话，改名就另开，`{常用}` 和 `{临时}` 在每次运行时换成不同的合成标记。`回复全文` 和 `回复要有` 二选一，逐轮搭配 `回复不能有`。第二轮起可写 `"记忆不变": true`，比较独立话题召回的原约定、最后更新时间和实际变更消息。每轮检查没有额外任务、卡片、派工或协作。
2. 在仓库根运行 `python3 -B tests/scenarios/e2e/verify.py --all --dry-run`。看到新编号后可用 `--scene S27` 单跑，发版前的 `--all` 也会自动纳入。[登记与校验](e2e/catalog.py)拒绝重号、空断言和错拼字段，新增题默认只允许已授权的专用任务身份。
3. 需要多派、原卡或实际设备证据时，可参考 [S16 剧本](e2e/daily/s16_managed.py)实现带说明的同步 `run(f)`，用 `f.check(条件, '公开断言名')` 核对结果，并在本页关联脚本。只有过程记录不能通过。需要新设备条件的题放在下述隔离入口，禁止把设备故障带入共享环境。

S16 从一个原话题开始，主人只提需求、改两次、定稿、在原卡拍板和另开工程盲问。视觉设计派交开发派，开发派再找同批视觉复核派，避免让仍在等回执的发起方反过来等自己。两次真实请求、两条对应回执和最末端才出现的验收号分别核对。主人在原任务选封签，验收号和本人选择须进入完成说明和一行结论，收到拍板和完成两类提醒。S04 另验需要主人直接发起的归档审批。三位均为新建临时派派。S02、S03 另测两位派派互换角色的独立请求。S16 拒绝附稿，首个受阻阶段保留原判，未执行阶段列为 `NOT_RUN`。

[S25 提炼话题](e2e/daily/s25_split.py)由主人在主会话提出，派派调用 `suggest_topic_split`，主人在 `POST /sessions/{id}/topic-split` 确认。普通新建只收标题，不可代替提炼。[S26 原话题协作](e2e/daily/s26_handoff.py)单跑也从头执行 S25，两个阶段共用本次新话题和两位专用派派。按回执原卡、接收方消息、任务与双方状态交叉核对，叫停使用该话题的「停止全部」。两题随 `--release` 自动执行。隔离对照用 `--local --scene S25 --scene S26`，核对[实际宿主输入与回程](e2e/testdata/paperboat_topic_test.go)、拒绝重复确认、停止及迟到回执，不能替代真实模型提炼。

## dev 运行边界

使用已批准的测试角色，在受信环境注入测试 Skill 路径 `SKILL_DIR`、`PAICO_E2E_AUTH_FILE`、`PAICO_E2E_BASE_URL` 与独立确认的 `PAICO_DEV_ACCOUNT`。只接受仓外本人独占的 0700 目录和 0600 普通授权文件。按[运维隔离](../../ops/shared/standards.md#凭据与记录)核对授权所在检出的忽略规则、零跟踪与本地权限。不把实际账号、地址或凭据写进脚本和记录。禁止共享环境独占标记。

| 范围 | 必要条件 | 能做什么 |
| --- | --- | --- |
| 只读前检 | `--check` | 登录核主体、就绪宿主、保护快照，无新建 |
| 保护模式 | `--live`，无任务授权选项 | S06、S07、S09、S10 只问答和本派记忆，S12、S15 仅无任务子项，S13、S14 只读路由或设备状态。派派有自主性，发现意外任务立即中止，环境若不能承担此风险只运行前检 |
| 可回收任务 | `--temporary` 加独立绑定 `PAICO_SCENARIO_TASK_ACCOUNT` | 核对服务端支持、创建回包与重新读取均为临时派派，清场核对任务零残留。旧环境拒绝执行，不降级 |
| 专用历史账号 | `--allow-history` 加独立绑定 `PAICO_SCENARIO_HISTORY_ACCOUNT` | 只允许本轮新增的终态任务编号留存。所有派派、会话、记忆、作业与协作均须恢复原状 |

选唯一在线就绪的本人云电脑，必要时通过 `PAICO_E2E_HOST` 限定已获准宿主。S05、S08 只在获准云电脑运行合成只读校验，不能指向日用实体机。S13、S14 不写入设备默认值或开关。S01、S04、S06–S09、S11、S16 需要 Chrome、Node.js 与可从 `NODE_PATH` 加载的 Playwright，已验证 1.66.1。画面只用临时会话投影和部署的公开 Web 资源。浏览器无真实登录，拦截写请求并核对按钮提交内容，真实答卡由脚本单独提交。连续渲染、其他端与系统推送仍按清单人工核验。

## 隔离补验

本机预备 Node.js 24、Docker 本地 Unix 套接字、已缓存的 `postgres:16-alpine` 与 `redis:7.4-alpine`、仓库所需 Go 工具链与模块缓存。在无 dev 授权文件变量的独立终端执行，`--ref` 只收本地 8 至 40 位提交号，默认 HEAD。按测试需要运行一次性容器与 Core 原生测试，独立端口、临时目录、缓存离线、结束销毁。只读导出提交，不切换工作树，不启动模拟器。

```sh
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --scene cleanup --ref e2f978ef
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --scene cleanup
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --scene revision --ref e2f978ef
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --scene revision
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --scene S02 --scene S03 --ref e2f978ef
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --scene S02 --scene S03
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --scene S13 --scene S14
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --scene managed
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --scene revision --scene S02 --scene cleanup --merge-with "$CANDIDATE_SHA"
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --scene S17 --scene S18 --scene S19 --scene S20 --scene S21 --scene S22 --scene S23
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --all
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --web --scene S08 --ref e2f978ef
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --web --scene S08
PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/scenarios/e2e/verify.py --local --web --scene S16 --ref "$CANDIDATE_SHA"
```

S17–S23 通过[派工与观察](e2e/testdata/paperboat_device_test.go)、[实际执行样本](e2e/testdata/paperboat_peer_test.go)和[停止与接续](e2e/testdata/paperboat_coordination_test.go)验证本次导出的 Core、设备执行程序与队列。需要本机 Unix 进程环境和 Node.js 24，禁用共享设备和宿主模型。S16 的 `--local --web` 仅用已知 HTML 和选择卡验证观察器及 Web 能力，结果单列在 `web_controls`，不填充真实对话的未测阶段。

S24 的[临时改稿](e2e/testdata/paperboat_memory_test.go)用 `--local --scene S24` 检查已提交偏好在本次改稿后保持原样，不代替真实模型对指令的判断。

S16 的[定稿后对照](e2e/testdata/paperboat_managed_test.go)用 `--local --scene managed`。一组由本人直接请求选择封签，另一组由视觉派交开发、开发请视觉复核、逐级回流后向本人提问。两组都在原卡选同一项，重复提交应被拒。先核实结项说明、原卡和回执，再独立查原话题结果和提醒意图。由服务端测试宿主提供固定轮次输入，显式释放分组输出，不计自然推送等待时间。这个对照只定位定稿后的一段，不能替代 S16 的实跑。

清场对照使用同一个[创建与回收反例](../../server/bot_setup_test.go)。若旧版缺少此反例，只在临时导出目录使用本套件的测试文件，记录实际断言文件摘要。旧版不接受创建参数时应见红灯，修复版须同时保住普通派派的任务历史。

S05 的[超时回执](e2e/testdata/paperboat_test.go)在临时导出副本通过真实设备协议连接测试端点。用带验收条件的任务发起派工，由合成节点报超时，检查原话题回执、任务仍未完成、主人可见消息及唯一待发提醒的绑定。不会让真实设备或服务故障。手机是否实际展示仍需真机证据。

[S08 离线 Web 对照](e2e/waiting.py)只需浏览器依赖与已缓存的 Web 锁定包，不启动容器。回放前把作业正文 `task` 置为空字符串，保留工作台字段类型。分别回放前台等待和同时有一条旧作业的同一轮，要求两种画面都显示三点且旧卡仍排在追问前。保存两张不同画面供复核。它验证指定提交的渲染逻辑，实时追问仍须跑 dev。

S02、S03 共用[发起派的回执上下文反例](../../server/pai_receipt_test.go)。在委托前后插入无关轮次，用真实宿主授权检查交接双方分别拿到什么。只有发起派能在处理回执时恢复本轮主人要求，敏感原文不得恢复。记录测试文件摘要，避免把拿到原要求和模型最终照做混为一谈。

S01 的[连续改稿反例](../../server/owner_canvas_test.go)可单独用 `--local --scene revision` 检查。下一轮主人只说改哪里，作品编号和当前版本必须能从授权输入找到，原 HTML 必须能按需分段读取并提交下一版。其他话题、敏感输入和过期编号均拒绝。此子集不需要候选分支的独立画布入口，完整 S01 仍检查该入口与真实样板操作。

可选的 `--merge-with` 接受本地候选提交号。先用 `--ref "$CANDIDATE_SHA"` 单测候选，再用 `--merge-with "$CANDIDATE_SHA"` 测当前提交加候选的组合。合成对象只写入临时目录，记录两边提交与合并树编号，冲突则返回 `BLOCKED`。这不改变任何工作树、索引或分支。各候选单独通过不能证明它们合在一起也通过。

S10 盲问未命中时，会另开一个不含答案的话题，明确请派派回想称呼。提醒后答对也保留原失败，借此区分能召回和能主动执行。S13 在隔离栈同时核对实体接单与托管来源，后者用 `TestHostManagedModelSelection` 和 `TestHostManagedLoop` 检查授权与实际模型回读。共享环境不更改设备设置。

## 证据与复验

- [场景断言](e2e/cases.py)每次每项独立取样一次，使用服务端默认推理配置。单次结果不估算稳定率。S01 可加 `--with-source` 附带固定样板排查工具调用，与自行生成样板分开计分。
- [隔离与回收](e2e/sandbox.py)按主体、宿主、精确随机名称及对象 ID 限定写入。既有话题只读 `sessions`，禁止在原派派上调用可能认领主会话的 `topics`。异常或停止进入清理，遇到资产差异中止后续写入。强制杀进程或网络长期中断后须按本轮确切归属人工核对，禁止按前缀批删。
- [实时事件](e2e/events.py)只认本轮对象。断流不能证明静默。每个通知场景使用独立话题，按 `notice_id` 去重。[投影](e2e/browser.py)和[交互取证](e2e/render.cjs)分别检查已部署 Web 的卡片、点击、位置与等待态。
- [隔离断言映射](e2e/contracts.py)核对每个原生测试名、退出码及容器清场。它只验证指定提交的本地契约，不能替代 dev 问答、实际物理接单或真机展示。
- 通过 `tests/run.py` 分配运行目录，查看其中的 `scenarios.json`、`screenshots/` 或 `isolated.json`。保留首败，再用相同角色、选择器和采样条件复验，对比场景证据、清场、候选提交和套件摘要。禁止持久化原始会话、事件、运行时诊断或身份材料。
- `PASS` 仅表示该层命中全部断言。违反断言、整组零命中或清场失败记 `FAIL`。证据只完成一部分记 `PARTIAL`，前提缺失或框架跳过记 `BLOCKED`，未执行记 `NOT_RUN`。`SKIP` 仅用于有依据的不适用项，`WAIVED` 仅用于明确获准承担风险的项，均不计通过。退出码 0、1、3、4 分别表示本次通过、失败、部分、受阻或未执行。任一适用必测项尚未通过均不放行。

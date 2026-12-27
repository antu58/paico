# 派派协作（PaiCo）接口与真实问答回归

Python 3.9+ 标准库，无需安装依赖。在仓库根目录执行。按[变更影响](../../TESTING.md)选择最小用例。

[离线自检与记录隔离](environment.md) · [总索引](../index.md)

## 平台接口选测

[platform 条款](../operations/api/cases.py)共用脱敏成绩单。先按 [联调契约](../../ops/environments/dev.md#预检与漂移) 核对目标与授权；只在受信环境注入 HTTPS 源站 `PAICO_E2E_BASE_URL`，授权文件须在仓库外、仅本人可读（0600 普通文件）。不要把值放入命令、截图或日志。

```sh
python3 tests/run.py api --suite platform --list
python3 tests/run.py api-read --case P-1 --dry-run
python3 tests/run.py api --case P-8 --dry-run
```

**共享 dev 只读**：去掉 `--dry-run` 前须获准访问指定源站。用 `api-read --case P-1` 只测匿名访问，拒绝整组和独占标记。只读指业务数据；登录换票、目录与额度后台探测可发生。管理台和普通用户使用独立授权。

| 编号 | 前置与断言 |
| --- | --- |
| P-1 | 不带身份，运维台、有尾斜线和资源路径均为 404，不接受跳转。 |

**独占栈**：按[隔离实跑](#隔离实跑)准备，使用 `python3 tests/run.py api --case P-8` 等单条执行。禁止在共享 dev 上设置独占标记。

| 编号 | 前置与断言 |
| --- | --- |
| P-8 | 随机不存在节点、浏览器及额外字段拒绝，不接触真实更新器。 |
| P-9 | `PAICO_E2E_UPDATE_FIXTURE` 仅指向本账号在线、支持自更新、只回报状态的合成桌面，ID 为 `e2e-update-` 加 32 位小写十六进制。只验 POST 受理和 checking，不证明安装。 |
| P-10 | `PAICO_E2E_HOST` 指向本账号已接入的独占桌面宿主。重复预登记应保留节点、名称、能力与协议，拒绝冒充手机。离线、在线、跨账号及派派代次另以隔离 PostgreSQL 运行 `go test -race -count=1 ./server -run '^TestHostDesktopReregistration$'`。 |

## dev 定向问答

仅用已指定的 dev 主测账号，正常通知原绑定设备，不改推送、既有数据、偏好或其他收件人。个人账号只在正常切换隔离或本人反馈问题时按需只读，不作造数与双写对照。每个就绪引擎账号只选一个近期中高档代表模型，每项一次短问答，不遍历、压测、换套餐或添加设备。

由受信渠道在进程内提供下表的目标源站、仓库外授权文件、宿主、引擎和精确模型，另给独立确认的 `PAICO_DEV_ACCOUNT`。文件字段为 `account,origin,client_id,resource,scope,personal_access_token`；[入口](../chat/api/verify.py)校验标记、目标、发现文档、两种受众的自查主体和模型目录，不代表网页登录或管理员授权。不要设置独占标记。

```sh
python3 tests/run.py chat/api/verify.py check
# 获准本次写入、费用和正常通知后，单选一条，参数与授权必须一致
PAICO_DEV_ALLOW=memory python3 tests/run.py chat/api/verify.py memory
```

- `PAICO_DEV_ALLOW=reply python3 tests/run.py chat/api/verify.py reply`：仅在明确允许临时任务、两次主人发送与一次回答续轮、费用和正常通知时使用。复用隔离 Q-4：核对普通引用不清待答、原问显式回答、同键重放、换目标冲突、异键抢答、唯一续轮及历史。仅取消本轮临时派派会话的未结任务，任务历史可能保留。执行计量可选核对两次直发，非续轮计量。
- `ask` 检查随机短答；`memory`、`skill` 的代号只在已提交记忆或已挂载技能正文中出现。按主人消息核对唯一回复和会话引擎、模型。临时派派、会话、技能与挂载在退出时逆序回收；清理失败先核对本轮资源，不碰既有对象。
- **业务命中、模型配置回读、供应商执行、通知送达分别记账**。前两项不证明后两项。专测路由时预先接入 `executions` 并设 `PAICO_DEV_VERIFY_EXECUTION=1`；严格证据缺失退出 4，不补发已通过的普通问答。通知要有独立送达证据，不主动触发。等候超时只说明窗口内未取得匹配回复，不推断引擎能力。
- `web` 另需获准读取指定 RFC Editor 公开页，原文和引用匹配后再查 `search_sources`。外部 CLI 不继承 Pi 的工具能力；区分不能联网、无回复、未获取独立来源。不得以模型自述代替调用。
- `mcp` 仅在运维明确就绪后由一人执行一次。仓库外专属 0700 目录和 0600 文件 `PAICO_DEV_DRAW_FILE` 提供 `url,key,batch,expires_at`，独占 HTTPS、一次性合成授权、32 位小写十六进制批次、十分钟内到期的 Unix 秒。只回报批次和回复摘要，退出先停用、删除临时服务，再清会话与派派；成败均立即通知运维撤除授权及端点。等待独立账本核对唯一调用和摘要前保持 BLOCKED，不重发。撤权反例另在独占栈跑 MCP-1。

## 隔离实跑

**仅限可丢弃的独立测试栈和专用主人账号**，不能指向开发共享环境、生产或个人账号。模型类条款须有就绪的对话与执行默认，测试宿主已就绪，不能挂接真实项目、在线个人设备、外部回调或真实密钥。独占账号串行运行；模型调用和设备执行会产生费用，任务历史、计量和审计记录可能保留。脚本不直连数据库。

通过测试机的安全环境注入以下变量，不把值写入仓库、命令行或日志：

| 变量 | 用途 |
|---|---|
| `PAICO_E2E_BASE_URL` | 必填。隔离 HTTPS 网关源站，不含路径、查询参数或用户信息。使用系统证书验证，拒绝重定向。 |
| `PAICO_E2E_AUTH_FILE` | 必填。仓库外、仅运行者可读的 UTF-8 JSON 文件路径。对象字段 `personal_access_token` 为隔离账号的个人访问令牌。 |
| `PAICO_E2E_ISOLATED` | 核对以上目标后显式设为 `1` 才允许实跑。 |
| `PAICO_E2E_HOST` | 主人已创建首派，另建测试派派时使用的独占就绪宿主节点 ID。 |
| `PAICO_E2E_ENGINE` | 可选，与模型同时指定，按宿主实际配置核对，不修改引擎选择。 |
| `PAICO_E2E_MODEL` | 预期的精确模型 ID。 |
| `PAICO_E2E_TIMEOUT` | 可选。单次请求及单个等待条件的超时秒数，默认 180，范围 1–3600。不是整套时间上限。 |
| `PAICO_E2E_EVIDENCE_FILE` | 仓库外独立观测器的只读 JSON。M-4、M-7、M-9、T-3、I-6、Q-1、Q-3、MCP-1 及显式指定模型的直发问答需要。 |

```sh
# 在安全环境已配置上述必填变量并确认账号隔离后，按需选择一条
python3 tests/run.py api --suite memory --case M-3
python3 tests/run.py api --case T-1
python3 tests/run.py api --case I-1
python3 tests/run.py api --case S-1
# 仅准备正式发版或负责人、开发者明确要求时；脱敏报告自动归入本次运行目录
python3 tests/run.py api --suite all
```

入口通过 `/oauth2/token` 换取 `skiff.access`，到期前续换，只在内存中持有票据。不写账号偏好。需要派派时创建带随机标记的临时派派；退出时清理本例的 Webhook、周期规则、密钥和会话，停止活动、取消未结任务并删除临时派派。强制杀进程、断网或权限失效可能中断清理；遇到清理失败，先在隔离账号核对临时资源，不要批量删除其他资源。

## 怎样读成绩单

标准输出为 Markdown，只有条款、状态、固定说明与单调时钟实测秒数；不记录请求体、响应正文、模型回复、网关地址或异常原文。退出码 `0` 表示所选条款均达标，`1` 存在 FAIL（包括清理失败），`2` 参数、配置或初始化失败，`3` 有 PARTIAL 而无失败或阻塞，`4` 有 BLOCKED 而无失败。缺共同前置条件时打印必测编号与 BLOCKED，退出 `2`；按[预检](../../TESTING.md#预检与补齐)补齐后复测。部分验证不算通过。

- **memory**。M-3 在新对话中请派派按原 ID 逐字给出长约定的两版全文，撤回后分别按主题和原 ID 询问，均应查不到。M-5 需要能返回长报告的测试设备。M-7、M-9 在已启用整理的隔离栈使用新派派，建议设 `PAICO_E2E_TIMEOUT=1200` 覆盖默认 15 分钟检查间隔。窗口内未见整理提交记 PARTIAL，不改后台时钟。M-9 需单独授权并设置 `PAICO_E2E_MEMORY_LOAD=175`，记录整理前后的两端条目召回耗时。
- **tasks**：T-1 固定静观 45 秒；T-12 检查离线派工的结构化故障建议；T-12 和 T-5 需账号下已有可执行但离线的测试设备，缺少时仍验证设备失败命令并记 BLOCKED。脚本不会主动断开设备。T-9 创建两名临时派派，验证设备回执结项后同轮按 `pai:<名称>` 新开协作，无需主人二次回复；清理时只取消本次未结任务。T-10 以未写入协作请求的随机批次、乘积回执、按 `target_task_id` 定向的原会话和接收方独立任务和设备回执验收；T-11 校验主人查询随机工程路径及受限入口中文路径遮蔽。
- **ingress**：使用签名入站，不用诊断请求代替执行。I-3 验证 Webhook 和未绑定的 IM 不能获得 `full_trust`，不模拟真实本人私聊认证。I-4 需要通知 SSE 和投递服务，比较看屏与空闲两组 `notice.ready`，不是仅检查 204。
- **secrets**：仅用随机合成值。S-1 对话只传环境变量名，比较设备摘要并检查可见投影；S-2 检查主人直贴保存后的来源遮蔽与回复；S-3 覆盖同名替换与删除；S-4 删除代号后再次引用，派工返回 202，设备因缺失代号拒绝执行，作业终态为 `failed`。

记忆正文不经独立 API 读取。隔离观测器按派派 ID 提供以下脱敏计量，不写正文或测试密钥值。

- M-4 和 M-9 的 `memory_index` 只含 `bytes`、`items`、`duplicate_ids`、`file_pointers` 四项整数，分别核对热页字节数、有效条数、重复 ID 数和文件指针数。
- M-7 和 M-9 的 `memory_upkeep_at` 只记录最近一次自动整理实际提交变更的时间，尚无提交为 `null`。
- S-1、S-2 和 S-4 若有记忆提交，要求 `memory_canary_hits` 记录隔离宿主中合成测试明文的命中数。缺少计量时记 BLOCKED。

公开 API 不返回所有内部计数。如隔离栈已有独立观测器，可由它在运行期间原子更新 `PAICO_E2E_EVIDENCE_FILE`：JSON 顶层字段 `memory_bytes`（M-4，每个主人消息 ID 对应当轮记忆正文投影字节数；仅同进程且未重置、未压缩的连续上下文可凭同 ID 的 `memory_continued=true` 接受零字节）、`remaining_processes`（T-3，每个 Worker ID 对应停止后的残留进程数）各为 ID 到整数的映射。M-3、T-10、T-11 只用公开 API 即可判定，以下证据可选且只能补充校验：T-10、T-11 的 `tools` 按会话 ID 记录本次所有 `[动作名, HTTP 状态码]`，含失败。哈希用小写十六进制。仅收本次真实证据，不带原文、参数或凭据。M-4、T-3 缺计量证据或未启用整理时为 BLOCKED；已启用但未观察到整理时为 PARTIAL；不符预期的计数为 FAIL。不得用空响应或猜测值替代计量。

- **Q-1**：显式指定宿主引擎和模型，只做一次短问答。所有指定目标的直发问答除回读会话外，还按主人消息 ID 核对 `executions` 中实际使用的 `{engine, model}`，不可用偏好、会话配置或模型自述填充。**Q-2**：同键重投、冲突与跨会话隔离。**Q-3**：仅经授权的独占合成网页；仓库外 `PAICO_SEARCH_FIXTURE` 提供 `{query,url,code}`，查询为 `paico-` 加 32 位随机小写十六进制串，另一个独立 32 位码只在正文。按消息 ID 核对 `search_sources` 返回的真实检索 URL 数组及回答，两者必须同时命中。
- **I-6**：重投同一签名入站后拒绝唯一原卡。按任务 ID 核对 `ingress_counts`，从入站到终态的 `model/tool/memory_write/worker/outbound` 五项均为整数零。外部入口无权操作密钥的 403 另见 `TestIngressMemoryAndSecretGrants`，不是 S-4。断线重连的合成节点反例见下。

## 隔离与恢复选测

用现有工具按风险挑一条。Go 示例：仅向独占临时 PostgreSQL 注入 `SKIFF_TEST_DATABASE_URL`，`go test -count=1 -v ./server -run '^TestAdmissionDuplicateAndConcurrentDecision$'`。逐条核对精确命中与 PASS；跳过、零命中不算通过。

- 换号与离线：[Web A-1](../../apps/web/src/api/remote.test.ts) 延迟工作台、搜索及附件；同文件 `account-scoped cursor` 校验游标失效。通知选 [SSE 重连](../../apps/web/src/api/notifications.test.ts)、`TestVisibilityLeaseRejectsOldSceneAndIdleInput`、`./server/notification` 的 `TestNoticeGroupingAndTwoMinuteFallback`。均不向真实设备发推送。
- 入站并发：上述 Go 示例；回发选 `TestIMTerminalPublication`。密钥断线撤权选 `TestDeviceSecrets`。记忆并发与撤回选 `TestHostConcurrentMemoryAndWithdrawal`；会话交接历史预算选 `TestSessionHandoffHistoryBudget`。
- 设备重试选 `TestToolIntentReclaimAndIndependentCalls`，节点重连选 `./node-runner` 的 `TestWorkerQueueFIFOReplayAndOfflineCancel`。任务编号与重开选 `TestPlannedTaskOwnerAndSearch`、`TestDurableTaskLifecycle`；文件引用选 `TestCloudFileRefs`，上传期间事务隔离选 `TestUploadTransferHoldsNoAccountTransaction`；千次调度去重选 `TestCardScheduleThousandOccurrences`，单独留足超时，不代表模型吞吐。
- 升级仅用本机 Docker、缓存 `postgres:16-alpine` 和 Git 前一版基线。确认隔离后 `PAICO_E2E_ISOLATED=1 python3 tests/run.py operations/e2e/verify_upgrade.py`。在无网络、内存盘临时容器内核验个人密钥旧表移除、MCP 等合成行保留、事务回滚与备份恢复；只比密文占位和附件摘要，不验证真实历史数据、解密或文件恢复。另跑 `TestWorkspaceBaselineFreshAndIdempotent` 核对启动拒绝错校验和。不是存量库升级脚本。

## 手工验收

按[预检](../../TESTING.md#预检与补齐)准备已认证的隔离网关客户端，路径相对 `/api/v1`，按 JSON 发送，参照 [Client 与 Fixture](api_common.py)。编号套件同样要求隔离。只验配置就写入、回读并清理；验证模型效果才做真实问答。

1. **直接 API**：需派派时 `POST /bots` 在已完成首派创建的专用账号上传 `{name:本轮唯一名,host_node_id:已就绪的本人宿主}`，取 `id` 为 B。
2. **真实问答**：主人直发。每个新会话 `POST /bots/{B}/sessions` 传 `{}` 取 `id` 为 S；`POST /bots/{B}/chat` 传 `{session_id:S,message:问题,client_message_id:新32位小写十六进制串,delivery:"queue"}`。用返回的 `message_id` 匹配 `GET /sessions/{S}/messages` 中 `reply_to_message_id` 对应的已发送回复。若需审批，仅对已核准的测试动作按[原卡契约](../../server/README.md#会话决策)向 `POST /sessions/{S}/approvals/{approval_id}` 提交 `{task_id,activity_id,decision:"allow"}`。超时或只有口头承诺不算成功。
3. **收尾**：停止本轮未完活动、取消未结任务，按业务小节移除临时配置，再 `DELETE /sessions/{S}`（逐个）和 `DELETE /bots/{B}`。

### Skill 加载

`python3 tests/run.py api --case SK-1`：未挂载派派作反例，原会话验换版，卸载后新会话复查；下列手工步骤适合只验部分行为。

- **手工 API**：`POST /skills` 传 `{name:唯一名,scope:"bot",content:"生成验收简报时，首行单独写 <随机码A>"}`，取 ID K。`POST /bots/{B}/skills` 传 `{skill_id:K}`；`GET /bots/{B}/skills` 核对 K 和版本。
- **手工问答**：新会话问「写一份两行验收简报」。首行必须精确命中仅写在技能正文的 A。`PATCH /skills/{K}` 用 `content` 换成新码，核对版本递增、新会话同问只命中新码。
- **卸载**：`DELETE /bots/{B}/skills/{K}` 后列表无 K；若测问答，新会话同问两个码均不出现。最后 `DELETE /skills/{K}`。

### 记忆

- 主人在对话中让临时派派记住带随机码的短约定，确认派派资料的 `memory_updated_at` 更新。在另一个会话中询问约定，不在问题里提示随机码。结束后按公共步骤清理。
- **自动问答**：`python3 tests/run.py api --case M-1`。核对记忆时间已更新，另开会话不给提示写简报，首行须精确遵守。改同步或撤回，换 [M-2 / M-3](../memory/api/cases.py) 验旧会话改口、全文版本和撤回后不可读。

### MCP

- 本机协议：`(cd tests && python3 -B -m unittest extensions.api.test_draw)`，用[单工具夹具](../fixtures/mcp/draw.py)自测握手、清单、错授权与随机回执；`TestMCPResourceAndActions` 另验真实服务端逻辑、替身传输及跨账号同名服务、撤权旧审批。都不是云端问答。
- 夹具单独运行：在当前独立记录目录设置 `RUN_DIR`，仅内存注入本轮随机字母数字 `PAICO_DRAW_KEY`（至少 32 字符），运行 `python3 tests/fixtures/mcp/draw.py`，只绑定回环随机端口。仅 `tools/call` 生成随机码并追加 `draw.jsonl`，每行只有批次及返回码 SHA-256，行数即次数。每轮新目录，结束后停掉本轮进程；不可向云端提交此地址。短窗口同时设置 `PAICO_DRAW_BATCH` 和 `PAICO_DRAW_EXPIRES`，只允许指定批次成功一次。
- 真问答：`python3 tests/run.py api --case MCP-1`。另需经批准的独占公网 HTTPS 端点 `PAICO_DRAW_URL`（默认端口、路径 /mcp、有效证书、禁止跳转），相同工具及本轮 Bearer 授权、只读同步到本轮记录目录的空账本 `PAICO_DRAW_LEDGER`（完整文件路径）。观测器 `actions` 按主人消息 ID 记录实际远端动作名与状态的二维数组，停用、删除后各需唯一一条旧动作 404，账本仍只有启用时的一条。不得为验收修改内网防护、证书校验或开放本机。

前置：经授权的[公网 HTTPS 测试端点](../../server/README.md#账号级远程-mcp)，只提供无副作用的测试工具（例 `draw`，接受批次号，每次调用才生成随机码，可按批次核对调用次数和结果）。这不是内置服务；没有独立调用证据就不能判通过。

1. **手工 API**：`POST /mcp-servers` 传 `{name:唯一名,url:测试端点,enabled:true}` 取 ID R。`GET /mcp-servers` 核对 R 已启用、`tools` 含 `draw`、无认证值。改刷新逻辑时再 `POST /mcp-servers/{R}/refresh` 核对清单和版本递增。
2. **手工问答**：新会话问「查找服务〈名称〉的 draw，传批次〈新编号〉调用一次，只报返回码」。核对测试端该批次恰有一次 `tools/call`，回复与现场生成的随机码一致。`tools/list`、工具名或“已调用”都不算。
3. **停用反证**：`PATCH /mcp-servers/{R}` 传 `{enabled:false}`，回读确认。若测问答，新会话换批次再查，原会话再用另一批次重调原工具。核对服务仍健康、两批次均无 `tools/call`，不得复述旧码。要判定发现或拒绝逻辑，还须有脱敏调用记录证明 `find_actions` 不再命中或旧动作被拒，模型没尝试不能算拒绝。最后 `DELETE /mcp-servers/{R}` 并清理测试端批次。

## 追加回归条款

为真实线上或集成 Bug 追加编号接口回归时，在 `tests/<业务>/api/` 增加独立的单参数函数，用中文文档字符串说明可观察的结果，追加到 `CASES`，不重排旧编号。一般套件连续编号；平台套件按 `api_runner.select` 固定元组 `(1, 8, 9, 10)` 校验，P-2 至 P-7 已退役，新增时须同步在元组末尾追加新号。复用 `api_common.py` 的隔离资源和清理机制，断言使用 `require` 和固定公开说明，不拼接外部内容。同步更新 `api_runner.SUITES` 的编号下限，使用 `--list`、`--dry-run` 和单测自检后，定向复测新增编号。

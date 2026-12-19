# 派派协作（PaiCo）接口与真实问答回归

Python 3.9+ 标准库，无需安装依赖。在仓库根目录执行。按[变更影响](../../TESTING.md)选择最小用例。

## 离线自检

```sh
python3 tests/run.py api --list
python3 tests/run.py api --case M-3 --dry-run
(cd tests && python3 -B -m unittest api.test_e2e_harness -v)
```

`--list` 从模块直接生成编号清单；`--dry-run` 校验参数、用例连续性、函数签名和当前检出的服务端路由，不读取凭据、不联网。单测只在本机临时端口模拟 HTTP，不代表真实业务验收。

## 隔离实跑

**仅限可丢弃的独立测试栈和专用主人账号**，不能指向开发共享环境、生产或个人账号。账号须完成对话和执行引擎设置，云电脑就绪，不能挂接真实项目、在线个人设备、外部回调或真实密钥。独占账号串行运行；模型调用和设备执行会产生费用，任务历史、计量和审计记录可能保留。脚本不直连数据库。

通过测试机的安全环境注入以下变量，不把值写入仓库、命令行或日志：

| 变量 | 用途 |
|---|---|
| `PAICO_E2E_BASE_URL` | 必填。隔离 HTTPS 网关源站，不含路径、查询参数或用户信息。使用系统证书验证，拒绝重定向。 |
| `PAICO_E2E_AUTH_FILE` | 必填。仓库外、仅运行者可读的 UTF-8 JSON 文件路径。对象字段 `personal_access_token` 为隔离账号的个人访问令牌。 |
| `PAICO_E2E_ISOLATED` | 核对以上目标后显式设为 `1` 才允许实跑。 |
| `PAICO_E2E_ENGINE` | 可选，指定已连接的对话账号 ID（`agy` 兼容 `oauth_google`）。省略则沿用现有偏好，不改执行选择。 |
| `PAICO_E2E_MODEL` | 切换到多个模型可选的登录账号时指定精确模型 ID。Key 默认用配置的模型。 |
| `PAICO_E2E_TIMEOUT` | 可选。单次请求及单个等待条件的超时秒数，默认 180，范围 1–3600。不是整套时间上限。 |
| `PAICO_E2E_EVIDENCE_FILE` | M-4、T-3 必需的仓库外只读计数文件，其他用例可选，见下文。 |

```sh
# 在安全环境已配置上述必填变量并确认账号隔离后，按需选择一条
python3 tests/run.py api --suite memory --case M-3
python3 tests/run.py api --case T-1
python3 tests/run.py api --case I-1
python3 tests/run.py api --case S-1
# 仅准备正式发版或负责人、开发者明确要求时；脱敏报告自动归入本次运行目录
python3 tests/run.py api --suite all
```

入口通过 `/oauth2/token` 换取 `skiff.access`，到期前续换，只在内存中持有票据。测前读取对话偏好，仅在需要切换时改动并在 `finally` 恢复。每条用例独立创建带随机标记的派派；退出时清理本例的 Webhook、周期规则、密钥和会话，停止活动、取消未结任务并删除临时派派。强制杀进程、断网或权限失效可能中断清理；遇到清理或恢复失败，先在隔离账号核对临时资源及双引擎偏好，不要批量删除其他资源。

## 怎样读成绩单

标准输出为 Markdown，只有条款、状态、固定说明与单调时钟实测秒数；不记录请求体、响应正文、模型回复、网关地址或异常原文。退出码 `0` 全部通过，`1` 存在 FAIL（包括清理失败），`2` 参数、配置或初始化/偏好恢复失败，`3` 有 PARTIAL 而无失败或阻塞，`4` 有 BLOCKED 而无失败。缺共同前置条件时打印必测编号与 BLOCKED，退出 `2`；按[预检](../../TESTING.md#预检与补齐)补齐后复测。部分验证不算通过。

- **memory**：M-5 需要能返回长报告的云电脑；M-7、M-9 在已启用整理的隔离栈以新派派运行，建议设 `PAICO_E2E_TIMEOUT=1200` 覆盖默认 15 分钟检查间隔；未到整理窗口（含 6 小时冷却）记 PARTIAL，不改后台时钟。M-3 通过主人公开 API 按 ID 逐字比对两版全文，验证摘要、更正及撤回后不可读；M-9 写入 175 条，使旧条目移出热页，核验整理前后的冷热召回并计时。
- **tasks**：T-1 固定静观 45 秒；T-5 需账号下已有可执行但离线的测试设备，缺少时仍验证云端失败命令并记 BLOCKED。脚本不会主动断开设备。T-9 创建临时项目和两名派派，验证设备回执结项后同轮按 `pai:<名称>` 和 `project_id` 新开协作，无需主人二次回复；清理时先取消未结任务，再删除临时项目。T-10 以未写入协作请求的随机批次、乘积回执、接收方独立项目任务、设备回执及成员关系验收；T-11 校验主人查询随机工程路径及受限入口中文路径遮蔽。
- **ingress**：使用签名入站，不用诊断请求代替执行。I-3 验证 Webhook 和未绑定的 IM 不能获得 `full_trust`，不模拟真实本人私聊认证。I-4 需要通知 SSE 和投递服务，比较看屏与空闲两组 `notice.ready`，不是仅检查 204。
- **secrets**：仅用运行时随机生成、无实际权限的测试值。S-1 对话只传代号，比较云端哈希并检查可见投影；S-2 主动直贴会进入原消息和本轮模型输入，检查实际存库、授权、保存后原消息遮蔽、回复和长期记忆；S-3 验证交接、原字解密、轮换与删除后的不可用性。检查范围为公开 API，不宣称覆盖不可见的内部日志或物理介质。

公开 API 不返回所有内部计数。如隔离栈已有独立观测器，可由它在运行期间原子更新 `PAICO_E2E_EVIDENCE_FILE`：JSON 顶层字段 `memory_bytes`（M-4，每个主人消息 ID 对应当轮记忆正文投影字节数）、`remaining_processes`（T-3，每个 Worker ID 对应停止后的残留进程数）各为 ID 到整数的映射。M-3、T-10、T-11 只用公开 API 即可判定，以下证据可选且只能补充校验：T-10 的 `handoff_description_sha256` 按卡 ID 记录接收方实际提示头项目描述的 SHA-256；T-10、T-11 的 `tools` 按会话 ID 记录本次所有 `[动作名, HTTP 状态码]`，含失败。哈希用小写十六进制。仅收本次真实证据，不带原文、参数或凭据。M-4、T-3 缺计量证据或未启用整理时为 BLOCKED；已启用但未观察到整理时为 PARTIAL；非零计数为 FAIL。不得用空响应或猜测值替代计量。

## 手工验收

按[预检](../../TESTING.md#预检与补齐)准备已认证的隔离网关客户端，路径相对 `/api/v1`，按 JSON 发送，参照 [Client 与 Fixture](common.py)。Skill 和 MCP 没有编号套件。只验配置就写入、回读并清理；验证模型效果才做真实问答。

1. **直接 API**：需派派时 `POST /bots` 传 `{name:本轮唯一名}`，取 `id` 为 B。
2. **真实问答**：主人直发。每个新会话 `POST /bots/{B}/sessions` 传 `{}` 取 `id` 为 S；`POST /bots/{B}/chat` 传 `{session_id:S,message:问题,client_message_id:新32位小写十六进制串,delivery:"queue"}`。用返回的 `message_id` 匹配 `GET /sessions/{S}/messages` 中 `reply_to_message_id` 对应的已发送回复。若需审批，仅对已核准的测试动作按[原卡契约](../../server/README.md#会话决策)向 `POST /sessions/{S}/approvals/{approval_id}` 提交 `{task_id,activity_id,decision:"allow"}`。超时或只有口头承诺不算成功。
3. **收尾**：停止本轮未完活动、取消未结任务，按业务小节移除临时配置，再 `DELETE /sessions/{S}`（逐个）和 `DELETE /bots/{B}`。

### Skill 加载

- **手工 API**：`POST /skills` 传 `{name:唯一名,scope:"bot",content:"生成验收简报时，首行单独写 <随机码A>"}`，取 ID K。`POST /bots/{B}/skills` 传 `{skill_id:K}`；`GET /bots/{B}/skills` 核对 K 和版本。
- **手工问答**：新会话问「写一份两行验收简报」。首行必须精确命中仅写在技能正文的 A。`PATCH /skills/{K}` 用 `content` 换成新码，核对版本递增、新会话同问只命中新码。
- **卸载**：`DELETE /bots/{B}/skills/{K}` 后列表无 K；若测问答，新会话同问两个码均不出现。最后 `DELETE /skills/{K}`。

### 记忆

- **手工 API**：向临时派派 `POST /bots/{B}/memory` 传 `{content:带随机码的短约定}`，同路径 GET 的 `content` 应含该码；按公共步骤清理。
- **自动问答**：`python3 tests/run.py api --case M-1`。核对记忆首页已提交，另开会话不给提示写简报，首行须精确遵守。改同步或撤回，换 [M-2 / M-3](memory/cases.py) 验旧会话改口、全文版本和撤回后不可读。

### MCP

前置：经授权的[公网 HTTPS 测试端点](../../server/README.md#账号级远程-mcp)，只提供无副作用的测试工具（例 `draw`，接受批次号，每次调用才生成随机码，可按批次核对调用次数和结果）。这不是内置服务；没有独立调用证据就不能判通过。

1. **手工 API**：`POST /mcp-servers` 传 `{name:唯一名,url:测试端点,enabled:true}` 取 ID R。`GET /mcp-servers` 核对 R 已启用、`tools` 含 `draw`、无认证值。改刷新逻辑时再 `POST /mcp-servers/{R}/refresh` 核对清单和版本递增。
2. **手工问答**：新会话问「查找服务〈名称〉的 draw，传批次〈新编号〉调用一次，只报返回码」。核对测试端该批次恰有一次 `tools/call`，回复与现场生成的随机码一致。`tools/list`、工具名或“已调用”都不算。
3. **停用反证**：`PATCH /mcp-servers/{R}` 传 `{enabled:false}`，回读确认。若测问答，新会话换批次再查，原会话再用另一批次重调原工具。核对服务仍健康、两批次均无 `tools/call`，不得复述旧码。要判定发现或拒绝逻辑，还须有脱敏调用记录证明 `find_actions` 不再命中或旧动作被拒，模型没尝试不能算拒绝。最后 `DELETE /mcp-servers/{R}` 并清理测试端批次。

## 追加回归条款

为真实线上或集成 Bug 追加编号接口回归时，在 `tests/api/<业务>/cases.py` 增加独立的单参数函数，用中文文档字符串说明可观察的结果，在 `CASES` 末尾顺延编号，不重排旧编号。复用 `common.py` 的隔离资源和清理机制，断言使用 `require` 和固定公开说明，不拼接外部内容。用 `--list`、`--dry-run` 和单测自检后，定向复测新增编号。

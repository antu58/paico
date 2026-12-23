# 公测核心生命线定向验收

`beta-lifeline-smoke.mjs` 使用当前运行的隔离 Gateway REST 与 `/notifications/stream` SSE，不调用 Core 内部回调、不直连数据库、不模拟真实验收时的派派或设备。脚本不需要额外 npm 依赖（Node.js 20 及以上）。

## 准备

- 按[项目预检](../../../TESTING.md#预检与补齐)确认可丢弃的独立测试栈和写入、费用授权后设置 `PAICO_E2E_ISOLATED=1`。使用专用主人账号、已启用的个人记忆后台整理和可用的派派对话模型。通过环境变量注入个人访问令牌 `SKIFF_PAT`（也支持 `SKIFF_API_KEY`）或短期 `SKIFF_ACCESS_TOKEN`，不要写入仓库或日志。显式 access token 优先；未提供时脚本通过网关 `/oauth2/token` 自动兑换 PAT，无需验证码，并在有效期剩余不足 60 秒或收到 401 时续换（401 最多重试一次）。可用 `SKIFF_CLIENT_ID`（默认 `skiff-client`）、`SKIFF_RESOURCE`（默认 `${SKIFF_BASE_URL}/api/skiff`）覆盖 OAuth 参数。
- 操控套件必须指定**测试账号所属的专用在线执行设备** ID。C2 额外提供该设备上的已有测试工程根目录和真实子目录（建议测试 Codex/Agy，提前确认其原生项目归属）。脚本只请求任务只读核验，不请求修改文件、配置或权限；C5 需要能发结构化确认卡的执行器，C6 需要能执行短暂等待的执行器。
- 隔离网关使用可信 HTTPS；本地离线契约测试可用 localhost HTTP。脚本拒绝直接填写私网和链路本地 IP，不做 DNS 解析；用 `SKIFF_FORBIDDEN_HOSTS=internal.example.com,admin.example.com` 追加禁止访问的主机名（逗号或空白分隔，不含协议和路径）。不要使用生产主人的账号或非测试设备。
- M4 需另一个隔离测试账号的 `SKIFF_OTHER_ACCESS_TOKEN` 来核对跨账号拒绝。未提供仍验证无认证拒绝和 Webhook 诊断不启动轮次、不写记忆，缺的断言记 BLOCKED。

## 执行

只执行命中的套件或用例；`--suite all` 只用于正式发版准备或明确要求。前置条件不齐时按编号报告 BLOCKED，补齐后定向复测；设备缺口不阻止独立的记忆用例。

```sh
export SKIFF_BASE_URL='https://<testing-gateway>'
# 在安全的终端中注入 SKIFF_PAT / SKIFF_API_KEY 或 SKIFF_ACCESS_TOKEN；M4 另需 SKIFF_OTHER_ACCESS_TOKEN。
python3 tests/run.py e2e/lifeline/beta-lifeline-smoke.mjs --suite memory
python3 tests/run.py e2e/lifeline/beta-lifeline-smoke.mjs --suite control --node '<fixture-node-id>' \
  --root '/path/to/fixture-repo' --subdir '/path/to/fixture-repo/src'
python3 tests/run.py e2e/lifeline/beta-lifeline-smoke.mjs --suite all --node '<fixture-node-id>' \
  --root '/path/to/fixture-repo' --subdir '/path/to/fixture-repo/src'
python3 tests/run.py e2e/lifeline/beta-lifeline-smoke.mjs --case M3 --timeout-ms 180000
python3 tests/run.py e2e/lifeline/beta-lifeline-smoke.mjs C5 --node '<fixture-node-id>' --keep
```

设备和工程路径也可用 `SKIFF_TEST_NODE`、`SKIFF_TEST_PROJECT_ROOT`、`SKIFF_TEST_PROJECT_SUBDIR` 传入。每个等待阶段有可配置的有界超时；SSE 意外断流时脚本自动退避重连，收到 `ready` 后继续原等待，不清空已收事件；C6 主动断连仍由该场景显式重连并验证补同步。依赖前序场景的单项自动创建本项所需的隔离前置数据（M2/M3 先完成 M1；C3 先完成 C1）。模型输出不满足预期时报告 FAIL，而不是把未发生的工具调用当作成功。

| 剧本 | 验收证据 |
| --- | --- |
| M1 | 主人真实对话、SSE saving→saved、权威核心记忆和摘要逐字核对工程路径/API |
| M2 | 新会话追问同派派记忆，另一个测试派派按编号查询主人明确写入任务描述的资料 |
| M3 | 更正后旧约定消失、其他内容保留；正式记忆接口拒绝受管标记 |
| M4 | 未认证写入被拒，两个隔离账号先核对各自身份，副账号仅验证跨号读被拒，Webhook 诊断不发消息，记忆前后一致 |
| C1 | 明确新任务自动创建、父任务、指定设备 device_run、终态回执、父任务完成 |
| C2 | 子目录提示、实际设备回执中归整后的工程根及结果标记 |
| C3 | 主人重开保留任务编号，epoch 加一，closed_at 清空；无关事项独立编号且不重复派工 |
| C4 | 相似任务明确询问候选，任务不变且未派工 |
| C5 | 原 Worker 确认卡；主人手动 complete/cancel/reopen 幂等且不结束 Worker；原卡提交、重复拒绝、原 Worker 续跑 |
| C6 | 设备后台 running 时真实前台排队，断开 SSE 后停止生成不取消 Worker，重连 ready 后补同步，核对任务及动态投影、每条排队输入的唯一匹配回复、原 Worker 终态与历史任务内的设备活动 |

所有资源使用随机 `[BETA-SMOKE-…]` 命名前缀。默认在 `finally` 清理自己创建的 Webhook、未完成任务、会话和派派，包括已经提交但请求超时的同前缀数据；保留任务历史，不碰既有任务和派派。失败清理也会明确报错并给出本轮前缀；`--keep` 有意保留该轮数据用于排障。任务生成是实际模型行为，结果不稳定或设备不可用属于验收未通过，需查对应服务；不是契约模拟的成功证明。

## 离线契约自测

```sh
python3 tests/run.py e2e/lifeline/beta-lifeline-smoke.mjs --list
python3 tests/run.py e2e/lifeline/beta-lifeline-smoke.mjs --suite all --dry-run
node --check tests/e2e/lifeline/beta-lifeline-smoke.mjs
node --test tests/e2e/lifeline/beta-lifeline-smoke.test.mjs
```

只启动进程内随机本地端口的 mock HTTP/SSE 服务，覆盖十个场景的接口路径和载荷、参数选择、PAT 标准兑换与临期/过期/401 续换、分片 UTF-8/CRLF SSE、非主动断流自动重连与主动关闭、错误时清理与 keep，以及不删除既有非测试数据。它不替代上述真实网关/模型/执行设备的端到端验收。

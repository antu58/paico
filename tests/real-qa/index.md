# 真实问答专项

[执行流程与预算](README.md) · [验收清单](checklist.md) · [总索引](../index.md)

从仓根执行离线验收。Python 3.9+、本机 Chrome、Node 与 `NODE_PATH` 中的 Playwright。只绑定回环临时端口，浏览器用全新上下文，不需要账号、模型或模拟器。

```sh
python3 -B -m unittest discover -s tests/real-qa/e2e -v
```

| 入口 | 范围 |
| --- | --- |
| [qa-metering-proxy](e2e/meter.py) | Responses / Chat 转发、分段、真实用量与熔断 |
| [qa-orchestrator-probe](e2e/probe.py) | [合成底稿](e2e/materials.py)、[只读事件流](e2e/events.py)、[只读基线授权](e2e/baseline.py)、四线对账、[实拍与冷开](e2e/observe.cjs)、首错和总表 |
| [自检 Skill](fixtures/game-check/SKILL.md) · [只读配色 MCP](e2e/palette.py) | 仅挂载本轮，协议自测只走本机回环 |
| [qa-human-timer](e2e/timer.py) | 人工区间和标签 |
| [记录隔离](e2e/common.py) · [离线反例](e2e/test_offline.py) · [SSE 反例](e2e/test_events.py) | 使用活动 RUN_DIR；自测只用临时目录 |

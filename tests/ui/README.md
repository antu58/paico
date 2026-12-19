# 单动作与定点截图

从根目录执行。先按[变更影响](../../TESTING.md)选业务脚本，局部改动只运行目标平台、视口和状态。预览和拦截只验交互，后端写入、真实问答另按[接口选测](../api/README.md)核对。改公共组件补代表调用方，不用全量后过滤截图。新增高频路径或修复问题时，在原脚本增加可独立选择的断言和失败反例。

## Web / Electron

使用真实 Chrome，提供能解析 Playwright 的 `NODE_PATH`。按脚本头启动本机隔离预览并设置 `SKIFF_QA_URL`；Electron 另需已构建的桌面端及依赖。脚本使用独立上下文和临时用户目录。

```sh
python3 tests/run.py ui/mcp/mcp-browser.audit.cjs chrome dark refresh
python3 tests/run.py ui/chat/session-switch-browser.audit.cjs mobile light temporary-chat
```

后三项为 `chrome|mobile|electron`、`light|dark`、动作。`mobile` 是窄屏 Chrome，不是原生端。单条需命中一个场景和一张图，不能同时传 `SKIFF_QA_TARGET`。

| 页面 | 动作与必要断言 |
| --- | --- |
| [MCP](mcp/mcp-browser.audit.cjs) | `retry` 断线后重试为空；`add` 拒绝本机地址、不外发；`refresh` 失败保留旧工具、重试清除过期提示；`toggle` 版本与关闭状态；`delete` 二次确认后列表移除 |
| [会话与模型](chat/session-switch-browser.audit.cjs) | `chat` 只显示当前会话正文；`info` 信息只读；`temporary-chat` 连点不重复落库；`device-model` 设备的模型与思考选项 |

仅需整个模块时，省略后三项。例如 `SKIFF_QA_TARGET=electron python3 tests/run.py ui/mcp/mcp-browser.audit.cjs`；同时省略目标平台才是该脚本原完整矩阵。旧[空态布局](workspace/empty-center-browser.audit.cjs)按 `SKIFF_QA_CASE=web-light-zh-390` 筛视口，仍覆盖多个空态，不是单动作。无精确入口时先拆目标或定点手测，不传猜测参数。`python3 -B -m unittest discover -s tests/ui -p test_selection.py` 检查空选、错选和零命中。

## 原生与视觉

- [iOS / iPadOS](../../apps/mobile/ios/README.md#签名与测试)：选一个现有目标，`-only-testing:PaiCoUITests/MCPServersUITests/testAddFormDarkEnglish` 验空表单不可提交；`testEmptyLightChinese` 验空态；`testManagement` 保留双主题流程。看 xcresult 实际方法和附件。
- [Android](../../apps/mobile/android/README.md#定向截图)：使用独立测试包、唯一设备和新 `runId`；`McpUiTest#retryEmptyLightChinese` 验重试次数与空态，`McpUiTest#addFormDarkEnglish` 验保存禁用。按类或方法运行，不用旧截图补命中。
- 自动断言和视觉分别验收。核对实际通过名称、数量、无跳过，再查看当次目标图的主题、文案、截断、浮层边界与控件状态。原生选择器即便退出 0，零命中也不通过。截图只留在本轮记录目录。

# 身份与会话

[总索引](../index.md) · [公共环境](../shared/environment.md) · [测试清单](checklist.md)

<!-- 示例模块 auth。替换为真实工具、选择器和参数；公共配置不重复写。 -->

<!-- 单清单项目删去此注释。分端时启用下表，按项目支持端逐一填写；若无通用项，移除上方通用清单链接。

## 各端清单

| 适用端 | 清单入口 | 差异范围 |
| --- | --- | --- |
| 全端 | [共通契约](checklist.md) | 会话生命周期 |
| Web / Electron | [浏览器与桌面](checklists/web-desktop.md) | 多窗口退出同步 |
| iOS / iPadOS | [Apple 端](checklists/ios.md) | 返回手势与分屏 |
| Android | [Android](checklists/android.md) | 系统返回栈 |
| 商业端 | 共用 Web 清单 | 无独立登录流程 |
-->

## 专属前置

- 需要可独立撤销会话的沙箱用户；预检其租户、角色和撤销权限。
- 按项目授权流程将非公开测试账号映射准备到 `tests/auth/.local/accounts.json`，仅存角色与密钥引用。先验证忽略规则，缺失时回报受阻的端上用例。
- 边界测试固定时钟；回放使用 `fixtures/` 中经审查的最小事件序列，不连生产服务。

## 定向入口

在项目根执行，原生测试保留在源码工程。先按公共环境设置运行目录及输出参数。

| 行为 | 命令或入口 | 核验 |
| --- | --- | --- |
| 会话校验 | `go test ./internal/auth -run '^TestSession$' -count=1` | 以清单的子测试名进一步过滤；核对命中数与返回状态。 |
| 登录提示 | `npx --no-install playwright test -g 'expired session banner' --output="$RUN_DIR/ui"` | 确认生成真实截图，再逐张核图。 |
| 退出后的系统返回 | 测试设备系统返回手势 | 按清单人工复核。 |

<!-- 新增脚本时在此或清单中列出具体路径，如 tests/auth/api/session.py；仅建实际需要的技术层。 -->

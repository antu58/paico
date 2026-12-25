# 设备节点、托管智能体、工作文件夹与本机密钥 · Web / Electron

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

仅列 Web 与 Electron 桌面端差异行为；共通契约按主清单执行。

- [自动] `npm --prefix apps/desktop test`：退出或更新后同一隔离目录、同一账号、同哈希重连原进程，异版空闲即切、忙时最后一项结束自动切换；拒绝伪造控制、目录串用和旧账号续票，停止、切号及登出清理实例。
- [自动] `npm --prefix apps/web test -- NodeView.test.tsx`：设备详情在排空时显示自动切换提示，完成后恢复正常状态。

- [自动] `npm --prefix apps/web test -- HostExtensions.test.tsx NodeActions.test.tsx`：资料变化后设备入口可保留展示、操作授权立即失效，回读撤权移除入口；菜单按设备能力显示，发送进度、完成和取消均回到原设备。

- [实拍复核] `tests/devices/ui/device-secrets.audit.cjs` 覆盖 `phone-dark`、`electron-light` 等矩阵，核对未确认首载无添加、已确认空列表单行入口、掩码与撤权清场。
- [实拍复核] `tests/devices/ui/desktop-installs.audit.cjs`（含 `--agent-menu`）与 `tests/devices/ui/agent-more-browser.audit.cjs` 核对智能体「… → 禁用」后从「＋ → … → 启用」恢复且不重装、不退登。
- [实拍复核] `tests/devices/ui/local-setup.audit.cjs`（含 `tests/devices/ui/local-setup-electron.cjs`）、`tests/devices/ui/runner-reopen.audit.cjs` 与 `tests/devices/ui/section-help.audit.cjs` 核对本机首屏、零智能体真实 Electron 重开及三分区单问号浮层边界。
- [实拍复核] `tests/devices/ui/folder-permissions-browser.audit.cjs`（使用 `tests/devices/ui/folder-permissions.fixture.cjs`）核对 macOS 系统权限进入/折叠/刷新零主动目录扫描、单项检查不改工作文件夹。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs`（`--toolbox`、`--agent-login`、`--storage`）与 `apps/web/src/components/HostSetup.audit.cjs` 核对十帧下载不重挂按钮、GitHub/Codex 授权对齐与多盘存储余量标。
- [实拍复核] `tests/devices/ui/update-reset.audit.cjs`、`tests/devices/ui/device-cards.audit.cjs`、`tests/devices/ui/device-alias-browser.audit.cjs`、`tests/devices/ui/desktop-receive-agent-browser.audit.cjs`、`tests/devices/ui/settings-p2p-browser.audit.cjs`、`tests/devices/ui/nodes-ui-browser.audit.cjs`、`tests/devices/ui/verify_nodes_browser.py` 与 `tests/devices/ui/verify_nodes_layout.cjs` 核对手动更新、重置卡、设备卡片与节点布局。
- [自动] `apps/desktop/test/runner-config-ipc.test.cjs`、`apps/desktop/test/account-agent-ipc.test.cjs` 与 `apps/desktop/test/folder-permissions.test.cjs` 验证桌面切号 A→B→A 隔离、旧进程停止与权限批量请求拒绝。

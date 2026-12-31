# 设备节点、托管智能体、原生执行与本机密钥 · Web / Electron

- [自动] `NodeView.test.tsx` 本人实体电脑和服务器默认接单，暂停状态与在线状态独立，恢复后可操作。云电脑、临时设备和他人设备隐藏开关。
- [人工必核] 深浅色和宽窄屏检查列表与详情的「已暂停使用」、切换失败保留原值和跨端回读。仅从「···」暂停或允许使用，暂停不停止桌面宿主。
[模块索引与前置](../index.md) · [测试总索引](../../index.md)

- [自动] #1053、#1070 `node --test runtime/bot-runtime/host.test.mjs` 模拟普通 Windows 用户无符号链接权限，私有目录只接收登录资料，带条目标识的完成帧能交付短答，缺标识时拒绝。
- [自动] `TestSessionCacheChatProcess` 在 Windows 带空格的长会话路径中连续启动宿主，子进程用解析后的真实路径启动；逐次隔离登录资料，作品计入原会话。进程退出前后清缓存均无残留。
- [自动] `TestShortChatRecovery`、`TestShortChatOwner`、`TestShortChatRetry` 回放文件短暂占用和节点异常退出。重启只回收有归属且已解锁的短目录，保留原会话作品，跳过在用目录、链接和无标记目录。
- [人工必核] Windows 普通权限、无开发者模式，从带空格和中文的解压目录启动；首次登录、断网重连和连续两次心跳无终端闪现。核对登录后同渠道模型可发首条消息，关窗可恢复、托盘退出及强杀主进程后无关联子进程。

仅列 Web 与 Electron 桌面端差异行为；共通契约按主清单执行。

- [自动] #1072 `desktop-settings.test.cjs` 和 `runner-config-ipc.test.cjs` 验证查看提示不消耗首次机会，明确暂不或就绪才记录，切换网关、账号或设备均独立。

- [自动] `apps/desktop/test/folder-permissions.test.cjs` 使用隔离账号配置和虚拟卷。复核重建进程、切账号与设备、同名换卷、无法识别卷时不复用历史、重新挂载、损坏记录、重新检查覆盖旧结果。仅提示最近检查结果，不授予访问能力。不得持久化目录名、挂载源、文件名或路径，不得自动探测目录。
- [实拍复核] `tests/extensions/ui/skill-cache-browser.audit.cjs` 用隔离的本机能力回放。在线无头设备详情与列表更多逐行量测图文中线、热区和危险色，Esc 返回，远程不显示本机开关。核对信息、多盘存储、目录权限、默认对话和执行、智能体、第三方工具、环境变量顺序。默认执行只列设备目录选项，空目录不可保存。存储更多与三个新增对齐，仅打开本机存储更多时读取容量，取消确认不清理；只有本机 Mac 详情读取系统权限，切远端及无能力时不展示。重开本机和重启后恢复最近检查，未查项保持未检查。宽窄、空态与已有环境变量时，智能体、第三方工具、环境变量的新增图标横坐标一致，热区不缩。
- [自动] `apps/desktop/test/runner-profile.test.cjs`：只剩旧目录记录的账号按网关、用户、节点精确识别，不读取记录内容或恢复权限，跨站点不可认领。

- [自动] `hostSnapshot.test.ts`：重启后设备默认模型离开目录，冷启和增量接受显式选择仍可聊的派派，继承者保留模型不可用；不得越权、倒退代次或更改设备就绪状态。
- [自动] `runner-lifecycle.test.cjs`、`skill-cache.test.cjs`：执行器挂起且 Node 跨组再派生时等整树回收；忙碌旧实例断连后退出或启动器消失只停已认证的一代；回环注销无响应不拖住托盘退出。
- [自动] `npm --prefix apps/desktop test`：Windows、macOS 关闭窗口保留设备，托盘或菜单退出、父进程异常消失时即使忙碌也回收直属进程树；控制连接已断且执行器挂起时也须等到强制退出后才能重开，不影响另一目录；仅控制连接断开时同目录、同账号、同哈希重连原进程，异版空闲即切、忙时最后一项结束自动切换；拒绝伪造控制、目录串用和旧账号续票，停止、切号及登出清理实例。
- [自动] `npm --prefix apps/web test -- NodeView.test.tsx`：设备详情在排空时显示自动切换提示，完成后恢复正常状态。

- [自动] `npm --prefix apps/web test -- HostExtensions.test.tsx NodeActions.test.tsx`：资料变化后设备入口可保留展示、操作授权立即失效，回读撤权移除入口；菜单按设备能力显示，发送进度、完成和取消均回到原设备。

- [实拍复核] `tests/devices/ui/device-secrets.audit.cjs` 覆盖 `phone-dark`、`electron-light` 等矩阵，核对未确认首载无添加、已确认空列表单行入口、掩码与撤权清场。
- [实拍复核] `tests/devices/ui/desktop-installs.audit.cjs`（含 `--agent-menu`）与 `tests/devices/ui/agent-more-browser.audit.cjs` 核对智能体「… → 禁用」后从「＋ → … → 启用」恢复且不重装、不退登。
- [实拍复核] `tests/devices/ui/local-setup.audit.cjs`（含 `tests/devices/ui/local-setup-electron.cjs`）、`tests/devices/ui/runner-reopen.audit.cjs` 与 `tests/devices/ui/section-help.audit.cjs` 核对本机首屏、零智能体真实 Electron 重开及设备分区问号浮层边界。
- [实拍复核] `tests/devices/ui/folder-permissions-browser.audit.cjs`（使用 `tests/devices/ui/folder-permissions.fixture.cjs`）核对 macOS 系统权限进入/折叠/刷新零主动目录扫描、未检查与拒绝分开，单点检查不影响其他位置。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs`（`--toolbox`、`--agent-login`、`--storage`）与 `apps/web/src/components/HostSetup.audit.cjs` 核对十帧下载不重挂按钮、第三方工具刷新授权时标记忙碌、恢复后可交互，GitHub/Codex 授权对齐与多盘存储余量标。
- [实拍复核] `tests/devices/ui/update-reset.audit.cjs`、`tests/devices/ui/device-cards.audit.cjs`、`tests/devices/ui/device-alias-browser.audit.cjs`、`tests/devices/ui/desktop-receive-agent-browser.audit.cjs`、`tests/devices/ui/settings-p2p-browser.audit.cjs`、`tests/devices/ui/nodes-ui-browser.audit.cjs`、`tests/devices/ui/verify_nodes_browser.py` 与 `tests/devices/ui/verify_nodes_layout.cjs` 核对手动更新、重置卡、设备卡片与节点布局。桌面实体机标题栏通过「设备更多操作」进入，核对「暂停使用」与「客户端更新」，未确认前不触发更新。
- [自动] `apps/desktop/test/runner-config-ipc.test.cjs`、`apps/desktop/test/account-agent-ipc.test.cjs` 与 `apps/desktop/test/folder-permissions.test.cjs` 验证桌面切号 A→B→A 隔离、旧进程停止与权限批量请求拒绝。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs --brands` 核对设备默认对话与执行、智能体及登录面板中英深浅截图，已知引擎使用独立标志，自定义不冒充厂商，图标不挤压状态与操作。
- [自动] `HostExtensions.test.tsx` 核对发行入口、工作台路径和静态依赖。公开构建即使收到完整授权，也不请求外部扩展。断线后只允许同一设备的只读展示。扩展测试通过 `SKIFF_QA_HOST_FIXTURE` 注入合成详情。macOS 压缩包逐文件比对渲染目录，不能多出 `._` 资源文件。
- [自动] `npm --prefix apps/web test -- ModelPicker.test.tsx` 首项按目录选择智能体，实体、无头和云端都显示原色图标。第二项直列模型，多来源按公开名称分组，按来源键选择和回读。设备和派派摘要统一显示智能体原色图标与模型名。仅同智能体不同来源的同名模型补来源名，非默认思考强度轻标，快速仅亮闪电。窄屏保留完整模型名和操作。核对改名回读、来源失效拒绝写入、切换后清除不支持的档位。
- [自动] `npm --prefix apps/web test -- hostSnapshot.test.ts hostCommands.test.ts` 目录建议档位与生效标签独立读取，兼容旧思考字段。托管选择不传引擎、按实时授权和用途校验，不能用回退值冒充保存成功。
- [自动] `npm --prefix apps/web test -- hostCommands.test.ts` 派派和设备的无档位模型不写思考和速度，回读仅接受缺省或 off 和 standard，误报 fast 不能确认成功。
- [自动] `npm --prefix apps/web test -- ModelPicker.test.tsx` 设备详情以 `HostDevices.test.tsx` 核对刷新时保留展示并标记忙碌，确认后再交互；仅流短断不清空，系统明确断网时即使有缓存也隐藏写入口。实体机默认对话与执行分开校验配置权限。托管节点仅在明确启用托管选模且具备对话配置权限和写回授权时允许修改默认执行，不要求实体智能体权限。已选来源失效后，即使同名选项重新出现，也须标明不可用并由主人主动重选。
- [实拍复核] `apps/web/src/components/HostWorkspace.audit.cjs --brands` 逐图核对智能体图标、来源分组、两项默认设置只有目录选择和支持的参数，切换保存后重开回读，另一项不变。
- [实拍复核] `HostSetup.audit.cjs` 和 `HostWorkspace.audit.cjs --brands` 在 Chrome 与 Electron 中核对中英深浅。工具箱的 Pi、Cursor、OpenCode、GitHub Copilot 以及模型列表的 Grok 保留白标和彩色底。对实际截图断言底色与白标像素，双 OpenAI 菜单中 Pi 为紫底，Codex 仍使用自己的图标。
- [实拍复核] `tests/devices/ui/folder-permissions-browser.audit.cjs` 核五态含不存在，仅拒绝能打开系统设置。实体设备智能体帮助与初次接入均说明以当前账号直接读写文件、停止不撤销，窄窗不裁切。

# 设备节点、托管智能体、工作文件夹与本机密钥 · 共通清单

[模块索引与各端清单](index.md) · [测试总索引](../index.md)

- [自动] `TestWorkerDecisionConversationLifecycle`、`TestReauditWorkerReconcile`、`TestDispatchTaskOfflineResumeCancel`：设备离线时原卡答复入队可取消，未开始不显示执行中，ACK 不等于开跑；重连按原命令对账，已开始断线、已确认或已开工但 ACK 丢失后持续缺报仍可回收，不重复派工。
- [自动] `TestHostV1Frames`、`TestModelChannel`、`TestHostModelChannel`、`TestHostManagedModelSelection`：旧注册帧缺省字段原样往返；真实渠道名与稳定 ID 经重探测、登记、改名、节点与派派读回后保持一致；按引擎、渠道、模型隔离档位。拒绝伪造来源、标签越界、跨渠道档位与未经托管宿主确认的选择，不回显凭据。
- [自动] `TestWorkerPrivateInput`：八种本机引擎及保留适配器通过 stdin 收到含引号、换行、前导短横线和记忆的超 40 KiB 输入；进程参数不含敏感片段。首跑、续跑保留沙箱和会话绑定。
- [自动] `TestWorkerUsage`、`TestWorkerSteerUsage`、`TestWorkerLifecycleHeartbeat`：仅累计 Pi 助手结束和 OpenCode 步骤结束，Qwen、Kimi 只认有效原生统计，Codex 多次追加累计量只上报差额；未启用或非当前作业不收帧。
- [自动] `TestOversizedRouterMemoryDoesNotBlockTask`：本机长记忆保留索引线索与全文位置，默认最多注入 8 KiB 正文，不改原件。

本清单覆盖 Host v1 协议、设备密钥安全、工作文件夹授权与托管 CLI 后端契约；四端 UI 与平台能力差异见分端清单。

- [自动] `TestCloudWorkspaceErrorFrame` 云电脑准备工作区失败时仅记录 preflight 阶段、invalid_directory 类别、执行 ID 和耗时，不泄露路径与任务正文，不生成授权卡。

- [自动] `npm --prefix apps/web test -- App.test.tsx HostSetup.test.tsx -t 'granted third choice|connection notice|remote working folders|renames personal devices'` 核对有缓存断流时保留入口但不沿用授权、撤权清除、无缓存断网仅提示一次，设备菜单保留操作和改名。
- [自动] `tests/devices/api/secrets_cases.py` 经 `python3 tests/run.py api --case S-1` 与 `--case S-2` 验证 API 建密钥、对话只传代号、直贴保存隐藏来源与长期记忆仅记代号。
- [自动] `tests/devices/api/secrets_cases.py` 经 `python3 tests/run.py api --case S-3` 与 `--case S-4` 验证同名替换、删除不回显及删后派工返回 202 但设备以缺失代号拒绝执行。
- [自动] `tests/devices/api/test_secret_replay.py` 加载脱敏回放样本 `tests/devices/fixtures/secret-masking-replay.json` 验证无合成金丝雀原文回流、响应头含 `no-store` 及删后终态为 `failed`。
- [自动] `tests/devices/api/verify_nodes.py` 在独立本机栈验证节点上线、能力发现与跨账号隔离。
- [自动] `TestPiChatProbeCache`、`TestPiHostPool`：托管 Pi 同槽并发与连续聊天只探测一次版本及能力；换槽、替换、失去权限与不合格版本均不得借用旧就绪结果；工作文件夹撤销销毁热进程。
- [自动] `TestManagedCLIPiChatCapabilities` 与 `TestHostRunner`：托管 Pi 切换后不沿用旧槽对话授权，返回 `HOST_AGENT_UNAVAILABLE`；桌面撤销时推理进程退出，服务节点整理仅用宿主记忆工具。
- [自动] `go test -race -count=1 ./node-runner ./packages/host -run 'TestDesktop(Drain|Control)'`：仅通过已鉴权的本机控制通道查询版本与活跃工作；排空拒接新派工和新会话，既有执行、待决、在跑轮次及传输保留至终态；失去控制连接不取消任务，显式停止和设备撤权立即清场。
- [自动] `TestHostProtocolAdmission` 与 `TestHostDesktopReregistration` 验证旧协议以 WS 1008 拒绝、重复预登记保留节点与协议且拒绝冒充设备类型。
- [自动] `TestWorkingFolderGrantMCP` 与 `TestWorkingFoldersRevoke` 验证工作文件夹本机授权、拒绝父级/多根越权及撤销后拦截排队并停止关联进程。授权独立结项；授权回执新派的一次性作业另建任务，最终设备回执前保持进行中，成功后独立完成。
- [自动] `TestManagedCLICodexFirstLogin` 与 `TestHostRestrictedChat` 验证独立隔离目录登录、无日常配置探测及仅受支持 CLI 允许受限对话。
- [自动] `TestDeviceSecrets`、`TestSecretInjectionAndBurn` 与 `TestSecretEncodedVariants` 验证设备端加密隔离、环境变量单次注入及编码变体输出脱敏。
- [自动] `TestNodeTelemetryHeartbeatAndWorkspace` 与 `TestNodeUpdateConfirmationAndDrain` 验证本地多盘遥测去重与远程手动更新确认门禁；心跳撤回工作文件夹时，桌面端须先收到当前连接的 `host.invalidate` 再收到心跳确认。
- [人工必核] 在干净 Mac/Windows 隔离测试环境实核：设备零引擎可上线、不合成引擎或代理推理，撤销工作文件夹授权后在跑进程立即终止且原件无损。
- [人工必核] 物理设备通过统一「＋」工具箱管理第三方工具与智能体；智能体卡无开关，用「…」菜单禁用、从「＋」重新启用，不重装或退出。移除托管 GitHub 后系统 PATH 中的 `gh` 登录保持，重新添加可用。
- [人工必核] 下载期间逐帧核对按钮引用、禁用状态和样式，零闪烁、零重挂，未确认节点不可写；多盘按 `metrics.disks` 分盘显示已用与剩余两段，热插拔不重复计量。
- [人工必核] 已确认空列表才显示单行「环境变量 ⓘ / ＋ 添加」，帮助独立可点；非空只留加号和原操作，删空恢复单行。短断流保布局不写；断网与设备离线分开，离线页只有必要状态和操作，无重复说明，撤权或切号清敏感数据。

- [自动] `go test -race -count=1 ./node-runner -run '^TestSeat'` 换机排空可撤销，不触发更新，不接受新工作，旧代次不能撤销新排空；踢出通知停止重连。
- [自动] `TestSeatTransfer` 浏览器作为文件发送端或手机作为接收端，传输期间不可推荐；排空阻止新传输，原任务结束自动交接。

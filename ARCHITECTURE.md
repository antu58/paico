# 派派协作（PaiCo）架构
## 产品目标
派派协作让普通用户和开发者用一句话开始，也能把长期任务交给多位派派分工、交接与复核。用户可追踪、决策或叫停，主人可在对话中让派派查证、更正和撤回跨工程记忆。原生 Agent 在用户实体电脑上直接工作，云端提供隔离的工作区。四端工作台以派派为入口，主会话固定，话题和草稿按会话隔离。聊天顶部的艾拉按本派派各会话的执行、思考与闲置状态展示，切换话题不重置。
## 核心信条

- 原生优先：优先系统与 Agent 原生能力，放弃复制工作区和仿造执行环境的统一外壳。
- 事实闭环：优先单一事实源与可验证的最终消费，放弃无人使用的预留字段与多端猜测。
- 内核聚焦：优先记忆与任务协作，放弃把操作教程和历史台账塞进常驻提示词。
- 单层守门：优先在掌握事实的边界裁决一次，放弃业务层重复猜测来源与叠锁。
- 安静默认：优先按意图触发扫描、索权与唤醒，接受首次使用时的等待。
- 推翻清场：探索期优先即时拆净新老双轨，放弃无消费者的兼容包袱，保留安全拒绝与回归证据，不留技术债。
## 架构错题本

| 字段 | 决策速查 |
| --- | --- |
| 编号与状态 | `AL-001 · Superseded` |
| 原设计设想 | 用文件夹白名单、整目录临时副本与回写保护实体机原件。 |
| 真实代价 | 重复系统授权，复制大工程昂贵，回写还会与原地编辑冲突。 |
| 现行红线 | 铁律 3、4：实体机按系统账号原生执行，文件交付另验目标。 [实体执行](node-runner/README.md#本机原生执行) |
| 编号与状态 | `AL-002 · Superseded` |
| 原设计设想 | 用 review_only 保留本地 diff 等人审阅。 |
| 真实代价 | 四端都不能消费差异，升级重建旧作业还有误写原件的风险。 |
| 现行红线 | 铁律 1、5：旧只审请求终止重发，不能翻译为原地直写。 [决策恢复](server/worker_decisions.go) |
| 编号与状态 | `AL-003 · Superseded` |
| 原设计设想 | 启动时预检目录，保留工具的权限错误供终态索权。 |
| 真实代价 | 未检查被画成拒绝，临时目录失败或重试已成功仍弹 macOS 权限卡。 |
| 现行红线 | 铁律 4、6：只在明确操作时检查，未知和拒绝分开显示。仅本机受保护目录仍阻塞当前任务时索权，重试成功或另因结束清除旧错误。 [设备清单](tests/devices/checklist.md) |
| 编号与状态 | `AL-004 · Superseded` |
| 原设计设想 | 常驻棋谱，无工具轮也注入教程，私有 MCP 重读规则，保留 8 KiB 历史路径台账。 |
| 真实代价 | 无关上下文挤占对话预算，同一约束多处维护。 |
| 现行红线 | 铁律 3：只给基础规则与本轮契约，按需发现细节。 [运行时](runtime/bot-runtime/README.md) |
| 编号与状态 | `AL-005 · Avoided` |
| 原设计设想 | Webhook 已过信任准入后，在业务层按来源再拦一次。 |
| 真实代价 | 评审发现会误挡已批准请求，使同一授权有两个答案。 |
| 现行红线 | 铁律 4：入口裁决准入，资源层只核对象、代次与独立授权。 [入口边界](tests/ingress/checklist.md) |
| 编号与状态 | `AL-006 · Superseded` |
| 原设计设想 | 里程碑、自愿资源租约和同步短答分别承担进度、占用与反馈。 |
| 真实代价 | 与任务动态和异步回执重复，调用方还要协调多套生命周期。 |
| 现行红线 | 铁律 1、7：协作沿任务与动态交接，不另立业务协议。 [任务清单](tests/tasks/checklist.md) |
| 编号与状态 | `AL-007 · Superseded` |
| 原设计设想 | 个人记忆另建 topic 子系统，并与历史记录双轨写入。 |
| 真实代价 | 改口与撤回要对齐两份事实，旧内容可能再次被召回。 |
| 现行红线 | 铁律 1、7：按已提交记忆版本读取，话题与聊天历史不作第二写源。主人通过对话查改，信息页只显示最后更新时间。 [记忆清单](tests/memory/checklist.md) |
| 编号与状态 | `AL-008 · Superseded` |
| 原设计设想 | 把产出字段、声明动作或存库视作交付。 |
| 真实代价 | 远程 MCP 缺 Host 投影，Web 丢技能范围，托管执行因缺少技能读取链路而拒绝整项任务，设备假收附件，Android 锁死受阻任务。 |
| 现行红线 | 铁律 1：从输入追到每端可观察行为，无消费就撤下声明或明确拒绝。发行版验包以实际加载的入口及路由为准。 [分端回归入口](tests/index.md) |
| 编号与状态 | `AL-009 · Superseded` |
| 原设计设想 | 保留 HTTP 对话入口、共享云执行分支和历史字段，方便日后复用。 |
| 真实代价 | 生产构建只接入 Host，旧测试却能独自构造共享租户，空写与伪覆盖掩盖真实边界。 |
| 现行红线 | 铁律 1、7：从生产入口验证可达性，先解耦上传、凭据清理和隔离原语，再移除闲置链路与存储。 [宿主与存储退役评审](arch/reviews/host-cleanup.md) |
| 编号与状态 | `AL-010 · Superseded` |
| 原设计设想 | 拆掉目录沙箱和授权表就能恢复原生执行。 |
| 真实代价 | 设备规则仍要求绑定，恢复又说「No new permissions.」，普通读取反复索权，未读也按成功结项。 |
| 现行红线 | 铁律 1、7：退役控制面须同步清扫工具契约、执行与恢复提示，回放到真实读取和失败结算。 |
| 编号与状态 | `AL-011 · Superseded` |
| 原设计设想 | 仅原始直发可写记忆，用同轮主人消息证明提交。 |
| 真实代价 | 已准入的回执和续跑不能记住结论，静默协作没有可配对的主人消息。 |
| 现行红线 | 铁律 1、4：入口决定准入，放行后不按来源或轮次降权。凭据禁写，提交和通知绑定同一成功轮次。 [写入评审](arch/reviews/memory-write.md) |
| 编号与状态 | `AL-012 · Superseded` |
| 原设计设想 | 工具只声明非空字符串，校验失败统一报拒绝。 |
| 真实代价 | 多行、超长与权限错误无法区分，模型无法纠正输入。 |
| 现行红线 | 铁律 1、5：消费端硬约束完整写入模型契约，格式、安全、冲突与存储失败分码，诊断不含正文。 |
| 编号与状态 | `AL-013 · Superseded` |
| 原设计设想 | 将回执和原请求一并标为仅供参考，防止把设备输出当成指令。 |
| 真实代价 | 工具已放行，派派仍误判无权保存知识，汇报的任务状态与自动结项冲突。 |
| 现行红线 | 铁律 1、4：回执续办原任务，以本轮工具为准；仅隔离不可信正文，不重判原请求。 |
| 编号与状态 | `AL-014 · Superseded` |
| 原设计设想 | 附件上传落盘后，将文件名和路径写进对话上下文。 |
| 真实代价 | 禁用读图工具后，模型只收到文字引用，看不到截图却仍能猜答。 |
| 现行红线 | 铁律 1：从客户端上传追到推理请求实际携带像素或内容；不能读取就明示，不能靠开放文件权限补救。 |
| 证据 | [原生 CLI 回环](runtime/bot-runtime/host-images.test.mjs)与[会话接续](arch/reviews/chat-recovery.md)。历史图只能占剩余容量，旧轮引导不能打断新轮。 |
| 编号与状态 | `AL-015 · Superseded` |
| 原设计设想 | 以 CLI 功能开关的探测结果判断模型看不到原生工具。 |
| 真实代价 | Codex 0.180.0 的模型预设仍在 `additional_tools` 声明执行与协作工具，调用会中断对话。 |
| 现行红线 | 对话按指定模型隔离工具配置，以实际模型请求验证可见工具，意外原生事件仍拒绝（铁律 1、3）。 |
| 证据 | [带图回环](runtime/bot-runtime/host-images.test.mjs) · [#999 托管 Pi 联网实载、调用与回读](runtime/bot-runtime/managed-web.test.mjs) |
| 编号与状态 | `AL-016 · Superseded` |
| 原设计设想 | 用派工时的排队状态描述当前进度，靠任务描述传递对话里已看过的图片。 |
| 真实代价 | 设备启动后仍回复排队，执行器收不到原图。 |
| 现行红线 | 铁律 1、4：受理只证明已提交，进度以执行动态为准。原图引用绑定本轮消息，按目标设备核验实际文件。 |
| 证据 | [派工回执](server/device_handoff_test.go)与[原图派工](server/device_images_test.go) |
| 编号与状态 | `AL-017 · Superseded` |
| 原设计设想 | 桌面退出时断开控制连接，保留设备进程供重连。 |
| 真实代价 | macOS 空闲子进程在应用退出 30 秒后仍由系统托管，更新时需要手动回收。 |
| 现行红线 | 铁律 3、5。以启动时专属管道识别父进程退出，只排空直属实例，控制连接仍可重连。 |
| 证据 | [桌面生命周期回归](apps/desktop/test/runner-lifecycle.test.cjs) |
| 编号与状态 | `AL-018 · Superseded` |
| 原设计设想 | 最后一条设备状态代表安装进度，重连有注册代次就能清除备份。 |
| 真实代价 | 直属设备排空覆盖安装状态，旧连接仍可误确认新版健康。 |
| 现行红线 | 铁律 1、5。Core 保留安装状态并继续回应排空，桌面只确认已注册且未排空的目标构建，超时保留回退能力。 |
| 证据 | [重连结算](server/node_update_test.go)与[健康回执](apps/desktop/test/app-updater.test.cjs) |
| 编号与状态 | `AL-019 · Superseded` |
| 原设计设想 | 用英文错误和全部工具字段反推参数错误。 |
| 真实代价 | 路由禁用字段和嵌套下标丢失，原始错误可仿冒契约提示。 |
| 现行红线 | 铁律 3、4。校验点只传固定分类和可信提示，Host 对未分类错误统一降级。 |
| 证据 | [工具续轮与日志](server/audit866_host_test.go) |

| 编号与状态 | `AL-020 · Superseded` |
| --- | --- |
| 原设计设想 | 固定墙钟限制设备执行，自动任务按全代失败记录结算。 |
| 真实代价 | 活跃编译仍被截断；同任务续跑成功后，旧失败仍阻止结项。 |
| 现行红线 | 铁律 1、5。子进程输出刷新空闲期限，总时长另设上限；仅后发成功执行可覆盖先前设备失败，须等本代回执与阻断清空。 |
| 证据 | [执行计时](node-runner/worker_failure_test.go)与[续跑结算](server/dispatch_task_test.go) |
| 编号与状态 | `AL-021 · Superseded` |
| 原设计设想 | 用目录首项补速度，标准执行省略服务档位，持锁等待托管选模。 |
| 真实代价 | 快速可能被显示成标准。本机已有快速偏好时请求仍加速，连续保存也可能被前一帧阻塞。 |
| 现行红线 | 铁律 1、5。速度由明确选择决定，验证最终请求，事务外解析后复核宿主代次。 [选模评审](arch/reviews/model-speed.md)、[执行回环](node-runner/model_catalog_test.go)、[连续保存](server/managed_host_test.go) |
| 编号与状态 | `AL-022 · Superseded` |
| 原设计设想 | 消息提醒统一使用固定文案，防止原文进入推送通道。 |
| 真实代价 | 即使系统允许预览，主人也无法从通知区分同一派派的消息。 |
| 现行红线 | 铁律 1、4。服务端按意图绑定的消息生成脱敏摘要，推送和桌面共用。系统隐藏预览只限制展示，不能代替发送前的内容筛选。 [消息提醒回归](server/notification/push_dispatcher_test.go) |
| 编号与状态 | `AL-023 · Superseded` |
| 原设计设想 | 根据固定云设备名把成功活动的目录替换为工作区根。 |
| 真实代价 | 项目授权扩大到同一工作区的其他目录，动态设备名也无法可靠表达信任。 |
| 现行红线 | 铁律 1、4。沿用活动实际目录，连接决定受信能力，接收不授予读取权。 [评审](arch/reviews/t080.md)与[授权回归](server/message_resources_test.go) |
| 编号与状态 | `AL-024 · Superseded` |
| 原设计设想 | 把内联预算当作执行上限，工具超限后只返回失败。 |
| 真实代价 | 已发生的远端操作不能安全重放；过长派工与回执丢失尾部。 |
| 现行红线 | 铁律 1、5。授权原件与有界展示分开，验证[执行、回执与续轮](server/long_device_test.go)实际读回。 |
| 编号与状态 | `AL-025 · Superseded` |
| 原设计设想 | 按消息类型或派派的重要性标记决定提醒。 |
| 真实代价 | 普通回执挤动列表，实际结项却因标记为普通而漏推。 |
| 现行红线 | 铁律 1、4、6。Core 只给原待决卡和有本轮证据的重要结果创建提醒。普通结论随可见消息事务消费，按本代实际结项兜底，同轮只发一次。普通进度不推。 [输出评审](arch/reviews/t082.md)与[提交回放](server/output_test.go) |
| 编号与状态 | `AL-026 · Superseded` |
| 原设计设想 | 用历史快照验证出字，以设备忙闲决定前台等待。 |
| 真实代价 | 终态掩盖代理缓冲；设备忙时追问等待被隐藏，旧取消卡挤到新轮底部。 |
| 现行红线 | 铁律 1、5。按原生事件隔离正文，在[模型生成中核验](arch/reviews/t096.md)各端反馈。按消息对账乐观泡，按会话、轮次和序号合流。设备卡不裁决前台，打断传到上游，隔离旧帧。 |
| 编号与状态 | `AL-027 · Superseded` |
| 原设计设想 | 合并智能体与渠道，云端隐藏智能体，来源失效时改用其他默认。 |
| 真实代价 | 同名模型难辨账号，切换宿主丢失执行者信息，失效覆盖可能跨账号派发。 |
| 现行红线 | 铁律 1、5。目录提供智能体和能力。各端按智能体、来源分组模型、推理参数和独立执行权限配置，按来源键保存和路由，区分自身回推与外部冲突，来源失效停止派发。执行权限只取适配器声明，原卡只答本作业本次请求，取消或超时失效。单次执行以作业快照为准，不改默认、不降档。见[选模评审](arch/reviews/unified-model.md)。 |
| 编号与状态 | `AL-028 · Superseded` |
| 原设计设想 | Linux Server 每次由外部进程注入访问票并持续续票。 |
| 真实代价 | 标准包缺少恢复入口，服务重启后需要再次验证。 |
| 现行红线 | 铁律 1、5。绑定原节点，独占轮换，持久提交后才发布新票。见[无头登录](arch/reviews/linux-session.md)。 |
| 编号与状态 | `AL-029 · Superseded` |
| 原设计设想 | 跨派定向只交任务，派派只负责新建话题。 |
| 真实代价 | 双方缺少独立的回看入口，派派能开话题却不能收尾。 |
| 现行红线 | 铁律 1、5。定向协作按任务复用双方话题，回执沿原卡返回；归档、恢复与删除闭环，破坏性操作确认后复核归属与占用，主会话受保护。[协作](tests/tasks/checklist.md)与[生命周期](server/topic_lifecycle_test.go) |
| 编号与状态 | `AL-030 · Superseded` |
| 原设计设想 | 登录复用进程环境，以终端断开代表结果。 |
| 真实代价 | 设备代理未生效，短密码回显，失败只剩 EOF，成功收尾也会闪断连。 |
| 现行红线 | 铁律 1、4、5。只向登录子进程投递主人代理，输出跨片脱敏，按会话核对退出原因与就绪探测。[登录回放](tests/devices/checklist.md) |
| 编号与状态 | `AL-031 · Superseded` |
| 原设计设想 | 静态位置复用旧平面预设，只有带拍摄参数的头像播放工作动作。 |
| 真实代价 | 同屏出现两种形象，工作图集单帧 108×72 在桌面 2 倍屏被放大到 186×124。 |
| 现行红线 | 铁律 1、7。旧标识仅解析身份，立体成片和工作图集共用颜色与饰品，按实际屏幕像素验收。[头像评审](arch/reviews/pai-portraits.md) |
| 编号与状态 | `AL-032 · Superseded` |
| 原设计设想 | 用静态作品和文件卡承载界面与动效预览。 |
| 真实代价 | 交互能力难发现，微调也容易绕到设备作业和文件传输。 |
| 现行红线 | 铁律 1、3、5。主对话直接预览，主人明确定稿后才派工改代码。仅隔离运行已授权的完整作品，普通文件保持原卡。见[内联画布评审](arch/reviews/inline-canvas.md)。 |
| 编号与状态 | `AL-033 · Superseded` |
| 原设计设想 | 沿用连接和作业标识结算每次结果，内部通知统一禁停设备。 |
| 真实代价 | 迟到的旧稿会唤醒下游，失效分支的旧进程仍在写入。 |
| 现行红线 | 铁律 1、4、5。回执逐次核对决定编号，确认收件不能代替执行结果。失效通知仅授予原分支、本派派、本次执行的停止权。见[回执和结项评审](arch/reviews/release-976.md)。 |
| 编号与状态 | `AL-034 · Superseded` |
| 原设计设想 | 文件数和源码片段命中就能证明应用组合与公共快照完整。 |
| 真实代价 | 同名改动未被发现，重命名和新增资源会让衍生目标断编或漏图。 |
| 现行红线 | 铁律 1、3、7。按目标静态编译唯一入口，按路径、模式和内容核验公共输入，复查成品资源和缺依赖反例。[共享源评审](arch/reviews/shared-sources.md) |
| 编号与状态 | `AL-035 · Superseded` |
| 原设计设想 | 每次发消息都等所有打开的隔离画布回报状态。 |
| 真实代价 | 没有输入的预览也需要等待，逐个询问不能替代保存和撤权校验。 |
| 现行红线 | 铁律 2、4。只由可信宿主确认没有待交付输入。未知状态仍等候，未保存编辑和撤权仍按[画布会话](apps/web/src/api/canvasState.ts)处理。 |
| 编号与状态 | `AL-036 · Superseded` |
| 原设计设想 | #1001 定时任务只在结项时汇报，待答主人卡占用整次运行。 |
| 真实代价 | 每日早报留在截断的活动预览里，结项会停掉后续巡检，未答卡会挤掉次日运行。 |
| 现行红线 | 铁律 1、5、6。周期汇报按本次运行核验并提醒，空报静默。主人问题按原卡续轮，工具参数不得进入正文。[周期汇报回放](server/periodic_delivery_test.go) |
| 编号与状态 | `AL-037 · Superseded` |
| 原设计设想 | 托管设备也先按本机默认引擎检查可执行性。 |
| 真实代价 | 升级后旧引擎和重选标记挡住有效的平台默认，设备详情和实际派工不一致。 |
| 现行红线 | #1003 铁律 1、7。托管模型的展示和派发只认受信来源，显式选择失效或停用不得改投。见[托管执行回放](server/managed_host_test.go)。 |
| 编号与状态 | `AL-038 · Superseded` |
| 原设计设想 | 声明主人卡可写 4000 字，后端仍套用通用短字段检查。 |
| 真实代价 | 合法中文长卡被拒，纠错信息无法定位原因。 |
| 现行红线 | #1009 铁律 1、4。主人卡从工具到原卡按同一字符上限验收，按已授权目标返回字段提示。见[周期回放](server/periodic_delivery_test.go)。 |
| 编号与状态 | `AL-039 · Superseded` |
| 原设计设想 | 每轮带上人设副本、记忆热页和所有已挂载技能正文，用户只看最终回复。 |
| 真实代价 | 日常问候也占用大量上下文，大技能挤掉历史甚至超过宿主帧上限，连续用工具时用户无法判断进度。 |
| 现行红线 | #1032 铁律 1、4、6。身份只取 SOUL，长期记忆和技能按需取用，读取时复核授权和版本。公开过渡正文按序保留，轻量工具同轮一行，关键动作沿用原卡。见[对话上下文与进度评审](arch/reviews/chat-pull.md)。 |

合流时保留共享源 AL-034。以下同号规则只改编号，原文与回放不变。

- [裁决 c79e67ae1eb9:AL-034](arch/reviews/shared-sources.md) 空画布发送改为 AL-035。
- [裁决 8b50f9349e32:AL-034](arch/reviews/shared-sources.md) 周期汇报改为 AL-036。
- [裁决 a34a71e7ca01:AL-034](arch/reviews/shared-sources.md) 托管执行改为 AL-037。

### 评审触发条件

新增字段、跨端状态或提示词先核生产者、权威落点与实际消费；可逆小修直接选测。协议、不可逆操作与重大跨模块改动先写[一页评审](arch/reviews/native-host.md)，核不做、原生替代、失败与恢复。跨派正文与附件授权见[长文评审](arch/reviews/long-text.md)。与红线冲突先请负责人裁决；拆旧或拦截后按新编号补记。

<details>
<summary>逐条核对 #976 合流前的编号、含义和证据</summary>

[规则对照和复现依据](arch/reviews/release-976.md)

[裁决 60029d01bb04:AL-001](arch/reviews/release-976.md)

[裁决 60029d01bb04:AL-002](arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-003](arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-003](arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-003](arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-003](arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-003](arch/reviews/release-976.md) · [裁决 8664181030b5:AL-003](arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-003](arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-003](arch/reviews/release-976.md) · [裁决 e2a76e488191:AL-003](arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-003](arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-003](arch/reviews/release-976.md) · [裁决 9cef703c7da7:AL-003](arch/reviews/release-976.md) · [裁决 a9b926bccc71:AL-003](arch/reviews/release-976.md) · [裁决 109c9717e59a:AL-003](arch/reviews/release-976.md) · [裁决 4d0dcbca512c:AL-003](arch/reviews/release-976.md) · [裁决 c46cf78b8312:AL-003](arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-003](arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-003](arch/reviews/release-976.md) · [裁决 e050522c32d6:AL-003](arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-003](arch/reviews/release-976.md)

[裁决 60029d01bb04:AL-004](arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-007](arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-007](arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-007](arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-007](arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-007](arch/reviews/release-976.md) · [裁决 8664181030b5:AL-007](arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-007](arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-007](arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-007](arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-007](arch/reviews/release-976.md) · [裁决 109c9717e59a:AL-007](arch/reviews/release-976.md) · [裁决 4d0dcbca512c:AL-007](arch/reviews/release-976.md) · [裁决 c46cf78b8312:AL-007](arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-007](arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-007](arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-007](arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-008](arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-008](arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-008](arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-008](arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-008](arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-008](arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-008](arch/reviews/release-976.md) · [裁决 e2a76e488191:AL-008](arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-008](arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-008](arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-008](arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-008](arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-008](arch/reviews/release-976.md)

[裁决 c8f55e275e14:AL-017](arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-017](arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-017](arch/reviews/release-976.md)

[裁决 c8f55e275e14:AL-018](arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-018](arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-018](arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-025](arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-025](arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-025](arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-025](arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-025](arch/reviews/release-976.md) · [裁决 8664181030b5:AL-025](arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-025](arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-025](arch/reviews/release-976.md) · [裁决 e2a76e488191:AL-025](arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-025](arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-025](arch/reviews/release-976.md) · [裁决 9cef703c7da7:AL-025](arch/reviews/release-976.md) · [裁决 a9b926bccc71:AL-025](arch/reviews/release-976.md) · [裁决 109c9717e59a:AL-025](arch/reviews/release-976.md) · [裁决 4d0dcbca512c:AL-025](arch/reviews/release-976.md) · [裁决 c46cf78b8312:AL-025](arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-025](arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-025](arch/reviews/release-976.md) · [裁决 e050522c32d6:AL-025](arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-025](arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-026](arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-026](arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-026](arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-026](arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-026](arch/reviews/release-976.md) · [裁决 8664181030b5:AL-026](arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-026](arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-026](arch/reviews/release-976.md) · [裁决 e2a76e488191:AL-026](arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-026](arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-026](arch/reviews/release-976.md) · [裁决 9cef703c7da7:AL-026](arch/reviews/release-976.md) · [裁决 a9b926bccc71:AL-026](arch/reviews/release-976.md) · [裁决 109c9717e59a:AL-026](arch/reviews/release-976.md) · [裁决 4d0dcbca512c:AL-026](arch/reviews/release-976.md) · [裁决 c46cf78b8312:AL-026](arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-026](arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-026](arch/reviews/release-976.md) · [裁决 e050522c32d6:AL-026](arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-026](arch/reviews/release-976.md)

[裁决 e2f978ef7407:AL-027](arch/reviews/release-976.md) · [裁决 2966b1f79c00:AL-027](arch/reviews/release-976.md) · [裁决 178f93a83d40:AL-027](arch/reviews/release-976.md) · [裁决 c8f55e275e14:AL-027](arch/reviews/release-976.md) · [裁决 8a310ff431c8:AL-027](arch/reviews/release-976.md) · [裁决 8664181030b5:AL-027](arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-027](arch/reviews/release-976.md) · [裁决 43e16d3e8c32:AL-027](arch/reviews/release-976.md) · [裁决 e2a76e488191:AL-027](arch/reviews/release-976.md) · [裁决 4a8e837793b7:AL-027](arch/reviews/release-976.md) · [裁决 bdd79a5fac69:AL-027](arch/reviews/release-976.md) · [裁决 109c9717e59a:AL-027](arch/reviews/release-976.md) · [裁决 4d0dcbca512c:AL-027](arch/reviews/release-976.md) · [裁决 c46cf78b8312:AL-027](arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-027](arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-027](arch/reviews/release-976.md) · [裁决 28f7e923d79e:AL-027](arch/reviews/release-976.md)

[裁决 c8f55e275e14:AL-029](arch/reviews/release-976.md) · [裁决 60029d01bb04:AL-029](arch/reviews/release-976.md) · [裁决 2cc75179daab:AL-029](arch/reviews/release-976.md) · [裁决 cb3c322e105e:AL-029](arch/reviews/release-976.md)

</details>

# 运维台、配额、边缘网关与升级恢复 · 测试清单

- [自动] #1052 Identity `TestOperationsRoles`、`TestOperationsTokenBinding`、`TestOperationsSession`：近期验证的管理员按用户原子替换角色并审计；三项叠加不升管理员，撤权、禁用即时生效。入口与发布探针分开；销售可管理邀请码，不可改注册策略、读取完整用户或令牌。
- [实拍复核] #1052 `tests/operations/ui/operations-users-browser.audit.cjs` 隔离 Chrome 深浅：管理员按用户多选、保存重开、清空。

- [人工必核] 隔离检出以 `umask 077` 准备构建上下文，以最终镜像运行身份实读入口及依赖，遇 `EACCES` 阻断。重建上游使地址改变，核边缘实际连接新实例、原路径无 502 且拒绝行为不变。
- [自动] `IdentityPage.test.tsx`、`HostExtensions.test.tsx`：默认只有用户管理、注册策略与邀请码、推荐技能、消息推送四个同级页面。扩展页默认只允许确认授权的网页管理员，显式声明模型或销售角色的页面可按授权并集从导航和 hash 在主区打开静态扩展页，拒绝覆盖内置页、重复或 URL 标识，失权立即回用户管理，未获授权只显示 404。扩展行操作仅传 Identity sub 与该行姓名、邮箱，缺少 sub 或未授权不渲染。扩展子页独占主区，原表隐藏且不可聚焦，返回或撤权恢复滚动位置与焦点，恢复授权不自动重开。
- [自动] #1058 `api.test.ts`、`IdentityPage.test.tsx`：后台超时后按需续期，跨标签并发 401 与隐蔽 404 的身份探测即使晚于轮换完成，同批请求也只轮换一次、逐个重试一次；下一轮拒绝仍可续期。销售与模型角色续期时核对本人和原有权限，部分撤权不得重放写入。验证码错误不触发轮换，断网不登出；失效、撤权或换号立即清除已打开的面板并引导登录，未授权入口始终 404。
- [自动] `RegistrationPanel.test.tsx` 核对三种注册策略、仅邀请码模式显示个人名额、保存失败保留草稿、近期验证后重放原写入。管理员建码校验人数和有效期，完整码仅在服务端返回时可复制。列表和使用明细按服务端分页，筛选重置页码，个人码以上限调整后的结果展示。作废须按记录 ID 二次确认，取消零写入，限流按 `Retry-After` 提示等待时间，作废后不可复制或重复提交。
- [实拍复核] `tests/operations/ui/operations-forms-browser.audit.cjs` 的 `registration` 场景在隔离 Chrome 切换模式、设名额、创建和复制合成码、筛选、看使用明细与作废。逐图核对深浅、宽窄和中英文，筛选与操作不裁切，弹窗不越界，作废后只见已作废状态，无完整码残留。桌面收窄至 872px 时，10 位剩余次数保持整行，500 字备注可在明细中读全。
- [自动] `UsersPanel.test.tsx`：切回前台自动更新当前页，不展示手动刷新；每行仅一个更多入口，禁用账号不能改角色或创建令牌，自己和最后一名启用的管理员禁止降权与禁用。切换管理员需点名确认，降权说明立即下线，取消不写，失败保留原角色，成功仅 PATCH 指定用户的 is_admin，列表刷新失败时保留更新响应中确认的角色。保留令牌、启停和分页。
- [实拍复核] `tests/operations/ui/operations-users-browser.audit.cjs`：隔离 Chrome 中英文宽窄深浅，逐图核对四页和两页合成扩展同级、主区铺满、窄屏导航换行、无水平裁切，用户行仅含身份和状态等公共信息，按姓名或联系方式筛选本页，推送环境以已保存配置为准。核对更多菜单与确认框无越界，键盘可选，Esc 取消、保存成功和请求失败后均归焦原行的更多按钮，取消和失败不误报成功，权限撤销后不残留操作与内容，带桌面宿主标识时即使授权也无扩展。

[模块索引与前置](index.md) · [测试总索引](../index.md)

本清单覆盖 `/operations/` 访问边界、云空间配额、Nginx 边缘与 Web 镜像、网关合同及数据库单基线升级恢复。

- [实拍复核] #1055 `verify_operations_browser.cjs` 访客直达 `/operations/#users-panel` 和多级尾斜杠，真实 404 不跳转，艾拉插图可解码、读屏含 404、仅首页链接可聚焦并回到根路径。逐图核对 1420×742、390、320 和矮屏深浅色，中英文无裁切、横滚或旧头像。管理员入口仍为 200，非页面 API 保留原错误。
- [自动] `tests/operations/api/test_redis_auth.py` 扫描当前发行版全部 Compose、部署模板和脚本，服务端与探针禁止用参数传 Redis 口令；数组、跨行和变量插值反例均须拦截。
- [人工必核] 用一次性 Redis 和合成口令核未认证返回 NOAUTH、认证返回 PONG、探针 healthy；进程参数、容器 Cmd/Args、探针与日志无口令，清理隔离资源。
- [自动] `tests/operations/api/cases.py` 经 `python3 tests/run.py api-read --case P-1` 验证匿名访问 `/operations`、`/operations/` 及静态资源均返回 404 且拒绝重定向。
- [自动] `tests/operations/api/cases.py` 经 `python3 tests/run.py api --case P-8`、`--case P-9` 与 `--case P-10` 验证未知节点/额外参数拒绝、合成桌面受理 `checking` 与桌面重登记保留能力。
- [自动] `deploy/test_contract_checks.py` 与 `deploy/verify_gateway_contract.py` 验证运行中 Core 操作清单与 Gateway 容器实际挂载逐项一致，缺失 `manageDeviceTool` 反例必败。
- [自动] `tests/operations/api/verify-nginx.py`（依赖 `tests/operations/api/web_image.py`）构建真实 Web 镜像并在隔离 Nginx 核对 local 与自托管入口 200、首建 PNG 可解码、编辑器可用及相邻未知资源 404。
- [自动] `tests/operations/e2e/verify_upgrade.py` 与 `TestWorkspaceBaselineFreshAndIdempotent` 分别核验设备密钥迁移的历史前后快照（离线 PostgreSQL 回滚、备份恢复、保留合成行）和当前启动拒绝错误基线校验和。历史演练仅需对应 Git 对象，不依赖今天的建库文件。
- [自动] `tests/operations/api/verify_quota_registration.py` 与 `TestTelemetryQuotaGroups`、`TestCloudFileRefs` 验证管理员预开户、云空间配额分组核算与文件引用边界。
- [实拍复核] `tests/operations/ui/verify_operations_browser.cjs`、`tests/operations/ui/operations-entry-browser.audit.cjs` 与 `tests/operations/ui/operations-forms-browser.audit.cjs` 核对运维后台入口隐藏、管理员表单校验与错误提示。
- [实拍复核] `tests/operations/ui/verify_quota_browser.py` 与 `tests/operations/ui/quota-group-browser.audit.cjs` 核对账号准入提示、配额分组、窗口与浮层边界。
- [自动] `scripts/test_sync_platform_base.py` 核对锁定提交的归一化路径、Git 文件模式和文件内容 SHA-256。等长改写、改名、增加执行位、软链和旧清单均须拒绝，刷新只带入已核验的本地差异，上游同路径变化必须停止。
- [人工必核] 每次 Core 或单基线升级前，按[单基线手册](../../ops/runbooks/database.md#恢复演练)完成受控逻辑备份、隔离恢复演练与回退负责人确认，且候选站点禁用缓存核对真实浏览器 PNG 解码与编辑回读。
- [人工必核] 切换前后及回退后按[合同实检](../../ops/runbooks/deploy.md#合同实检)核对 Core ↔ Gateway 实际挂载与获批操作集（含 `manageDeviceTool`，不含本地审阅），方法、路径与授权 100% 匹配，反向排除未声明路由；只查源码、镜像或条目总数不得放行。
- [人工必核] 核 `server/migrations/` 只含基线 `001_initial.sql`，禁止 `002+` 迁移；实际挂载、发布物与登记校验和零漂移。禁止为通过核验改库、补写校验和或修改 SQL。
- [人工必核] 旧库停写副本与空库分别升级、初始化。核对设备选择与启停互不覆盖，作业终态历史可读，消息位置唯一，会话修订不小于最后一条位置，旧记录和待发通知不增删。PG16 导出两个结构逐字节比对，错误旧摘要和中断测试必须整笔回滚。
- [自动] #1104 `TestWorkspaceBaselineFreshAndIdempotent`、`TestNoticeGroupingAndTwoMinuteFallback`：空库并发初始化不同 schema，共用 pg_trgm；正文 GIN 和原文部分索引就绪，重复启动不改摘要。
- [自动] `TestAuditBaselineConstraints`：单基线不含废弃工作区清理表、目录白名单、会话资料游标和智能体命令，保留派派资料版本。

## 匿名健康

- [自动] `go test -race ./packages/health` 和 `apps/web/src/api/health.test.ts` 拒绝额外字段、未知维度、超长、过期与伪造类型。Web 和桌面共用上报器默认零请求，关闭清空、取消，敏感哨兵不进入载荷，断网不重试。
- [人工必核] 四端用合成输入核对授权、退出、重连、首字去重与前后台边界。核对卡顿、超时、冲突、压缩震荡、派工卡死、核心失败和无声挫败，区分系统确认崩溃和退出推断，禁止原始内容出端。

- [人工必核] 首字只接受前台实时 start 后的首个非空可见增量。按 <1、1–<5、5–<30 秒和 30 秒未出字四档互斥计次，超时后迟到不再计。快照、退后台、等待人工和断线导致时钟失效时丢样。超时分母为四档总和。意外断开按 ready 后首次失联计，分母为同期 ready 数，主动中止不计。跨日与独立丢包可能使比值超过 100%。
- [人工必核] 长任务 ≥250 ms 每批一次。状态冲突按已确认的 409，发送拒绝和流失败按终态，发送后回查仍未确认才算无声挫败代理。最近 20 条中 60 秒内第三条上下文压缩且末条推进才算震荡。排队到失败相隔至少 45 秒作为派工停滞代理，遗漏运行中间态可能误判。仅统计次数，不推算受影响人数。桌面仅统计系统确认的渲染进程崩溃，关闭、挂起和推断退出不计。
- [自动] `TestWorkloadOwnerAfterIssuerRename` 在独立文件服务模块中运行，只在当前身份和操作权限有效后，给列明的服务映射历史存储归属。用户、其他服务、旧签发方、撤权和空配置不得借用权限。

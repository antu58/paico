# 派派协作（PaiCo）测试总索引

[漏测记录](escapes.md) · [公共环境与离线自检](shared/environment.md) · [编号 API 与独立计量](shared/api.md) · [运维规范](../OPS.md)

从仓库根运行 `make check`（Python 3、Go、Git）。检查工程结构、记录隔离、清单和选择器，跑离线 API 预演、共享回归、部署契约、平台同步与推荐包检查。按变更另跑 `make check-selectors`（桌面构建与 Node 依赖）、`make check-skills`（独立 PostgreSQL）或获准后的 `make check-e2e`（真实发版场景）。

已有回归留在各模块及原生工程。新跨模块场景进 [scenarios/](scenarios/)，可复用指标进 [guardrails/](guardrails/)，脱敏故障回放进 [regressions/](regressions/)，写清入口并接入统一检查。

项目入口：[tests/run.py](run.py) · [API 与 Go 选择器检查](check_release_exit.py)。按需求变更职责定位下表对应模块，进入模块索引获取分端清单、专属前置、脚本与源码旁原生测试的定向命令。发版准出检查按本索引逐模块、逐适用端核完清单，再核目标环境准出清单。

## 需求模块索引

| 需求目录 | 职责范围与变更入口 | 测试清单 | 模块索引与命令 |
| --- | --- | --- | --- |
| `auth/` | 三模式注册与计次邀请码、统一登录与 SSO、令牌刷新、账号退出与注销安全、联系方式、macOS 钥匙串、系统时区与基础设置；身份与会话中间件变更须复测全部受保护入口 | [清单](auth/checklist.md) | [索引](auth/index.md) |
| `workspace/` | 个人工作台快照与增量同步、首派创建与引导、派派详情与三态分层头像、全局搜索、独立 SSE 通知与推送、品牌图标、业务事实事件总线；同步或事件模型变更须联动 `chat/`、`tasks/`、`devices/` | [清单](workspace/checklist.md) | [索引](workspace/index.md) |
| `chat/` | 前台对话发送与幂等重放、排队/停止/打断、失败气泡对账、引用与待答原卡、会话附件与缓存清理、拆题移交任务与转题附件、千条历史增量渲染、长文本粘贴与本人超长消息折叠、方案 C 排版、两级实时工具进度、画布 v1、模型与思考档位选择、dev 定向问答及对话轨迹评测 | [清单](chat/checklist.md) | [索引](chat/index.md) |
| `scenarios/` | 纸舟馆派派协作回归，真实问答、单次切档回落、提炼话题、全程托管、多派并行、选择性停工与恢复、原卡、提醒、记忆和设备边界 | [清单](scenarios/checklist.md) | [索引](scenarios/index.md) |
| `real-qa/` | 真实问答专项：外围计量、四线对账与人工净投入 | [清单](real-qa/checklist.md) | [索引](real-qa/index.md) |
| `memory/` | 派派个人长期记忆写入、改口与撤回、派派在对话内按 ID 查阅长条目、续聊按需检索、冷热分层与整理（upkeep）、回执/续跑/准入后读写及记忆轨迹评测 | [清单](memory/checklist.md) | [索引](memory/index.md) |
| `tasks/` | 长报告分段读取、任务永久编号（`T-001`）与重开、并行推进、跨派派定向协作（`target_task_id`）、设备派工回执与逐卡决策、主动停止进程清零、定时调度及任务交接轨迹评测 | [清单](tasks/checklist.md) | [索引](tasks/index.md) |
| `devices/` | 本机 Pi 代理与 TUN Fake-IP、独立工作树目录、托管文本分段读取、Host v1 接入与重注册、托管 CLI 工具箱（安装/登录/启停/升级）、实体机原生执行、macOS 系统权限、设备环境变量密钥（`secret_refs`）、存储遥测与手动更新 | [清单](devices/checklist.md) | [索引](devices/index.md) |
| `ingress/` | 飞书/企业微信/双向 Webhook 外部连接器、入站策略（`require_approval` / `bot_judged` / `full_trust`）、签名校验、防重放与密钥/提权隔离 | [清单](ingress/checklist.md) | [索引](ingress/index.md) |
| `extensions/` | 按需上下文与 Skill 轻索引、正文检索、三层技能资产、派派技能挂载与热换版、节点只读缓存、账号级远程 MCP 服务注册/刷新/停用/删除、结果容量与独立账本反证 | [清单](extensions/checklist.md) | [索引](extensions/index.md) |
| `operations/` | `/operations/` 匿名健康协议与运维后台匿名 404 与管理表单、注册策略与邀请码管理、账号准入与云空间配额、Nginx 边缘路由与 Web 镜像静态资产、单基线数据库升级与恢复演练、平台接口契约（`P-1` / `P-8` / `P-9` / `P-10`） | [清单](operations/checklist.md) | [索引](operations/index.md) |

商业支付闭环与订单台账在商业发行清单核验。开源版按[运营清单](operations/checklist.md)核对未组装时无商业入口。

## 环境准出清单

按阶段逐环境独立核验，前一环境通过不替代后一环境，发布后项目须另获授权单列证据：

[local 隔离](environments/local.md) · [dev 联调](environments/dev.md) · [prod 产物与只读验收](environments/prod.md)

跨模块运行器、API/评测共享库与离线校验自测归 `shared/`；跨端与构建共用的只读合成样本归 `fixtures/`。运行记录（`.runs/`）与模块本地私有资源（`.local/`）严禁作为模块登记或入库。

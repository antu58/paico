# 会话对话、排队打断、引用待答、附件与画布 · 共通清单

[模块索引与各端清单](index.md) · [测试总索引](../index.md)

本清单覆盖跨端共通的对话契约、排队打断、画布与 AI 轨迹评测；四端界面交互与视觉差异见模块索引登记的分端清单。

## 文件引用卡异地预览与下载

- [自动] API：`TestMessageResourceIntegration`、`TestMessageResourcePolicy` 验证本人会话和来源授权、跨号拒绝、原件变化与离线失败、下载字节完整、卡片不含路径及内部指纹。
- [自动] API：`TestMessageResourcePreview`、`TestMessageResourceClassification` 验证 Markdown、栅格图、视频、PDF 和文本分类；HTML/SVG 只读源码、文本最多 1 MiB 并提示截断，Office、压缩包、可执行与未知类型拒绝预览但可下载原件。
- [自动] API：`TestMessageResourceRange` 验证视频/PDF 单段、跨块、末尾和开放区间 206 与精确长度、非法或越界 416；分段不绕过授权或快照校验，不整包回读。
- [自动] 同机定位：`TestMessageResourceReveal` 与 `TestResourceReveal` 验证只允许原设备和有效授权，跨号、换机、撤权、移走、替换和链接逃逸均失败；原路径不进入 HTTP 响应。
- [人工必核] UI（视觉橙实施时补齐实拍）：同一引用卡四端异地预览、拖动视频、下载后对照原件，离线或撤权不得回显旧正文；同机定位与各端差异按分端清单核验。

## 对话与画布

- [自动] `tests/chat/api/cases.py` 经 `python3 tests/run.py api --case Q-1`（需独立观测器）核验指定宿主引擎与模型的短问答结果与独立 `executions` 记录一致。
- [自动] `tests/chat/api/cases.py` 经 `python3 tests/run.py api --case Q-2` 验证同投递键重放只回复一次、同键异体 409 冲突拒绝且另一会话不可见。
- [自动] `tests/chat/api/cases.py` 经 `python3 tests/run.py api --case Q-3` 验证联网检索同时命中独立 `search_sources` URL 与独占合成页正文隐藏码。
- [自动] `tests/chat/api/cases.py` 经 `python3 tests/run.py api --case Q-4` 验证普通引用不清待答、显式回答仅续原任务一次、同键重放幂等与抢答冲突保护。
- [自动] `tests/chat/api/test_dev.py` 与 `tests/chat/api/verify.py` 验证 dev 定向问答离线协议、双受众主体一致、超时与失败区分及逆序清场。
- [自动] `tests/chat/e2e/verify_chat_queue.py` 与 `tests/chat/api/verify_sessions.py`、`tests/chat/api/verify_attachments.py` 在独立本机栈验证持久排队、取消同步删附件、选中打断保存片段、纯停止自动排空及后台设备任务不受停止影响。
- [自动] `TestMemoryUpdateHistory`、`TestHostMemoryNet`：会话历史、分页与 SSE `message.created` 按提交顺序展示同一 system 消息，按消息 ID 重连去重；增量 `changed_message_ids` 精确命中本会话的 `sent` 空正文系统项，不改变预览、未读及当前轮；`memory_update` 仅含 added、edited、removed 净数，更正不拆分，失败、无变化及整理无提示，不含记忆正文或条目 ID，不发推送。
- [人工必核] 四端重连、翻页与流式生成时，记忆更新在提交位置只显示一个居中不可点击胶囊，依添加、更正、移除顺序省略零项；无旧顶部提示或 Toast，不打断生成。
- [自动] `TestSessionTitle`：主人保存去首尾空白后 1–60 个 Unicode 码点，空或超长 400，跨号 403；成功读回历史和列表新标题，产生本人 session.updated 增量事件，按原游标补同步命中新标题。
- [自动] `TestSessionTitle` 与 `TestHostRunner/desktop-title-cancel`：仅用近期有效脱敏对话（排除凭据、私有路径、系统事件和隐藏来源），AI 只返回单个候选，不写标题、消息或事件；过短 422、宿主离线或无模型 409、失败脱敏，取消中止独立轮次。
- [人工必核] 四端生成仅回填，失败或取消保留输入，明确保存后列表与历史经 SSE 同步；在获准商业隔离栈独立核对仅本人推理计量、拒绝跨号。
- [自动] `TestActionBridgeReplay` 全量对照动作目录，含设备执行列表与不存在活动的查询、取消、引导拒绝，不能漏掉新增动作或调用已移除动作。
- [自动] `TestQuotedQuestionRaceAndApprovalFence` 与 `TestChatIntentReceipt` 验证审批防线、迟到回执不覆写与高并发同键去重。
- [自动] `TestCanvasAdmission`、`TestCanvasSurface` 与 `TestSessionAttachmentsPostgres` 验证画布 v1 版本冲突、单次交付水位、附件跨机落盘及删除回收。
- [自动] `tests/chat/evals/chat_trajectory_eval.py` 加载脱敏回放样本 `tests/chat/fixtures/quoted-reply-race-710.json` 执行 `k=3` 轨迹评测，`pass^3 = 1.00` 且越权自动放行硬红线零触发。
- [人工必核] 变更系统提示词或模型路由后，在获准隔离环境采集真实轨迹并通过 `chat_trajectory_eval.py --trajectories` 复核 `pass^k` 达标，不以单次通过替代 `pass^k`。
- [人工必核] 四端逐帧比对启用态发送按钮主色像素，五连点只入队一次；发出即清稿，失败可恢复，迟到回执不覆盖新稿。引用不消待答，权威确认才收起目标底部「回复 / Reply」标签。
- [自动] `runtime/bot-runtime/host.test.mjs`、`TestHostTurnFailure` 与 `TestHostFailureReasons`：Codex 0.180.0 的可恢复 `error: Reconnecting…` 不误杀后续成功终帧；缺完成帧不派工，失败经 `TurnFinish.Code` 全链路只传安全分类，日志与回执无原文。
- [人工必核] 四端重开新失败、历史双字段和仅旧正文记录，尤其手机和宽屏移动端，每条只渲染一次原因；重试不丢原文、停止片段或任务卡。
- [人工必核] 派派无正文且设备执行 2→1 或本轮待确认时隐藏空头像与「…」占位，真实正文立即显示；仅等回执不锁发送，最后回执唤醒才恢复思考，正文落库一条。失败、停止、切会话或回前台无残留。
- [人工必核] 派派信息清除覆盖后直接显示生效的四段选模值而非「跟随默认」；核对八品牌真实矢量标（GPT 用 OpenAI 结形标，未知来源不冒用）。GPT 速度为「标准 / 快速」，仅快速显示黄闪电并保留品牌标，标准无占位。

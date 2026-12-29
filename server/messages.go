package main

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode"

	"github.com/antu58/paico/server/internal/region"
)

// Legacy failures have both coded and uncoded forms. Keep the machine code
// separate from display copy; never translate user content or raw diagnostics.
var machineCode = regexp.MustCompile("^[A-Z][A-Z0-9_]+$")
var messageEN = map[string]string{
	"工作目录必须是安全的绝对路径":         "Use a safe absolute path for the working directory.",
	"工作目录与设备运行状态目录必须分离":      "Keep the working directory separate from device state.",
	"工作目录必须是文件夹":             "Choose a folder for the working directory.",
	"云电脑运行环境不可用":             cloudNameEN + " is unavailable.",
	"Agy 登录资料无效":             "Invalid Agy sign-in data.",
	"云电脑执行环境启动失败":            "Could not start " + cloudNameEN + ".",
	"Agy 登录资料已变更":            "Agy sign-in data changed.",
	"Agy 登录已失效，请重新登录":        "Agy sign-in expired. Sign in again.",
	"执行器未返回有效结果":             "The device returned no valid result.",
	"执行器需要确认，但未返回有效选项。":      "The device requested confirmation but provided no valid options.",
	"执行受阻，未完成交付":             "The task was blocked before completion.",
	"正在准备任务和技能":              "Preparing task and skills",
	"正在启动执行器":                "Starting execution",
	"正在整理执行结果":               "Preparing results",
	"等待设备执行槽位":               "Waiting for a device slot",
	"执行器正在运行":                "Running",
	"执行器产生较长诊断输出（已省略）":       "Long diagnostic output omitted",
	"执行器产生较长输出（已省略）":         "Long output omitted",
	"修改文件":                   "Editing files",
	"正在分析任务":                 "Analyzing task",
	"执行器开始处理":                "Started",
	"本轮执行结束":                 "Turn finished",
	"执行器报告异常":                "Execution error",
	"工具返回结果":                 "Tool returned a result",
	"工具报告异常":                 "Tool error",
	"执行器状态更新":                "Status updated",
	"正在执行命令":                 "Running command",
	"正在调用工具":                 "Calling tool",
	"正在处理文件":                 "Processing file",
	"执行器正在处理任务":              "Processing task",
	"个人记忆已变更":                "Personal memory updated.",
	"设备实时进度查询繁忙，请稍后再试":       "Live progress is busy. Try again shortly.",
	"设备未及时返回实时进度":            "Live progress timed out.",
	"设备实时进度暂不可用":             "Live progress unavailable.",
	"设备暂无该任务的实时记录":           "The device has no recent updates for this task.",
	"设备返回的实时进度格式无效":          "The device returned invalid progress data.",
	"请先处理当前待确认事项":            "Resolve the pending decision first.",
	"仍有任务正在执行，请等待完成或停止后再删除":  "Finish or stop active tasks before deleting.",
	"暂时无法连接第三方工具":            "Cannot connect to the external tool.",
	"该云端外部智能体未安装或未登录就绪，无法开放": "Install and sign in to the cloud agent before enabling it.",
	"请先在后台至少配置一个可用模型或智能体，并设置可用的对话和执行模型，再开启平台统一配置": "Set up a model or agent and choose available chat and execution models first.",
	"已撤回，仅主人新的明确指示可重新记录":                          "Only a new explicit owner instruction can restore a withdrawn entry.",
	"待主人确认":    "Awaiting owner approval.",
	"任务会话准备失败": "Could not prepare the task session.",
	"节点执行中断，无法确认任务已完成，请检查已保留的成果": "Execution was interrupted. Check saved results.",
	"任务暂存目录不可用":                         "Task staging directory unavailable.",
	"云电脑任务已中断":                          "Cloud task interrupted.",
	"无法恢复原任务会话历史，请重新发起任务":               "Could not restore task history. Start a new task.",
	"该智能体仍有任务正在执行，不能关闭":                 "Wait for current tasks to finish before disabling this agent.",
	"本机未检测到该 Agent":                     "This agent is not installed on the device.",
	"正在扫描，请稍后重试":                        "A scan is in progress. Try again shortly.",
	"云电脑不支持远程扫描":                        "Remote scanning is unavailable on " + cloudNameEN + ".",
	"设备离线，未授权":                          "The device is offline. No access was granted.",
	"设备已重新连接，请重新申请":                     "The device reconnected. Request access again.",
	"请更新电脑端":                            "Update PaiCo on the computer.",
	"设备离线":                              "The device is offline.",
	"设备连接已变更":                           "The device connection changed.",
	"设备未及时返回扫描结果":                       "The device scan timed out.",
	"未能获取设备扫描结果":                        "Could not retrieve scan results.",
	"设备返回无效扫描结果":                        "The device returned invalid scan results.",
	"该设备不支持 Agent":                      "The device does not support agents.",
	"设备当前版本暂不支持远程扫描":                    "Update the device app to enable remote scanning.",
	"该 Agent 暂不可用":                      "This agent is unavailable.",
	"附件删除失败，请重试":                        "Could not remove the attachment. Try again.",
	"对话引擎与模型已由平台管理控制台统一配置":              "The platform manages the chat engine and model.",
	"登录会话或智能体不存在":                       "The sign-in session or agent was not found.",
	"登录会话已结束或已提交":                       "The sign-in session has ended or was already submitted.",
	"智能体未登录":                            "Sign in to this agent first.",
	"当前由平台统一配置":                         "The platform manages this setting.",
	"云电脑不可删除":                           cloudNameEN + " cannot be removed.",
	"请检查登录状态后再试":                        "Check your sign-in status and try again.",
	"请稍后重试":                             "Try again shortly.",
	"请在官方授权页输入设备码":                      "Enter the device code on the provider’s authorization page.",
	"登录会话不存在":                           "Sign-in session not found.",
	"未找到工具":                             "Tool not found.",
	"请检查回调链接或授权码":                       "Check the callback URL or authorization code.",
	"删除后对话与云端执行功能将不可用":                  "Removing this agent will disable chat and cloud execution.",
	"目标已撤回或不存在":                         "The entry was withdrawn or no longer exists.",
	"记忆快照与版本不一致":                        "The memory snapshot has changed.",
	"设备有未完成传输":                          "Wait for the device transfer to finish.",
	"设备有活动任务":                           "The device has active tasks.",
	"目标设备当前离线，无法点对点传输":                  "The destination is offline. Direct transfer is unavailable.",
	"请先选择可用的替代模型，或切回用户自行配置":             "Choose another available model or switch to personal configuration.",
	"定时任务正在执行或等待执行":                     "This schedule is running or queued.",
	"单次定时任务的执行时间必须晚于当前时间":               "The scheduled time must be in the future.",
	"艾拉是受保护的默认派派，无法删除":                  "Ella is the default Pai and cannot be removed.",
	"本地文件清理失败，请重试":                      "Could not clean up local files. Try again.",
	"首页已由其他轮次更新，请结束本轮整理":                "Another turn changed the index. End this review.",
	"设备连接已断开":                           "The device disconnected.",
	"设备未及时响应":                           "The device timed out.",
	"filter 包含重复值":                      "Duplicate filter value.",
	"filter 必须是字符串数组":                   "The filter must be an array of strings.",
	"filters 必须是对象":                     "Filters must be an object.",
	"不同来源不可加入已有协作链":                     "Different sources cannot join an existing collaboration.",
	"不同来源的来信请新建协作，不得提升原始授权":             "Start a separate collaboration for this source without expanding authorization.",
	"不支持的 filter: ":                     "Unsupported filter.",
	"不支持的事件类型":                          "Unsupported event type.",
	"不能修改其他派派":                          "You cannot modify another Pai.",
	"主人约定不可由后台或设备改写":                    "Background and device work cannot change owner preferences.",
	"事件指令过长或无效":                         "Event instructions are invalid or too long.",
	"事实的日期无效":                           "Invalid fact date.",
	"事实须为 1 至 4000 个字符":                 "Facts must contain 1–4000 characters.",
	"云存储暂时繁忙，请稍后重试":                     "Cloud storage is busy. Try again shortly.",
	"云存储服务暂不可用":                         "Cloud storage is unavailable.",
	"云电脑执行引擎未开放或不可用":                    "Cloud execution is unavailable.",
	"云端智能体仅支持启用或关闭，不支持删除":               "Cloud agents can be enabled or disabled but not deleted.",
	"仅主人可信工作流可提交个人记忆":                   "Only trusted owner workflows may submit personal memory.",
	"仅主人工作台直发轮次可修改订阅":                   "Only a direct owner turn can change subscriptions.",
	"仅工作台派派可管理订阅":                       "Only workspace Pais may manage subscriptions.",
	"仅有效的后台整理轮次可写个人记忆":                  "Only a valid review turn can write personal memory.",
	"会话不可自动改名":                          "This chat cannot be renamed automatically.",
	"会话仍有回复、在途任务或待确认事项，不能关闭":            "Finish pending replies, tasks and decisions before closing the chat.",
	"保存请求已完成或租约已过期":                     "The save request is complete or its lease has expired.",
	"修改目标与版本须同时提供":                      "Provide both the target and its revision.",
	"入站 Webhook 仅分析，无需查询执行设备":           "Inbound webhooks are analysis-only. Device lookup is unnecessary.",
	"入站 Webhook 仅分析；如需执行，请在原会话中由用户明确确认": "Inbound webhooks require owner confirmation in the original chat before execution.",
	"入站 Webhook 请从接入入口测试或由外部系统重发；如需执行任务，请在会话中明确提出": "Test the webhook or resend it from the source. Request execution in chat.",
	"匹配不唯一，请指定 id 和 rev":                                                   "Multiple matches. Specify id and rev.",
	"协作来源由平台维护":                                                            "The platform maintains collaboration sources.",
	"原附件正在删除，请完成会话删除":                                                      "Attachments are being removed. Finish deleting the chat.",
	"原附件正在删除，请完成排队消息删除":                                                    "Attachments are being removed. Finish deleting the queued message.",
	"受控记忆由服务端维护":                                                           "The server maintains this memory.",
	"受管记忆由平台维护":                                                            "The platform maintains this memory.",
	"只能修改自己的资料":                                                            "You can only change your own profile.",
	"只能整理本轮关联会话":                                                           "Only chats linked to this review are eligible.",
	"只能管理自己的会话":                                                            "You can only manage your own chats.",
	"只能给自己挂载技能":                                                            "You can only attach skills to yourself.",
	"后台整理仅可使用个人记忆工具":                                                       "Only personal memory tools are available during review.",
	"后台整理授权已失效":                                                            "Review authorization expired.",
	"回复保存暂不可用，请稍后查看会话":                                                     "Could not save the reply. Check the chat later.",
	"回复失败，请重试":                                                             "The reply failed. Try again.",
	"回执正在排队重试":                                                             "The receipt is queued for retry.",
	"容量应在 64 MiB 到 10 TiB 之间 / Capacity must be between 64 MiB and 10 TiB": "Capacity must be between 64 MiB and 10 TiB.",
	"对话模型不可用":                                                              "Chat model unavailable.",
	"延续轮仅可追加记忆":                                                            "Continuation turns may only append memory.",
	"归档不参与召回":                                                              "Archived entries are excluded from recall.",
	"当前回复仍在处理中":                                                            "A reply is in progress.",
	"当前对话不可读取个人记忆":                                                         "Personal memory is unavailable in this chat.",
	"新容量必须大于该用户当前已用空间 / New capacity must exceed this user’s current usage": "New capacity must exceed current usage.",
	"无效的原文":                 "Invalid original text.",
	"无效的记忆操作":               "Invalid memory action.",
	"无效的记忆正文":               "Invalid memory content.",
	"本轮已达退役上限":              "Removal limit reached.",
	"请按条目修改长记忆":             "Edit long notes by entry ID.",
	"记忆已由其他轮次更新":            "Another turn updated the memory.",
	"无效的记忆版本":               "Invalid memory revision.",
	"无效的默认对话智能体":            "Invalid default chat agent.",
	"无效的默认对话模型":             "Invalid default chat model.",
	"无效设备 ID":               "Invalid device ID.",
	"无效设备类型":                "Invalid device type.",
	"无权管理该派派订阅":             "You cannot manage this Pai’s subscriptions.",
	"无法确认本轮设备活动归属":          "Could not verify ownership of device activity.",
	"标题不能为空":                "Title cannot be empty.",
	"标题需为 1–60 字":           "Use 1–60 characters for the title.",
	"核心记忆不存在":               "Core memory not found.",
	"核心记忆文件缺失":              "Core memory file missing.",
	"模型不支持该思考强度":            "This model does not support that reasoning effort.",
	"此消息没有可重放的正式回复，请查看原任务":  "This reply cannot be replayed. Check the original task.",
	"派派记忆目录无效":              "Invalid Pai memory directory.",
	"派派访问已撤销":               "Access to this Pai was revoked.",
	"目标设备正在处理其他文件":          "The destination device is busy with another file.",
	"记忆整理权限已过期":             "Memory review authorization expired.",
	"记忆文件已变更":               "The memory file has changed.",
	"记忆文件类型或大小无效":           "Invalid memory file type or size.",
	"记忆文件过大":                "Memory file too large.",
	"记忆目录已变更":               "The memory directory has changed.",
	"设备名称不唯一":               "Multiple devices have that name.",
	"设备用途备注不能包含凭据":          "Device notes cannot contain credentials.",
	"设备用途备注仅支持一句话，不能包含控制字符": "Use a single sentence without control characters.",
	"设备用途备注最多 200 字":        "Device notes may contain up to 200 characters.",
	"设备资料含凭据，请仅保存事实":        "Remove credentials from device information.",
	"设备资料含凭据，请仅提交事实":        "Submit only facts without credentials.",
	"设备资料核实轮次仅可补充记忆":        "Device verification can only append memory.",
	"该消息不是可重试的对话请求":         "This message cannot be retried as a chat request.",
	"该记录由平台维护":              "The platform maintains this record.",
	"请先创建会话再上传附件":           "Create a chat before uploading attachments.",
	"请在云电脑模型设置中修改":          "Change this in " + cloudNameEN + " model settings.",
	"请在原连接器对话重新发送消息":        "Resend the message in the original connector conversation.",
	"请指定本批次对应要点的 save_id":   "Specify the matching save_id for this batch.",
	"请提供 fact 或 facts 数组":   "Provide fact or an array of facts.",
	"请核对原任务结果":              "Check the original task result.",
	"请等待下游结果后再报告失败":         "Wait for the downstream result before reporting failure.",
	"请输入有效的绝对目录路径":          "Enter a valid absolute directory path.",
	"请通过原协作单重新发送":           "Resend from the original collaboration.",
	"附件正在删除":                "Attachments are being removed.",
	"附件正在删除，请完成会话删除":        "Attachments are being removed. Finish deleting the chat.",
	"需要 enabled 布尔值":        "Provide a boolean value for enabled.",
	"需要修改字段":                "Specify fields to update.",
	"需要在主人工作台当前会话确认":        "Confirm in the owner’s current workspace chat.",
	"智能体未获准执行本地操作，请检查工具权限和已提交的任务":           "The agent could not get permission for local actions. Check tool permissions and submitted tasks.",
	"智能体未返回完整结果，请先核对已提交的任务":                 "The agent returned an incomplete result. Check submitted tasks.",
	"云端模型不可用，请选择其他模型或联系管理员":                 "Choose another cloud model or contact your administrator.",
	"云端智能体未安装或无法启动，请切换智能体或联系管理员":            "The cloud agent cannot start. Switch agents or contact the administrator.",
	"当前模型不可用，请在云端模型设置中切换模型":                 "This model is unavailable. Choose another model.",
	"当前模型额度不足，请切换模型或联系管理员":                  "Model quota exhausted. Switch models or contact your administrator.",
	"当前宿主只支持 256 KiB 的单帧传输，请更新宿主或缩短本次输入后再试": "This host accepts a single 256 KiB frame. Update the host or shorten the input.",
	"宿主可接收的上下文容量不足，请稍后重试或缩短输入":              "The host has insufficient context capacity. Retry later or shorten the input.",
	"单次输入过长，请分段发送":                          "Input too long. Send shorter messages.",
	"审批已超时，请重新发起。":                          "Approval timed out. Submit a new request.",
	"模型响应超时":                                "Model response timed out.",
	"云存储暂时繁忙":                               "Cloud storage is busy.",
	"会话不可用":                                 "Chat unavailable.",
	"模型未返回答复":                               "The model did not reply.",
	"模型服务暂不可用":                              "Model service unavailable.",
	"云存储配额不足":                               "Cloud storage quota exceeded.",
	"模型执行失败":                                "Model execution failed.",
	"正在删除，请稍候":                              "Deletion in progress. Try again shortly.",
	"请先登录云电脑智能体，确认对话和执行模型":                  "Sign in to the cloud agent and confirm the chat and execution models.",
	"暂时无法连接云电脑智能体":                          "Cannot connect to the cloud agent right now.",
	"云电脑智能体由平台管理员统一管理":                      "The administrator manages cloud agents.",
	"当前平台默认对话智能体暂不可用，请稍后重试或联系管理员":           "The default chat agent is unavailable. Try again or contact your administrator.",
	"请先完成或取消仍在推进的任务":                        "Finish or cancel active tasks first.",
	"需要当前主人直发轮次":                            "A direct owner turn is required.",
	"设备任务未满足主人指定的保存条件":                      "The device task did not meet the owner's save conditions.",
	"缺少可核实的主人原话或设备终态":                       "The owner's statement or final device result could not be verified.",
	"未核实为长期记忆":                              "Long-term memory could not be verified.",
	"后台整理失败，已达到重试上限":                        "Memory review failed after all retries.",
	"记忆已存在，无需重复保存":                          "Already saved in memory.",
	"未满足保存条件":                               "Save conditions were not met.",
	"旧请求未完成，请重新确认":                          "The previous request is incomplete. Confirm again.",
	"已锁定长期记忆":                               "Long-term memory locked.",
	"未找到唯一匹配的旧事实":                           "Could not uniquely identify the previous fact.",
	"已保存长期记忆":                               "Long-term memory saved.",
	"已更新长期记忆":                               "Long-term memory updated.",
	"已移除长期记忆":                               "Long-term memory removed.",
	"记忆版本已更新":                               "Memory revision updated.",
	"记忆未变化":                                 "Memory unchanged.",
	"回复超时未能保存，请检查任务进度后重试":                   "Reply timed out. Check task progress before retrying.",
	"已发出，接收处理失败":                            "Sent, but the recipient could not process the message.",
	"执行中断，请核对会话":                            "Execution interrupted. Check the chat.",
	"会话已删除或重置":                              "Chat deleted or reset.",
	"会话已删除":                                 "Chat deleted.",
	"入口已停用":                                 "This endpoint is disabled.",
	"本次定时任务已取消":                             "Scheduled run canceled.",
	"请核对原任务后再手动运行":                          "Check the original task before running it again.",
	"设备当前版本暂不支持实时进度":                        "Update the device app to view live progress.",
	"设备已断开连接":                               "Device disconnected.",
	"设备连接中断，任务未送达":                          "The device disconnected before receiving the task.",
	"连接器凭据不可用":                              "Connector credentials unavailable.",
	"平台连接或认证失败":                             "Connection or authentication failed.",
	"平台认证成功":                                "Authentication succeeded.",
	"出站推送已关闭":                               "Outbound delivery is disabled.",
	"Webhook 配置无效":                          "Invalid webhook configuration.",
	"Webhook 目标必须是公网 HTTPS 地址":              "Use a public HTTPS URL for the webhook.",
	"Webhook 请求失败或超时":                       "Webhook request failed or timed out.",
	"Webhook 连接成功":                          "Webhook connected.",
	"连接器配置不完整":                              "Connector configuration incomplete.",
	"入站地址与样例签名校验通过":                         "Inbound URL and sample signature verified.",
	"入站配置或签名无效":                             "Invalid inbound configuration or signature.",

	"本机智能体登录已失效，请在设备上重新登录": "Sign in to the local agent again on the device.",
	"本机智能体无法启动，请检查安装状态":    "The local agent could not start. Check its installation.",
	"当前模型不可用，请切换模型":        "This model is unavailable. Choose another model.",
	"当前模型额度不足，请切换模型":       "This model is out of quota. Choose another model.",
	"模型请求超时，请重试":           "Model request timed out. Try again.",
	"模型网络连接失败，请稍后重试":       "Could not connect to the model. Try again later.",
	"模型请求过于频繁，请稍后重试":       "Too many model requests. Try again later.",
	"智能体异常退出，请检查设备上的智能体":   "The agent exited unexpectedly. Check the agent on the device.",
	"云端智能体异常退出，请稍后重试":      "The cloud agent exited unexpectedly. Try again later.",
	"派派发起了无效的工具请求":         "The Pai requested an invalid tool operation.",
	"派派所在设备暂时无法读取数据":       "The device hosting this Pai cannot read its data.",
	"派派所在设备响应超时":           "The device hosting this Pai timed out.",
	"派派所在设备的智能体不可用":        "The agent on the device hosting this Pai is unavailable.",
}
var messageZH = map[string]string{
	"owner approval required for secrets":                        "密钥操作需主人审批",
	"secret handle already exists":                               "密钥代号已存在",
	"secret unavailable or not authorized for this Pai":          "密钥不可用或未授权给当前派派",
	"device reconnected":                                         "设备已重新连接",
	"device disconnected or connection timed out":                "设备已断开连接或连接超时",
	"task no longer reported by the device":                      "设备已不再报告该任务的状态",
	"agent execution failed":                                     "设备执行失败",
	"engine is not configured or unavailable":                    "执行引擎未配置或暂不可用",
	"task memory preparation failed":                             "任务记忆准备失败",
	"too many skills":                                            "技能数量超出限制",
	"invalid model or thinking configuration":                    "模型或思考配置无效",
	"skill retrieval or integrity verification failed":           "技能获取或完整性校验失败",
	"task session persistence failed":                            "任务会话保存失败",
	"task login preparation failed":                              "任务登录准备失败",
	"Invalid MCP server configuration":                           "请检查 MCP 服务配置",
	"Public HTTPS endpoint required":                             "请填写公网 HTTPS 地址",
	"Invalid MCP authentication headers":                         "请检查 MCP 认证头",
	"Replace or clear headers for a new endpoint":                "更换地址时，请重新填写或清空认证头",
	"MCP authentication unavailable":                             "MCP 认证暂不可用",
	"MCP server or tool not found":                               "未找到 MCP 服务或工具",
	"MCP server name already exists":                             "MCP 服务名称已存在",
	"Invalid or unavailable remote MCP response":                 "远程 MCP 服务不可用或响应无效",
	"Remote MCP returned sensitive content":                      "远程 MCP 响应包含敏感内容，已拦截",
	"task MCP preparation failed":                                "任务工具准备失败",
	"task login cleanup failed":                                  "任务登录清理失败",
	"task execution cancelled or timed out":                      "任务已取消或超时",
	"agent reported unsuccessful completion":                     "设备报告任务未成功完成",
	"invalid locale":                                             "语言标签无效，请使用规范的 BCP 47 标签",
	"invalid IANA timezone":                                      "时区无效，请使用 IANA 时区名称",
	"empty profile update":                                       "请选择需要修改的偏好",
	"invalid JSON object":                                        "请提交有效的 JSON 对象",
	"unexpected trailing JSON":                                   "请只提交一个 JSON 对象",
	"invalid or expired user":                                    "登录已失效，请重新登录",
	"trusted gateway user required":                              "请先登录",
	"user access denied":                                         "无权访问此账号",
	"user access revoked":                                        "账号访问权限已撤销",
	"not found":                                                  "未找到请求的内容",
	"invalid field":                                              "请检查输入的字段",
	"database error":                                             "数据服务暂不可用，请稍后重试",
	"internal error":                                             "服务暂不可用，请稍后重试",
	"conflicting or missing relationship":                        "关联不存在或发生冲突，请刷新后重试",
	"session was reset or deleted":                               "会话已重置或删除",
	"invalid or oversized raster image":                          "图片无效或尺寸过大",
	"avatar storage cleanup pending":                             "正在清理旧头像，请稍后重试",
	"system avatar is protected":                                 "不能修改系统头像",
	"skill is mounted; retry with confirm=true":                  "技能已挂载，请先确认",
	"owner conversation required":                                "请在主人的会话中操作",
	"invalid task status":                                        "任务状态无效",
	"invalid schedule kind":                                      "定时任务类型无效",
	"invalid notification status":                                "通知状态无效",
	"task not found":                                             "任务不存在",
	"task access denied":                                         "无权访问该任务",
	"task done; omit task_id/task_code to create a new task":     "任务已完成，省略 task_id/task_code 可新建任务",
	"task canceled; omit task_id/task_code to create a new task": "任务已取消，省略 task_id/task_code 可新建任务",
	"target task already closed":                                 "目标任务已结束",
	"target Pai not found":                                       "目标派派不存在",
	"ambiguous Pai name; specify the Pai ID":                     "存在同名派派，请指定派派 ID",
	executionApprovalRequired:                                    "执行未获授权，有效请求可通过 cards.send(to=\"owner\") 申请主人批准",
	"session not found":                                          "会话不存在",
	"expected 1–60 characters":                                   "标题须为 1–60 个字符",
	"not enough conversation text":                               "对话内容还不够，请多聊几句再试",
	"no usable title":                                            "未能生成标题，请重试",
	"bot not found":                                              "派派不存在",
	"device not found":                                           "设备不存在",
	"invalid id":                                                 "编号无效",
	"invalid ID":                                                 "编号无效",
}

func containsHan(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

func systemMessage(lang, raw string) string {
	if region.Language(lang) == region.Chinese {
		return raw
	}
	if en, ok := messageEN[raw]; ok {
		return en
	}
	if !containsHan(raw) {
		return raw
	}
	return "The operation could not be completed. Try again."
}

func errorCopy(lang, code, raw string, status int) (string, string) {
	if code == devicePausedCode {
		return code, raw
	}
	if prefix, suffix, ok := strings.Cut(raw, ":"); ok && machineCode.MatchString(prefix) {
		if code == "" {
			code = prefix
		}
		raw = strings.TrimSpace(suffix)
	}
	if code == "" {
		code = fmt.Sprintf("HTTP_%d", status)
	}
	if region.Language(lang) == region.English {
		switch code {
		case "SCHEDULE_INTERVAL_TOO_SHORT", "SCHEDULE_LIMIT_REACHED":
			if n := regexp.MustCompile("[0-9]+").FindString(raw); n != "" {
				if code == "SCHEDULE_LIMIT_REACHED" {
					return code, "You can have up to " + n + " active schedules. Disable or remove one first."
				}
				return code, "Allow at least " + n + " hours between runs."
			}
		case "QUOTA_BELOW_USED":
			return code, "New capacity must exceed current usage."
		}
		return code, systemMessage(lang, raw)
	}
	if zh, ok := messageZH[raw]; ok {
		return code, zh
	}
	if containsHan(raw) {
		zh, _, _ := strings.Cut(raw, " / ")
		return code, zh
	}
	if strings.HasPrefix(raw, "stale ") {
		return code, "内容已更新，请刷新后重试"
	}
	if strings.HasPrefix(raw, "invalid ") {
		return code, "请检查输入：" + strings.TrimPrefix(raw, "invalid ")
	}
	if strings.HasSuffix(raw, " required") {
		return code, "请提供 " + strings.TrimSuffix(raw, " required")
	}
	zh := map[int]string{400: "请求参数无效，请检查后重试", 401: "请重新登录", 403: "无权执行此操作", 404: "未找到请求的内容", 409: "当前状态已变化，请刷新后重试", 413: "提交内容过大", 429: "请求过于频繁，请稍后重试", 503: "服务暂不可用，请稍后重试"}[status]
	if zh == "" {
		zh = "操作未完成，请稍后重试"
	}
	return code, zh
}

// Preserve the legacy coded error field for older clients.
func legacyError(raw, code, msg string) string {
	if strings.HasPrefix(raw, code+":") {
		return code + ": " + msg
	}
	return msg
}

func localizeFailure(w http.ResponseWriter, status int, v any) {
	lang := w.Header().Get("Content-Language")
	switch body := v.(type) {
	case map[string]string:
		if raw, ok := body["error"]; ok {
			code, msg := errorCopy(lang, body["code"], raw, status)
			body["code"], body["error"], body["message"] = code, legacyError(raw, code, msg), msg
		}
	case map[string]any:
		if raw, ok := body["error"].(string); ok {
			code, _ := body["code"].(string)
			code, msg := errorCopy(lang, code, raw, status)
			body["code"], body["error"], body["message"] = code, legacyError(raw, code, msg), msg
		}
	}
}

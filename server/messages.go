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
	"云电脑运行环境不可用":             "Cloud Computer is unavailable.",
	"Agy 登录资料无效":             "Invalid Agy sign-in data.",
	"云电脑执行环境启动失败":            "Could not start Cloud Computer.",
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
	"请使用完整旧事实，不能按主题批量遗忘":     "Specify the entire previous fact, not a topic.",
	"请提供唯一匹配的完整旧事实":          "Provide the entire previous fact so it matches only one entry.",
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
	"云电脑不支持远程扫描":                        "Remote scanning is unavailable on Cloud Computer.",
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
	"云电脑不可删除":                           "Cloud Computer cannot be removed.",
	"请检查登录状态后再试":                        "Check your sign-in status and try again.",
	"请稍后重试":                             "Try again shortly.",
	"请在官方授权页输入设备码":                      "Enter the device code on the provider’s authorization page.",
	"登录会话不存在":                           "Sign-in session not found.",
	"未找到工具":                             "Tool not found.",
	"请检查回调链接或授权码":                       "Check the callback URL or authorization code.",
	"删除后对话与云端执行功能将不可用":                  "Removing this agent will disable chat and cloud execution.",
	"不可删除小节或改动相邻节边界":                    "Sections and adjacent boundaries must be preserved.",
	"不能跨节修改":                            "Changes cannot span sections.",
	"匹配不唯一，请指定 section_id 和 rev 或补充上下文": "Multiple matches. Specify section_id and rev or add context.",
	"未找到原文，请核对当前小节":                     "Original text not found. Check the section.",
	"目标已撤回或不存在":                         "The entry was withdrawn or no longer exists.",
	"请提供小节或条目及当前版本":                     "Provide the section or entry and its current revision.",
	"记忆快照与版本不一致":                        "The memory snapshot has changed.",
	"设备有未完成传输":                          "Wait for the device transfer to finish.",
	"设备有活动任务":                           "The device has active tasks.",
	"目标设备当前离线，无法点对点传输":                  "The destination is offline. Direct transfer is unavailable.",
	"请先选择可用的替代模型，或切回用户自行配置":             "Choose another available model or switch to personal configuration.",
	"旧建项向导已停用，请直接创建项目或在对话中确认项目关系":       "Create a project directly or confirm a project link in chat.",
	"项目已解绑设备，请在执行确认时选择设备":               "Select a device when confirming execution.",
	"已有同名项目，请核实项目编号并由主人确认关联":            "A project with that name exists. Verify its code and ask the owner to confirm the link.",
	"请由主人在工作台确认加入或离开项目。":                "Only the owner can confirm joining or leaving a project.",
	"定时任务正在执行或等待执行":                     "This schedule is running or queued.",
	"单次定时任务的执行时间必须晚于当前时间":               "The scheduled time must be in the future.",
	"艾拉是受保护的默认派派，无法删除":                  "Ella is the default Pai and cannot be removed.",
	"本地文件清理失败，请重试":                      "Could not clean up local files. Try again.",
	"首页已由其他轮次更新，请结束本轮整理":                "Another turn changed the index. End this review.",
	"本轮已达退役上限，请优先降级原文或等下轮整理":            "Removal limit reached. Demote intact entries or wait for the next review.",
	"设备连接已断开":                           "The device disconnected.",
	"设备未及时响应":                           "The device timed out.",
	"detail 和 replace_topic 需要 topic":   "detail and replace_topic require a topic.",
	"filter 包含重复值":                      "Duplicate filter value.",
	"filter 必须是字符串数组":                   "The filter must be an array of strings.",
	"filters 必须是对象":                     "Filters must be an object.",
	"一次只修改一个小节":                         "Change only one section at a time.",
	"不可改变相邻节边界":                         "Adjacent section boundaries must be preserved.",
	"不同来源不可加入已有协作链":                     "Different sources cannot join an existing collaboration.",
	"不同来源的来信请新建协作，不得提升原始授权":             "Start a separate collaboration for this source without expanding authorization.",
	"不支持的 filter: ":                     "Unsupported filter.",
	"不支持的事件类型":                          "Unsupported event type.",
	"不能修改其他派派":                          "You cannot modify another Pai.",
	"主人约定不可由后台或设备改写":                    "Background and device work cannot change owner preferences.",
	"主题名不能包含凭据":                         "Topic names cannot contain credentials.",
	"主题名只能包含 1 至 48 个小写字母、数字、短横线或下划线":   "Use 1–48 lowercase letters, digits, hyphens or underscores.",
	"主题目录不能是符号链接":                       "The topic directory cannot be a symbolic link.",
	"主题笔记不存在":                           "Topic note not found.",
	"主题笔记已达 64 KiB":                     "Topic note reached 64 KiB.",
	"主题笔记已达 64 KiB，请选择其他主题或减少本批条数":      "Topic note reached 64 KiB. Use another topic or fewer entries.",
	"事件指令过长或无效":                         "Event instructions are invalid or too long.",
	"事实的日期无效":                           "Invalid fact date.",
	"事实须为 1 至 400 个字符":                  "Facts must contain 1–400 characters.",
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
	"匹配不唯一，请指定 id 和 rev": "Multiple matches. Specify id and rev.",
	"协作来源由平台维护":          "The platform maintains collaboration sources.",
	"原文替换仅适用于专题":         "Text replacement is only available for topics.",
	"原附件正在删除，请完成会话删除":    "Attachments are being removed. Finish deleting the chat.",
	"原附件正在删除，请完成排队消息删除":  "Attachments are being removed. Finish deleting the queued message.",
	"受控记忆由服务端维护":         "The server maintains this memory.",
	"受管记忆由平台维护":          "The platform maintains this memory.",
	"只能修改自己的资料":          "You can only change your own profile.",
	"只能修改自己的项目关系":        "You can only change your own project links.",
	"只能整理本轮关联会话":         "Only chats linked to this review are eligible.",
	"只能管理自己的会话":          "You can only manage your own chats.",
	"只能给自己挂载技能":          "You can only attach skills to yourself.",
	"只能编辑已参与的项目":         "Join this project before editing it.",
	"只读项目会话不能修改项目、派派或派发任务，请前往个人工作台操作":                                      "Read-only chat. Manage projects, Pais and tasks from your personal workspace.",
	"后台整理仅可使用个人记忆工具":                                                       "Only personal memory tools are available during review.",
	"后台整理授权已失效":                                                            "Review authorization expired.",
	"回复保存暂不可用，请稍后查看会话":                                                     "Could not save the reply. Check the chat later.",
	"回复失败，请重试":                                                             "The reply failed. Try again.",
	"回执正在排队重试":                                                             "The receipt is queued for retry.",
	"容量应在 64 MiB 到 10 TiB 之间 / Capacity must be between 64 MiB and 10 TiB": "Capacity must be between 64 MiB and 10 TiB.",
	"对话模型不可用":                                                              "Chat model unavailable.",
	"延续轮仅可追加记忆":                                                            "Continuation turns may only append memory.",
	"归档不参与召回":                                                              "Archived entries are excluded from recall.",
	"归档卷只读":                                                                "Archive volumes are read-only.",
	"当前专题不存在，请先核实":                                                         "Check that the topic exists.",
	"当前专题内容缺失":                                                             "Topic content is missing.",
	"当前专题目录缺失":                                                             "Topic directory is missing.",
	"当前专题索引缺失":                                                             "Topic index is missing.",
	"当前回复仍在处理中":                                                            "A reply is in progress.",
	"当前对话不可读取个人记忆":                                                         "Personal memory is unavailable in this chat.",
	"待降级事实不唯一":                                                             "Multiple facts match the demotion request.",
	"待降级事实不能为空":                                                            "Specify a fact to demote.",
	"待降级的个人记忆未命中":                                                          "No personal memory matched the demotion request.",
	"新容量必须大于该用户当前已用空间 / New capacity must exceed this user’s current usage": "New capacity must exceed current usage.",
	"无效的主题名":       "Invalid topic name.",
	"无效的原文":        "Invalid original text.",
	"无效的记忆操作":      "Invalid memory action.",
	"无效的记忆正文":      "Invalid memory content.",
	"无效的记忆版本":      "Invalid memory revision.",
	"无效的默认对话智能体":   "Invalid default chat agent.",
	"无效的默认对话模型":    "Invalid default chat model.",
	"无效设备 ID":      "Invalid device ID.",
	"无效设备类型":       "Invalid device type.",
	"无权管理该派派订阅":    "You cannot manage this Pai’s subscriptions.",
	"无法确认本轮设备活动归属": "Could not verify ownership of device activity.",
	"旧事实不能为空":      "The previous fact cannot be empty.",
	"暂不关联的项目位置：":   "Unlinked project location.",
	"更正专题须用原主题名及 replace_topic=true 提交完整新版，旧版自动归档": "Provide the original topic, full replacement and replace_topic=true. The old version will be archived.",
	"更正需要完整旧事实":             "Provide the full original fact.",
	"更正需要提供旧事实":             "Provide the original fact.",
	"替换主题需要 detail":         "Replacing a topic requires detail.",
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
	"请为主题选择删除或归档":           "Choose whether to delete or archive the topic.",
	"请先创建会话再上传附件":           "Create a chat before uploading attachments.",
	"请在云电脑模型设置中修改":          "Change this in Cloud Computer model settings.",
	"请在原连接器对话重新发送消息":        "Resend the message in the original connector conversation.",
	"请填写项目组名称":              "Enter a project group name.",
	"请指定本批次对应要点的 save_id":   "Specify the matching save_id for this batch.",
	"请指定要降级的原行":             "Specify the original line to demote.",
	"请提交简短事实，主题另传 topic":    "Provide a short fact and use topic for the subject.",
	"请提供 fact 或 facts 数组":   "Provide fact or an array of facts.",
	"请提供旧事实或主题名":            "Provide the original fact or topic name.",
	"请核对原任务结果":              "Check the original task result.",
	"请等待下游结果后再报告失败":         "Wait for the downstream result before reporting failure.",
	"请输入有效的绝对目录路径":          "Enter a valid absolute directory path.",
	"请选择当前账户未入组的项目":         "Select an ungrouped project in this account.",
	"请通过原协作单重新发送":           "Resend from the original collaboration.",
	"跳过的项目位置由平台维护":          "The platform maintains skipped project locations.",
	"长专题仅允许按版本局部更正":         "Long topics require versioned partial corrections.",
	"附件正在删除":                "Attachments are being removed.",
	"附件正在删除，请完成会话删除":        "Attachments are being removed. Finish deleting the chat.",
	"降级事实重复":                "Duplicate fact to demote.",
	"降级目标须为普通主题":            "Choose a regular topic for demotion.",
	"需要 enabled 布尔值":        "Provide a boolean value for enabled.",
	"需要修改字段":                "Specify fields to update.",
	"需要在主人工作台当前会话确认":        "Confirm in the owner’s current workspace chat.",
	"项目关系确认需要个人工作台的当前会话；外部连接器无法代替用户确认": "Confirm project links in the personal workspace. Connectors cannot confirm on your behalf.",
	"智能体未获准执行本地操作，请检查工具权限和已提交的任务":      "The agent could not get permission for local actions. Check tool permissions and submitted tasks.",
	"智能体未返回完整结果，请先核对已提交的任务":            "The agent returned an incomplete result. Check submitted tasks.",
	"云端智能体登录已失效或未就绪，请重新登录后再试":          "Sign in to your cloud agent again.",
	"云端智能体未安装或无法启动，请切换智能体或联系管理员":       "The cloud agent cannot start. Switch agents or contact the administrator.",
	"当前模型不可用，请在云端模型设置中切换模型":            "This model is unavailable. Choose another model.",
	"当前模型额度不足，请检查账号额度或切换模型":            "Model quota exhausted. Check your balance or switch models.",
	"单次输入过长，请分段发送":                     "Input too long. Send shorter messages.",
	"审批已超时，请重新发起。":                     "Approval timed out. Submit a new request.",
	"模型响应超时":                           "Model response timed out.",
	"云存储暂时繁忙":                          "Cloud storage is busy.",
	"会话不可用":                            "Chat unavailable.",
	"模型未返回答复":                          "The model did not reply.",
	"模型服务暂不可用":                         "Model service unavailable.",
	"云存储配额不足":                          "Cloud storage quota exceeded.",
	"模型执行失败":                           "Model execution failed.",
	"正在删除，请稍候":                         "Deletion in progress. Try again shortly.",
	"请先登录云电脑智能体，确认对话和执行模型":             "Sign in to the cloud agent and confirm the chat and execution models.",
	"暂时无法连接云电脑智能体":                     "Cannot connect to the cloud agent right now.",
	"云电脑智能体由平台管理员统一管理":                 "The administrator manages cloud agents.",
	"当前平台默认对话智能体暂不可用，请稍后重试或联系管理员":      "The default chat agent is unavailable. Try again or contact your administrator.",
	"请先完成或取消仍在推进的项目任务":                 "Finish or cancel active project tasks first.",
	"仅艾拉在主人工作台直发会话中可以创建派派":             "Only Ella can create Pais in a direct owner chat.",
	"需要当前主人直发轮次":                       "A direct owner turn is required.",
	"原项目已删除，此次项目确认已失效。":                "The project was deleted. This confirmation has expired.",
	"设备任务未满足主人指定的保存条件":                 "The device task did not meet the owner's save conditions.",
	"缺少可核实的主人原话或设备终态":                  "The owner's statement or final device result could not be verified.",
	"未核实为长期记忆":                         "Long-term memory could not be verified.",
	"后台整理失败，已达到重试上限":                   "Memory review failed after all retries.",
	"记忆已存在，无需重复保存":                     "Already saved in memory.",
	"未满足保存条件":                          "Save conditions were not met.",
	"旧请求未完成，请重新确认":                     "The previous request is incomplete. Confirm again.",
	"已锁定长期记忆":                          "Long-term memory locked.",
	"未找到唯一匹配的旧事实":                      "Could not uniquely identify the previous fact.",
	"已保存长期记忆":                          "Long-term memory saved.",
	"已更新长期记忆":                          "Long-term memory updated.",
	"已移除长期记忆":                          "Long-term memory removed.",
	"记忆版本已更新":                          "Memory revision updated.",
	"记忆未变化":                            "Memory unchanged.",
	"主题内容未变化":                          "Topic unchanged.",
	"回复超时未能保存，请检查任务进度后重试":              "Reply timed out. Check task progress before retrying.",
	"已发出，接收处理失败":                       "Sent, but the recipient could not process the message.",
	"执行中断，请核对会话":                       "Execution interrupted. Check the chat.",
	"会话已删除或重置":                         "Chat deleted or reset.",
	"会话已删除":                            "Chat deleted.",
	"入口已停用":                            "This endpoint is disabled.",
	"本次定时任务已取消":                        "Scheduled run canceled.",
	"请核对原任务后再手动运行":                     "Check the original task before running it again.",
	"设备当前版本暂不支持实时进度":                   "Update the device app to view live progress.",
	"设备已断开连接":                          "Device disconnected.",
	"设备连接中断，任务未送达":                     "The device disconnected before receiving the task.",
	"连接器凭据不可用":                         "Connector credentials unavailable.",
	"平台连接或认证失败":                        "Connection or authentication failed.",
	"平台认证成功":                           "Authentication succeeded.",
	"出站推送已关闭":                          "Outbound delivery is disabled.",
	"Webhook 配置无效":                     "Invalid webhook configuration.",
	"Webhook 目标必须是公网 HTTPS 地址":         "Use a public HTTPS URL for the webhook.",
	"Webhook 请求失败或超时":                  "Webhook request failed or timed out.",
	"Webhook 连接成功":                     "Webhook connected.",
	"连接器配置不完整":                         "Connector configuration incomplete.",
	"入站地址与样例签名校验通过":                    "Inbound URL and sample signature verified.",
	"入站配置或签名无效":                        "Invalid inbound configuration or signature.",
}
var messageZH = map[string]string{
	"owner approval required for secrets":                         "密钥操作需主人审批",
	"secret handle already exists":                                "密钥代号已存在",
	"secret unavailable or not authorized for this Pai":           "密钥不可用或未授权给当前派派",
	"device reconnected":                                          "设备已重新连接",
	"device disconnected or connection timed out":                 "设备已断开连接或连接超时",
	"task no longer reported by the device":                       "设备已不再报告该任务的状态",
	"agent execution failed":                                      "设备执行失败",
	"engine is not configured or unavailable":                     "执行引擎未配置或暂不可用",
	"task memory preparation failed":                              "任务记忆准备失败",
	"too many skills":                                             "技能数量超出限制",
	"invalid model or thinking configuration":                     "模型或思考配置无效",
	"skill retrieval or integrity verification failed":            "技能获取或完整性校验失败",
	"task session persistence failed":                             "任务会话保存失败",
	"task login preparation failed":                               "任务登录准备失败",
	"task MCP preparation failed":                                 "任务工具准备失败",
	"task login cleanup failed":                                   "任务登录清理失败",
	"task execution cancelled or timed out":                       "任务已取消或超时",
	"agent reported unsuccessful completion":                      "设备报告任务未成功完成",
	"invalid locale":                                              "语言标签无效，请使用规范的 BCP 47 标签",
	"invalid IANA timezone":                                       "时区无效，请使用 IANA 时区名称",
	"empty profile update":                                        "请选择需要修改的偏好",
	"invalid JSON object":                                         "请提交有效的 JSON 对象",
	"unexpected trailing JSON":                                    "请只提交一个 JSON 对象",
	"invalid or expired user":                                     "登录已失效，请重新登录",
	"trusted gateway user required":                               "请先登录",
	"user access denied":                                          "无权访问此账号",
	"user access revoked":                                         "账号访问权限已撤销",
	"not found":                                                   "未找到请求的内容",
	"invalid field":                                               "请检查输入的字段",
	"database error":                                              "数据服务暂不可用，请稍后重试",
	"internal error":                                              "服务暂不可用，请稍后重试",
	"conflicting or missing relationship":                         "关联不存在或发生冲突，请刷新后重试",
	"session was reset or deleted":                                "会话已重置或删除",
	"Cloud storage quota exceeded. Free up projects or sessions.": "个人云空间不足，请清理项目或会话",
	"invalid or oversized raster image":                           "图片无效或尺寸过大",
	"avatar storage cleanup pending":                              "正在清理旧头像，请稍后重试",
	"system avatar is protected":                                  "不能修改系统头像",
	"skill is mounted; retry with confirm=true":                   "技能已挂载，请先确认",
	"owner conversation required":                                 "请在主人的会话中操作",
	"invalid task status":                                         "任务状态无效",
	"invalid schedule kind":                                       "定时任务类型无效",
	"invalid notification status":                                 "通知状态无效",
	"project not found":                                           "项目不存在",
	"task not found":                                              "任务不存在",
	"task access denied":                                          "无权访问该任务",
	"task already closed; omit task_id/task_code for a new task":  "任务已结束，省略 task_id/task_code 可新建任务",
	"target task already closed":                                  "目标任务已结束",
	"target Pai not found":                                        "目标派派不存在",
	"ambiguous Pai name; specify the Pai ID":                      "存在同名派派，请指定派派 ID",
	executionApprovalRequired:                                     "执行未获授权，有效请求可通过 cards.send(to=\"owner\") 申请主人批准",
	"session not found":                                           "会话不存在",
	"bot not found":                                               "派派不存在",
	"device not found":                                            "设备不存在",
	"invalid id":                                                  "编号无效",
	"invalid ID":                                                  "编号无效",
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

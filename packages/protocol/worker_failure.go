package protocol

import (
	"regexp"
	"strconv"
	"strings"
)

// WorkerFailure is optional on terminal frames. Core reconstructs the display
// text except for a validated short device_blocked conclusion.
type WorkerFailure struct {
	Code string `json:"code"`
	// Retryable describes a transient condition, never permission to replay work.
	Retryable       bool               `json:"retryable"`
	Reason          string             `json:"reason"`
	SuggestedAction string             `json:"suggested_action"`
	ExitCode        int                `json:"exit_code"`
	Diagnostics     *WorkerDiagnostics `json:"diagnostics,omitempty"`
	Engine          string             `json:"engine,omitempty"`
}

// Diagnostics accepts no paths, arbitrary messages, or execution output.
// ProcessExitCode is the OS status, even when a CLI reports a different tool exit.
type WorkerDiagnostics struct {
	Stage             string `json:"stage"`
	Reason            string `json:"reason"`
	Signal            string `json:"signal,omitempty"`
	ProcessExitCode   *int   `json:"process_exit_code,omitempty"`
	TerminalFrameSeen bool   `json:"terminal_frame_seen"`
	SummaryPresent    bool   `json:"summary_present"`
	ReportPresent     bool   `json:"report_present"`
	ElapsedMS         int64  `json:"elapsed_ms"`
	StdoutBytes       int64  `json:"stdout_bytes"`
	StderrBytes       int64  `json:"stderr_bytes"`
}

// Use the validated code as the wire reason, never the peer's display text.
func (f *WorkerFailure) WithDiagnostics(d WorkerDiagnostics) *WorkerFailure {
	switch d.Stage {
	case "queue", "preflight", "spawn", "run", "parse", "report", "delivery", "cancel", "reconcile":
	default:
		d.Stage = "run"
	}
	d.Reason = f.Code
	switch d.Signal {
	case "SIGHUP", "SIGINT", "SIGQUIT", "SIGILL", "SIGTRAP", "SIGABRT", "SIGBUS", "SIGFPE", "SIGKILL", "SIGUSR1", "SIGSEGV", "SIGUSR2", "SIGPIPE", "SIGALRM", "SIGTERM", "SIGXCPU", "SIGXFSZ", "SIGSYS":
		f.Reason = d.Signal + " · " + f.Reason
	default:
		d.Signal = ""
	}
	if n := d.ProcessExitCode; n != nil && (*n < -2147483648 || int64(*n) > 4294967295) {
		d.ProcessExitCode = nil
	}
	d.ElapsedMS = max(0, d.ElapsedMS)
	d.StdoutBytes = max(0, d.StdoutBytes)
	d.StderrBytes = max(0, d.StderrBytes)
	f.Diagnostics = &d
	return f
}

var failureText = map[string][4]string{
	"upstream_failed":            {"发起执行的对话出错，已停止任务。", "核对已完成的工作后重新发起。", "Work stopped because the initiating turn failed.", "Check partial results before resubmitting."},
	"upstream_timeout":           {"上游处理超时，已停止任务。", "核对已完成的工作后分段重试。", "Work stopped because the upstream operation timed out.", "Check partial results before retrying in smaller steps."},
	"attempt_superseded":         {"任务已重开，旧执行已停止。", "请在新一轮任务中继续。", "The task reopened and the previous run stopped.", "Continue in the new task run."},
	"device_revoked":             {"设备授权已结束，任务已停止。", "核对设备授权和已完成的工作。", "Work stopped because device access ended.", "Check device authorization and partial results."},
	"task_already_active":        {"本机已接收同一任务。", "请先查看原任务进度。", "This device already has the task.", "Check the original task's progress."},
	"queue_full":                 {"这台设备的任务已满。", "请稍后重试或选择其他设备。", "This device is at capacity.", "Try later or choose another device."},
	"queue_timeout":              {"电脑负载过高，等待执行超时。", "降低电脑负载或选择其他设备。", "Timed out waiting for device capacity.", "Reduce the load or choose another device."},
	"stale_lock_conflict":        {"无法确认原任务进程已退出。", "检查原进程和已完成的工作后再发起。", "The previous process may still be running.", "Check the process and prior work before resubmitting."},
	"agent_signaled":             {"执行进程收到信号后退出。", "检查设备资源和已完成的工作。", "A signal terminated the process.", "Check device resources and partial results."},
	"turn_failed":                {"执行工具报告本轮失败。", "检查执行工具状态和已完成的工作。", "The tool reported a failed turn.", "Check the tool and partial results."},
	"parse_failed":               {"无法解析执行工具的输出。", "核对执行工具版本和输出格式。", "The tool output could not be parsed.", "Check the tool version and output format."},
	"no_terminal_frame":          {"执行工具未返回结束事件。", "核对工具版本和已完成的工作。", "The tool returned no completion event.", "Check the tool version and partial results."},
	"host_lost":                  {"设备已不再报告该任务的状态", "核对设备上的进程和已完成的工作。", "The device no longer reports this task.", "Check the process and partial results."},
	"disconnect_expired":         {"设备断连后未在时限内恢复。", "检查设备连接和已完成的工作。", "The device did not reconnect in time.", "Check the connection and partial results."},
	"report_failed":              {"执行报告未能保存。", "检查存储空间和报告格式。", "The execution report could not be saved.", "Check storage and the report format."},
	"delivery_failed":            {"执行回报未能送达。", "检查设备连接和已完成的工作。", "The execution result could not be delivered.", "Check the connection and partial results."},
	"workspace_unavailable":      {"设备工作区准备失败。", "检查工作区和可用存储空间。", "The workspace could not be prepared.", "Check the workspace and free storage."},
	"output_processing_failed":   {"执行输出处理失败。", "检查工具状态和已完成的工作。", "The tool output could not be processed.", "Check the tool and partial results."},
	"model_unavailable":          {"设备目录中没有可用的指定来源和模型。", "请核对执行工具、来源和模型。", "The requested provider and model are unavailable on this device.", "Check the engine, provider and model."},
	"thinking_unsupported":       {"所选执行工具或模型不支持该思考强度。", "请选择目录支持的思考强度。", "The execution tool or model does not support this thinking level.", "Choose a supported thinking level."},
	"permission_unavailable":     {"无法在指定执行工具上沿用设备的执行权限。", "请使用兼容当前权限的执行工具。", "This engine cannot preserve the device's execution permission.", "Choose an engine compatible with the current permission."},
	"override_unsupported":       {"该设备不支持单次指定执行模型或思考强度。", "请使用支持指定模型的个人设备。", "This device does not support per-job model or thinking overrides.", "Use a personal device with model selection."},
	"agent_not_installed":        {"电脑未安装所需执行工具。", "在「设备 → 该电脑」一键安装。", "The execution tool is not installed.", "Install it under Devices → this computer."},
	"agent_not_logged_in":        {"执行工具尚未登录。", "在「设备 → 该电脑」点击登录。", "The execution tool is not signed in.", "Sign in under Devices → this computer."},
	"agent_update_required":      {"执行工具版本过旧。", "在「设备 → 该电脑」一键更新。", "The execution tool is out of date.", "Update it under Devices → this computer."},
	"agent_disabled":             {"执行工具未启用。", "在「设备 → 该电脑」启用执行工具。", "The execution tool is disabled.", "Enable it under Devices → this computer."},
	"agent_unhealthy":            {"执行工具未通过体检。", "在「设备 → 该电脑」重新体检或重装。", "The execution tool failed its health check.", "Check or reinstall it under Devices → this computer."},
	"agent_selection_required":   {"尚未选定执行工具。", "在「设备 → 该电脑」设置默认执行工具。", "No execution tool is selected.", "Select a default tool under Devices → this computer."},
	"device_offline":             {"电脑当前离线。", "检查电脑连接或选择其他在线电脑。", "The computer is offline.", "Check its connection or choose another online computer."},
	"image_unsupported":          {"当前执行模型不支持看图。", "请选择支持看图的模型。", "The execution model does not support images.", "Choose a model that accepts images."},
	"image_unavailable":          {"目标设备无法读取本次消息的原图。", "请确认原图已传到目标设备且仍可用。", "The original image is unavailable on the target device.", "Check that the original is available on that device."},
	"device_update_required":     {"电脑上的派派协作版本过旧。", "更新派派协作后重试。", "PaiCo is out of date on this computer.", "Update PaiCo and retry."},
	"device_updating":            {"电脑正在更新。", "更新完成后重试。", "The computer is updating.", "Retry after the update."},
	"device_unavailable":         {"没有已就绪的电脑。", "检查设备连接和执行工具状态。", "No computer is ready.", "Check device connections and execution tools."},
	"invalid_directory":          {"工作目录无效或不可用。", "选择可访问的文件夹并使用绝对路径。", "The working directory is unavailable.", "Use an accessible folder with an absolute path."},
	"cloud_provider_unavailable": {cloudUnavailable, "请在设备中启用执行并选择可用模型，或联系管理员。", cloudUnavailableEN, "Enable execution and select an available model under Devices, or contact an administrator."},
	"agent_auth_expired":         {"执行工具的认证已失效。", "重新登录执行工具或检查服务提供商的认证。", "Authentication is no longer valid.", "Sign in again or check provider credentials."},
	"agent_quota_exhausted":      {"模型可用额度不足。", "检查额度或切换模型。", "Model quota exhausted.", "Check quota or switch models."},
	"agent_rate_limited":         {"模型服务限制了请求频率。", "稍后重试或切换模型。", "The model service is rate limiting requests.", "Retry later or switch models."},
	"agent_network_error":        {"无法连接模型服务。", "检查网络和代理设置。", "The model service is unreachable.", "Check the network and proxy settings."},
	"agent_start_failed":         {"执行工具无法启动。", "检查程序完整性和执行权限，必要时重装。", "The execution tool could not start.", "Check installation and permissions or reinstall the tool."},
	"agent_exit_nonzero":         {"执行进程异常退出。", "检查执行工具和任务输入后重试。", "The execution process exited unsuccessfully.", "Check the tool and task input before retrying."},
	"execution_timeout":          {"设备执行超时。", "核对已完成的工作后分段重试。", "Execution timed out.", "Check partial results before retrying in smaller steps."},
	"execution_canceled":         {"设备执行已取消。", "如仍需执行，请重新提交。", "Execution was canceled.", "Resubmit if still needed."},
	"execution_interrupted":      {"设备执行中断。", "先核对已完成的工作再重试。", "Execution was interrupted.", "Check partial results before retrying."},
	"sandbox_failed":             {"设备无法启动沙箱。", "联系管理员检查执行环境。", "The sandbox could not start.", "Ask the administrator to check the execution environment."},
	"approval_required":          {"执行工具未获操作许可，任务已结束。", "检查设备上的工具权限，核对已完成的工作后重新发起。", "The task ended without tool approval.", "Review tool permissions and partial results before resubmitting."},
	"approval_expired":           {"本次权限请求已过期，任务已结束。", "核对已完成的工作后重新发起。", "The permission request expired and the task ended.", "Check partial results before resubmitting."},
	"approval_unavailable":       {"执行工具已停止等待，本次请求已失效。", "核对设备状态和已完成的工作后重新发起。", "The tool is no longer waiting for approval.", "Check the device and partial results before resubmitting."},
	"confirmation_unavailable":   {"这次任务无法继续确认，已结束。", "请在对话中重新发起。", "This task ended because confirmation was unavailable.", "Start a new request in chat."},
	"write_failed":               {"设备未能写入目标文件。", "检查目录写入权限和可用空间。", "The device could not write the target file.", "Check write access and free space."},
	"storage_unavailable":        {"个人云空间暂不可用。", "稍后重试。", "Cloud storage is temporarily unavailable.", "Retry later."},
	"skill_unavailable":          {"任务技能下载或校验失败。", "检查网络和技能版本。", "Task skill download or verification failed.", "Check the network and skill version."},
	"empty_result":               {"执行工具未返回有效结果。", "检查执行工具的运行状态。", "The execution tool returned no valid result.", "Check the tool status."},
	"storage_quota_exceeded":     {"个人云空间容量不足。", "释放空间后重试。", "Cloud storage quota exceeded.", "Free up space and retry."},
	"execution_failed":           {"执行工具未能完成任务。", "", "The execution tool could not complete the task.", ""},

	"secret_unavailable":          {"执行所需的设备密钥不可用。", "请在设备上检查密钥名称和授权。", "A required device secret is unavailable.", "Check the secret name and access on the device."},
	"access_denied":               {"执行时访问被拒绝，任务已结束。", "检查设备上的访问权限后重新发起。", "The task ended because access was denied.", "Check access permissions on the device before resubmitting."},
	"workspace_permission_denied": {"系统拒绝访问工作文件夹。", "检查设备上的文件夹访问权限。", "The system denied access to the working folder.", "Check folder permissions on the computer."},
}

func ExecutionFailure(code string, exit int, english bool) *WorkerFailure {
	message, ok := failureText[code]
	if !ok {
		code, message = "execution_failed", failureText["execution_failed"]
	}
	i := 0
	if english {
		i = 2
	}
	f := &WorkerFailure{Code: code, Reason: message[i], SuggestedAction: message[i+1]}
	switch code {
	case "agent_network_error", "agent_rate_limited", "device_offline", "device_updating", "storage_unavailable":
		f.Retryable = true
	}
	if exit != 0 && exit >= -2147483648 && int64(exit) <= 4294967295 {
		f.ExitCode = exit
		if english {
			f.Reason = "Exit code " + strconv.Itoa(exit) + ": " + f.Reason
		} else {
			f.Reason = "退出码 " + strconv.Itoa(exit) + "：" + f.Reason
		}
	}
	return f
}

// Match known failure signals only. Diagnostics never become protocol text.
var diagnostics = []struct {
	code   string
	marker *regexp.Regexp
}{
	{"agent_auth_expired", regexp.MustCompile(`(?i)\b(?:authentication_error|^401|401 unauthorized|(?:http|status(?:[ _]code)?|error)[: "=]*401|unauthorized|invalid[_ ](?:api[_ ]key|token|grant)|authentication (?:failed|error)|(?:token|credentials?) (?:has |have )?(?:expired|revoked)|refresh_token_reused)\b`)},
	{"agent_not_logged_in", regexp.MustCompile(`(?i)\b(?:not (?:logged in|signed in|authenticated)|please (?:log in|sign in|run [^\n]{0,30}login)|login required|authentication required|sign in required)\b`)},
	{"agent_quota_exhausted", regexp.MustCompile(`(?i)\b(?:insufficient[_ ]quota|quota (?:has been )?exceeded|usage limit|credit balance|out of credits|billing hard limit|resource_exhausted)\b|额度不足`)},
	{"agent_rate_limited", regexp.MustCompile(`(?i)\b(?:^429|429 too many requests|(?:http|status(?:[ _]code)?|error)[: "=]*429|too many requests|rate[_ -]?limit(?:ed|ing|_exceeded|_error)?)\b`)},
	{"sandbox_failed", regexp.MustCompile(`沙箱.{0,8}(?:无法启动|启动失败)`)},
	{"write_failed", regexp.MustCompile(`文件未写入|无法写入文件`)},
	{"invalid_directory", regexp.MustCompile(`目录不存在|工作目录无效`)},
	{"execution_timeout", regexp.MustCompile(`(?i)\b(?:timed out|timeout|etimedout|deadline exceeded)\b|执行超时`)},
	{"agent_network_error", regexp.MustCompile(`(?i)\b(?:econnrefused|econnreset|enotfound|eai_again|enetunreach|network (?:error|is unreachable)|fetch failed|connection (?:refused|reset|error)|proxy(?:connect| error)|no such host|failed to connect|error sending request)\b`)},
}

func DiagnosticCode(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		for _, d := range diagnostics {
			if d.marker.MatchString(line) {
				return d.code
			}
		}
	}
	return ""
}

var legacyFailureCodes = map[string]string{
	"DEVICE_SANDBOX_FAILED": "sandbox_failed", "DEVICE_APPROVAL_REQUIRED": "approval_required", "DEVICE_WRITE_FAILED": "write_failed",
	"CLOUD_STORAGE_QUOTA_EXCEEDED":            "storage_quota_exceeded",
	"engine is not configured or unavailable": "agent_unhealthy", "task execution cancelled or timed out": "execution_interrupted",
	"Agy 登录已失效，请重新登录": "agent_auth_expired", "Agy 登录资料无效": "agent_not_logged_in", "Agy 登录资料已变更": "agent_auth_expired",
	"云电脑执行引擎未开放或不可用": "cloud_provider_unavailable", "云电脑执行账号不可用": "cloud_provider_unavailable",
	"云电脑执行环境启动失败": "agent_start_failed", "云电脑任务已中断": "execution_interrupted",
	"无法确认原任务会话，请先核实执行结果": "execution_interrupted",
	"云存储暂时繁忙，请稍后重试":      "storage_unavailable", "云存储服务暂不可用": "storage_unavailable",
	"task login preparation failed":                    "agent_unhealthy",
	"skill retrieval or integrity verification failed": "skill_unavailable", "执行器未返回有效结果": "empty_result",
	"设备连接中断，任务未送达": "device_offline", "The device disconnected before receiving the task.": "device_offline",
	"设备已断开连接或连接超时": "device_offline", "device disconnected or connection timed out": "device_offline",
	"设备已不再报告该任务的状态": "execution_interrupted", "task no longer reported by the device": "execution_interrupted",
	"服务重启，任务中断": "execution_interrupted", "Task interrupted by a service restart.": "execution_interrupted",
}

// Older nodes send only Log. Retain recognized facts, not arbitrary logs.
func LegacyFailure(summary string, english bool) *WorkerFailure {
	if reason, ok := BlockedResult(summary); ok {
		return BlockedFailure(reason, english)
	}
	code := legacyFailureCodes[summary]
	exit := WorkerExitCode(summary)
	if code == "" {
		code = DiagnosticCode(summary)
	}
	if code == "" && exit != 0 {
		code = "agent_exit_nonzero"
	}
	return ExecutionFailure(code, exit, english)
}

// Keep only a short prose cause, never arbitrary diagnostics or paths.
var blockedEnglish = regexp.MustCompile(`^[A-Za-z]{1,16}( [A-Za-z]{1,16})+[.]?$`)
var blockedCredential = regexp.MustCompile(`(?i)token|secret|password|passwd|credential|bearer|cookie|authorization|key|口令|凭据|验证码`)

func BlockedFailure(reason string, english bool) *WorkerFailure {
	if i := strings.IndexAny(reason, "[/\\\r\n"); i >= 0 {
		reason = strings.TrimRight(reason[:i], " :：")
	}
	reason = strings.TrimSpace(reason)
	f := ExecutionFailure("execution_failed", 0, english)
	if (SafeFailureConclusion(reason) || len(reason) <= 72 && blockedEnglish.MatchString(reason)) && !blockedCredential.MatchString(reason) {
		f.Code, f.Reason = DeviceBlocked, reason
	}
	return f
}

// A legacy success can be downgraded by WorkerSummaryFailure. Only short
// single-line conclusions without paths, identifiers or credentials survive.
var plainConclusion = regexp.MustCompile(`^[\p{Han} ，。！？：、*0-9]{1,72}$`)

func SafeFailureConclusion(summary string) bool {
	return plainConclusion.MatchString(summary) && !strings.ContainsAny(exitEvidence.ReplaceAllString(summary, ""), "0123456789") && !strings.Contains(summary, "密钥") && !strings.Contains(summary, "密码") && !strings.Contains(summary, "令牌")
}

var exitEvidence = regexp.MustCompile(`(?i)(?:agent exited unsuccessfully \(code |exit[ _-]?(?:code|status)|退出(?:状态)?码)[*_\x60 \t]*[:：=]?[*_\x60 \t]*([1-9][0-9]{0,4})\b`)

func WorkerExitCode(summary string) int {
	if parts := exitEvidence.FindStringSubmatch(summary); parts != nil {
		n, _ := strconv.Atoi(parts[1])
		return n
	}
	return 0
}

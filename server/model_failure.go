package main

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"
)

// Only fixed categories may cross the runtime boundary. Never use error
// text as a log field or as a durable failure reason.
type modelFailure string

func (f modelFailure) Error() string { return string(f) }

const (
	hostContextCapacity   modelFailure = "host_context_capacity"
	hostInputTooLarge     modelFailure = "host_input_too_large"
	modelTimeout          modelFailure = "model_timeout"
	approvalExpired       modelFailure = "approval_expired"
	approvalExpiredCode                = "APPROVAL_EXPIRED"
	storageBusy           modelFailure = "storage_busy"
	sessionUnavailable    modelFailure = "session_unavailable"
	modelEmpty            modelFailure = "empty_reply"
	cliActionDenied       modelFailure = "cli_action_denied"
	cliIncomplete         modelFailure = "cli_incomplete"
	cliAuthRequired       modelFailure = "cli_auth_required"
	cliNotFound           modelFailure = "cli_not_found"
	cliModelUnavailable   modelFailure = "cli_model_unavailable"
	cliQuotaExhausted     modelFailure = "cli_quota_exhausted"
	cliInputTooLarge      modelFailure = "cli_input_too_large"
	modelImageUnsupported modelFailure = "model_image_unsupported"
	modelRejected         modelFailure = "model_rejected"
)

// The host reports a category, never display text. Only the registered
// connection determines whether the user can fix a local login.
type turnFailure struct {
	modelFailure
	cloud bool
}

func (f turnFailure) Unwrap() error { return f.modelFailure }
func (f turnFailure) reason() string {
	if !f.cloud {
		switch f.modelFailure {
		case cliAuthRequired:
			return "本机智能体登录已失效，请在设备上重新登录"
		case cliNotFound:
			return "本机智能体无法启动，请检查安装状态"
		case cliModelUnavailable:
			return "当前模型不可用，请切换模型"
		case cliQuotaExhausted:
			return "当前模型额度不足，请切换模型"
		case "cli_exit":
			return "智能体异常退出，请检查设备上的智能体"
		}
	}
	switch f.modelFailure {
	case modelTimeout:
		return "模型请求超时，请重试"
	case "model_network":
		return "模型网络连接失败，请稍后重试"
	case "model_rate_limited":
		return "模型请求过于频繁，请稍后重试"
	case "cli_exit":
		return "云端智能体异常退出，请稍后重试"
	case "cli_invalid_tool":
		return "派派发起了无效的工具请求"
	case "host_storage_unavailable":
		return "派派所在设备暂时无法读取数据"
	case "host_timeout":
		return "派派所在设备响应超时"
	case "host_agent_unavailable":
		return "派派所在设备的智能体不可用"
	case "host_model_unavailable":
		return "当前模型不可用，请切换模型"
	case "credential_denied":
		return "回复中包含受保护的凭据，未发送"
	case "runtime_failed":
		return "回复失败，请重试"
	}
	return f.modelFailure.reason()
}

func failureClass(err error) modelFailure {
	var category modelFailure
	switch {
	case err == nil:
		return modelEmpty
	case errors.As(err, &category):
		return category
	case errors.Is(err, context.DeadlineExceeded):
		return modelTimeout
	case errors.Is(err, context.Canceled):
		return sessionUnavailable
	default:
		return modelRejected
	}
}
func (f modelFailure) cliCode() string {
	switch f {
	case cliActionDenied, cliIncomplete, cliAuthRequired, cliNotFound, cliModelUnavailable, cliQuotaExhausted, cliInputTooLarge, modelImageUnsupported:
		return strings.ToUpper(string(f))
	}
	return ""
}

func (f modelFailure) reason() string {
	switch f {
	case cliActionDenied:
		return "智能体未获准执行本地操作，请检查工具权限和已提交的任务"
	case cliIncomplete:
		return "智能体未返回完整结果，请先核对已提交的任务"
	case cliAuthRequired:
		return "云端模型不可用，请选择其他模型或联系管理员"
	case cliNotFound:
		return "云端智能体未安装或无法启动，请切换智能体或联系管理员"
	case cliModelUnavailable:
		return "当前模型不可用，请在云端模型设置中切换模型"
	case cliQuotaExhausted:
		return "当前模型额度不足，请切换模型或联系管理员"
	case modelImageUnsupported:
		return "当前模型不支持图片，请切换模型"
	case hostContextCapacity:
		return "宿主可接收的上下文容量不足，请稍后重试或缩短输入"
	case hostInputTooLarge:
		return "当前宿主只支持 256 KiB 的单帧传输，请更新宿主或缩短本次输入后再试"
	case cliInputTooLarge:
		return "单次输入过长，请分段发送"
	case approvalExpired:
		return "审批已超时，请重新发起。"
	case modelTimeout:
		return "模型响应超时"
	case storageBusy:
		return "云存储暂时繁忙"
	case sessionUnavailable:
		return "会话不可用"
	case modelEmpty:
		return "模型未返回答复"
	default:
		return "模型执行失败"
	}
}

func logWorkerFailure(event, worker string, started time.Time) {
	if v := recover(); v != nil {
		if !validID.MatchString(worker) {
			worker = ""
		}
		log.Printf("event=%s class=rejected worker_id=%s elapsed_ms=%d attempt=1", event, worker, time.Since(started).Milliseconds())
		panic(v)
	}
}

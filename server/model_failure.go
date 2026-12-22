package main

import (
	"context"
	"encoding/json"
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
	hostInputTooLarge     modelFailure = "host_input_too_large"
	modelTimeout          modelFailure = "model_timeout"
	approvalExpired       modelFailure = "approval_expired"
	approvalExpiredCode                = "APPROVAL_EXPIRED"
	storageBusy           modelFailure = "storage_busy"
	storageUnavailable    modelFailure = "storage_unavailable"
	sessionUnavailable    modelFailure = "session_unavailable"
	modelEmpty            modelFailure = "empty_reply"
	runtimeUnavailable    modelFailure = "runtime_unavailable"
	cliActionDenied       modelFailure = "cli_action_denied"
	cliIncomplete         modelFailure = "cli_incomplete"
	cliAuthRequired       modelFailure = "cli_auth_required"
	cliNotFound           modelFailure = "cli_not_found"
	cliModelUnavailable   modelFailure = "cli_model_unavailable"
	cliQuotaExhausted     modelFailure = "cli_quota_exhausted"
	cliInputTooLarge      modelFailure = "cli_input_too_large"
	modelImageUnsupported modelFailure = "model_image_unsupported"
	modelRejected         modelFailure = "model_rejected"
	modelQuota            modelFailure = "quota_exceeded"
)

func runtimeFailure(status int, body []byte) modelFailure {
	var e struct{ Code modelFailure }
	_ = json.Unmarshal(body, &e)
	switch e.Code {
	case approvalExpiredCode, approvalExpired:
		return approvalExpired
	case cliActionDenied, cliIncomplete, cliAuthRequired, cliNotFound, cliModelUnavailable, cliQuotaExhausted, cliInputTooLarge, modelImageUnsupported, storageBusy, storageUnavailable, modelTimeout, modelEmpty:
		return e.Code
	case "chat_canceled", "chat_engine_unavailable", "chat_session_unrecoverable", sessionUnavailable:
		return sessionUnavailable
	}
	switch {
	case status == 408 || status == 504:
		return modelTimeout
	case status == 429 || status >= 500:
		return runtimeUnavailable
	default:
		return modelRejected
	}
}
func failureClass(err error) modelFailure {
	var category modelFailure
	var quota quotaExceeded
	switch {
	case err == nil:
		return modelEmpty
	case errors.As(err, &category):
		return category
	case errors.Is(err, context.DeadlineExceeded):
		return modelTimeout
	case errors.Is(err, context.Canceled):
		return sessionUnavailable
	case errors.Is(err, errStorageBusy):
		return storageBusy
	case errors.As(err, &quota):
		return modelQuota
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

func (f modelFailure) retryable() bool {
	switch f {
	case modelTimeout, storageBusy, storageUnavailable, modelEmpty, runtimeUnavailable:
		return true
	}
	return false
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
	case hostInputTooLarge:
		return "消息和已挂载技能合计超过 256 KiB，请缩短消息或精简、卸载技能后重试"
	case cliInputTooLarge:
		return "单次输入过长，请分段发送"
	case approvalExpired:
		return "审批已超时，请重新发起。"
	case modelTimeout:
		return "模型响应超时"
	case storageBusy:
		return "云存储暂时繁忙"
	case storageUnavailable:
		return "云存储服务暂不可用"
	case sessionUnavailable:
		return "会话不可用"
	case modelEmpty:
		return "模型未返回答复"
	case runtimeUnavailable:
		return "模型服务暂不可用"
	case modelQuota:
		return "云存储配额不足"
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

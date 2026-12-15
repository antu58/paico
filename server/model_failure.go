package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"
)

// Only fixed categories may cross the runtime boundary. Never use error
// text as a log field or as a durable failure reason.
type modelFailure string

func (f modelFailure) Error() string { return string(f) }

const (
	modelTimeout        modelFailure = "model_timeout"
	approvalExpired     modelFailure = "approval_expired"
	approvalExpiredCode              = "APPROVAL_EXPIRED"
	storageBusy         modelFailure = "storage_busy"
	storageUnavailable  modelFailure = "storage_unavailable"
	sessionUnavailable  modelFailure = "session_unavailable"
	modelEmpty          modelFailure = "empty_reply"
	runtimeUnavailable  modelFailure = "runtime_unavailable"
	cliAuthRequired     modelFailure = "cli_auth_required"
	cliAuthRequiredCode              = "CLI_AUTH_REQUIRED"
	modelRejected       modelFailure = "model_rejected"
	modelQuota          modelFailure = "quota_exceeded"
)

func runtimeFailure(status int, body []byte) modelFailure {
	var e struct{ Code modelFailure }
	_ = json.Unmarshal(body, &e)
	switch e.Code {
	case approvalExpiredCode, approvalExpired:
		return approvalExpired
	case cliAuthRequired, storageBusy, storageUnavailable, modelTimeout, modelEmpty:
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
func (f modelFailure) retryable() bool {
	switch f {
	case modelTimeout, storageBusy, storageUnavailable, modelEmpty, runtimeUnavailable:
		return true
	}
	return false
}
func (f modelFailure) reason() string {
	switch f {
	case cliAuthRequired:
		return "云端 Agy 登录已失效或未就绪，请重新登录后再试"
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

package protocol

import (
	"encoding/json"
	"regexp"
	"strings"
)

const DeviceBlocked = "device_blocked"

const failureBoundary = `(?:[\s*。，、：:！!；;.（(【\[《<\x60]|$)`

// A model can finish normally while explicitly reporting a failed task.
// Check conclusions, not arbitrary mentions of failures in the document.
// Core applies the same rule to results from older runners before projection.
var failedConclusion = regexp.MustCompile(`(?im)^[\s#*_•-]*(?:` +
	`(?:(?:最终|本次|本轮)?(?:执行|任务|命令)?(?:结果|结论|状态)[*_ \t]*[：:][*_ \t]*)?(?:本次|本轮|最终)?` +
	`(?:任务(?:执行)?|执行|(?:文件|手册|文档)?(?:创建|写入|生成)|交付)(?:仍然|仍|已)?失败` + failureBoundary +
	`|(?:文件|手册|文档)(?:尚未|未能|未|没有|无法)(?:成功)?(?:写入|创建|生成)` +
	`|(?:未能|无法|没有|尚未)(?:成功)?(?:创建|写入|生成)(?:任何)?(?:文件|手册|文档)` +
	`|(?:最终|本次|本轮)?(?:执行|任务|命令)?(?:结果|结论|状态)[*_ \t]*[：:][*_ \t]*失败` + failureBoundary +
	`|(?:(?:final[ \t]+)?(?:task[ \t]+|execution[ \t]+)?(?:result|status|outcome)[*_ \t]*[:：][*_ \t]*(?:failed|failure)\b)` +
	`|(?:exit[ _-]?(?:code|status)|退出(?:状态)?码)[*_\x60 \t]*[:：=]?[*_\x60 \t]*-?[1-9][0-9]*_*\b` +
	`|(?:(?:result|status|outcome)[*_ \t]*[:：][*_ \t]*)?(?:task failed|execution failed|command failed|file creation failed|failed to (?:create|write|execute|complete)|(?:could not|unable to) (?:create|write))\b)`)

var recoveredConclusion = regexp.MustCompile(`(?i)(?:重试后|随后|最终|改用.{1,24}后|现已)(?:已|成功)?(?:创建|写入|完成|解决|修复)(?:成功|了|文件|手册|任务|[。，！\s]|$)` +
	`|(?:重试|补救|重新写入|重新创建)成功(?:[。，！\s]|$)|(?:retry succeeded|successfully retried)\b`)

// Only a standalone final object is a control signal. A missing or
// malformed reason must not turn a blocked result into success.
func BlockedResult(summary string) (string, bool) {
	var result struct {
		Type   string
		Reason any
	}
	if !strings.Contains(summary, DeviceBlocked) || json.Unmarshal([]byte(summary), &result) != nil || result.Type != DeviceBlocked {
		return "", false
	}
	reason, _ := result.Reason.(string)
	return reason, true
}

func WorkerSummaryFailure(summary string) string {
	if strings.TrimSpace(summary) == "" {
		return "执行器未返回有效结果"
	}
	if _, blocked := BlockedResult(summary); blocked {
		return BoundWorkerSummary(summary)
	}
	if matches := failedConclusion.FindAllStringIndex(summary, -1); len(matches) > 0 && !recoveredConclusion.MatchString(summary[matches[len(matches)-1][0]:]) {
		return BoundWorkerSummary(summary)
	}
	return ""
}

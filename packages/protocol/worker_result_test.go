package protocol

import "testing"

func TestFailureConclusionPreservesEvidence(t *testing.T) {
	for _, reason := range []string{"未找到指定文件", "Permission denied"} {
		s := `{"type":"device_blocked","reason":"` + reason + `"}`
		if f := LegacyFailure(WorkerSummaryFailure(s), false); f.Code != DeviceBlocked || f.Reason != reason {
			t.Errorf("lost blocked reason: %+v", f)
		}
	}
	if f := LegacyFailure(`{"type":"device_blocked","reason":"Permission denied: /Users/private"}`, true); f.Reason != "Permission denied" {
		t.Fatal("path not removed from cause", f)
	}
	for _, reason := range []string{`null`, `{"nested":"private"}`, `"/Users/private"`, `"token=private"`, `"密钥：私有"`} {
		s := `{"type":"device_blocked","reason":` + reason + `}`
		if WorkerSummaryFailure(s) == "" || LegacyFailure(s, false).Code != "execution_failed" {
			t.Errorf("unsafe blocked result: %s", s)
		}
	}
	for _, s := range []string{
		`{"type":"device_blocked"}`, `{ "type": "device_blocked" }`,
		"执行状态：失败，退出码 1，目录不存在", "**结果**：执行失败，退出码 7", "### **执行结果：** 失败",
		"## Task status: failed (exit code 1)", "**Result**: execution failed. Exit code: 12", "Exit code: 19", "退出码：1",
		"- **执行状态**：执行失败（非零退出码）\n- **退出码**：`1`",
		"执行状态：执行失败（非零退出码）", "执行失败(error)", "结果：失败【异常】", "任务失败[1]", "执行失败`exit 1`",
		"退出码：`1`", "**退出码**：`1`", "exit_code: `1`", "exit status = **12**", "退出状态码：_2_",
	} {
		if WorkerSummaryFailure(s) != s {
			t.Errorf("lost failure: %s", s)
		}
	}
	for _, s := range []string{
		`Explanation: {"type":"device_blocked"}`, `{"example":{"type":"device_blocked"}}`,
		"执行状态：成功", "包含“执行失败”的示例", "结果：执行失败，重试成功。", "Exit code: 0", "Task failed, retry succeeded.",
		"exit code 0", "退出码：0", "退出码：`0`", "**退出码**：`0`", "exit_code: `0`",
		"执行状态：执行失败（非零退出码）\n- **退出码**：`1`\n重试成功。",
	} {
		if WorkerSummaryFailure(s) != "" {
			t.Errorf("false failure: %s", s)
		}
	}
}

func TestImageCapabilityAndGenericFailure(t *testing.T) {
	for _, english := range []bool{false, true} {
		missing := ExecutionFailure("image_unavailable", 0, english)
		unsupported := ExecutionFailure("image_unsupported", 0, english)
		if unsupported.Code != "image_unsupported" || unsupported.Reason == missing.Reason || unsupported.Retryable {
			t.Fatal("image capability and missing original are distinct")
		}
		if ExecutionFailure("execution_failed", 0, english).SuggestedAction != "" {
			t.Fatal("generic failure has no actionable suggestion")
		}
	}
}

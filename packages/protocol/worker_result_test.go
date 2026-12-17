package protocol

import "testing"

func TestFailureConclusionPreservesEvidence(t *testing.T) {
	for _, s := range []string{"执行状态：失败，退出码 1，目录不存在", "**结果**：执行失败，退出码 7", "### **执行结果：** 失败", "## Task status: failed (exit code 1)", "**Result**: execution failed. Exit code: 12", "Exit code: 19", "退出码：1"} {
		if WorkerSummaryFailure(s) != s {
			t.Errorf("lost failure: %s", s)
		}
	}
	for _, s := range []string{"执行状态：成功", "包含“执行失败”的示例", "结果：执行失败，重试成功。", "Exit code: 0", "Task failed, retry succeeded."} {
		if WorkerSummaryFailure(s) != "" {
			t.Errorf("false failure: %s", s)
		}
	}
}

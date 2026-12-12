package main

import (
	"strings"
	"unicode/utf8"
)

func memberSummary(custom, role, persona string) string {
	if custom = strings.TrimSpace(custom); custom != "" {
		require(len([]rune(custom)) <= 120, 400, "summary too long")
		return custom
	}
	// When only a persona was supplied, prefer its first complete sentence.
	// Never slice a sentence in the middle or prepend a generated role label.
	for _, sentence := range strings.Split(strings.TrimSpace(persona), "\n") {
		sentence = strings.Join(strings.Fields(sentence), " ")
		if end := strings.IndexAny(sentence, "。！？!?"); end >= 0 {
			// Include the punctuation; its byte width depends on the language.
			_, width := utf8.DecodeRuneInString(sentence[end:])
			sentence = sentence[:end+width]
		}
		if sentence != "" && len([]rune(sentence)) <= 120 {
			return sentence
		}
		if sentence != "" {
			break
		}
	}
	defaults := map[string]string{
		"secretary":       "我协助安排个人事务、创建派派和项目，并协调其他派派。",
		"group_manager":   "我统筹组内项目，协调目标、进度与跨项目协作。",
		"project_manager": "我负责项目目标、计划、进度与其他派派协作。",
		"product":         "我梳理产品目标与需求，规划功能及验收标准。",
		"design":          "我负责体验与视觉设计，完善交互及可用性。",
		"developer":       "我负责技术方案、功能开发与代码质量。",
		"qa":              "我制定测试计划，验证功能质量与交付结果。",
		"ops":             "我负责部署、运行维护与服务稳定性。",
		"growth":          "我分析增长机会，推动实验并复盘效果。",
	}
	if s := defaults[role]; s != "" {
		return s
	}
	return "我协助推进项目任务并跟踪交付结果。"
}

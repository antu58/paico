package main

import (
	"strings"
	"unicode/utf8"
)

func memberSummary(custom, role, persona string) string {
	return memberSummaryIn("", custom, role, persona)
}
func memberSummaryIn(lang, custom, role, persona string) string {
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
		"secretary":       localized(lang, "我协助安排个人事务、创建派派和项目，并协调其他派派。", "I handle personal tasks, create Pais and projects, and coordinate with other Pais."),
		"group_manager":   localized(lang, "我统筹组内项目，协调目标、进度与跨项目协作。", "I coordinate goals, progress and collaboration across projects."),
		"project_manager": localized(lang, "我负责项目目标、计划、进度与其他派派协作。", "I manage project goals, plans and progress with other Pais."),
		"product":         localized(lang, "我梳理产品目标与需求，规划功能及验收标准。", "I define product goals, features and acceptance criteria."),
		"design":          localized(lang, "我负责体验与视觉设计，完善交互及可用性。", "I design interfaces and improve interactions and usability."),
		"developer":       localized(lang, "我负责技术方案、功能开发与代码质量。", "I design technical solutions, build features and maintain code quality."),
		"qa":              localized(lang, "我制定测试计划，验证功能质量与交付结果。", "I plan tests and verify features and deliverables."),
		"ops":             localized(lang, "我负责部署、运行维护与服务稳定性。", "I maintain deployments, operations and reliability."),
		"growth":          localized(lang, "我分析增长机会，推动实验并复盘效果。", "I identify growth opportunities, run experiments and review results."),
	}
	if s := defaults[role]; s != "" {
		return s
	}
	return localized(lang, "我协助推进项目任务并跟踪交付结果。", "I help with project tasks and track results.")
}

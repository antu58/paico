package main

import (
	"regexp"
	"strconv"
	"strings"
)

// RFC 9110 §12.5.4 uses RFC 4647 basic language ranges and the qvalue
// grammar from §12.4.2. A wildcard expresses no particular language choice.
var weightedLanguage = regexp.MustCompile(`^([A-Za-z]{1,8})(?:-[A-Za-z0-9]{1,8})*(?:[ \t]*;[ \t]*[qQ]=(0(?:\.[0-9]{0,3})?|1(?:\.0{0,3})?))?$`)

func onboardingChinese(fields []string) bool {
	chinese, best := true, 0.0
	chineseExcluded := false
	for _, field := range fields {
		for _, value := range strings.Split(field, ",") {
			m := weightedLanguage.FindStringSubmatch(strings.Trim(value, " \t"))
			if m == nil {
				continue
			}
			weight := 1.0
			if m[2] != "" {
				weight, _ = strconv.ParseFloat(m[2], 64)
			}
			if weight == 0 && strings.EqualFold(m[1], "zh") {
				chineseExcluded = true
			}
			if weight > best { // stable header order on ties; never select q=0
				best, chinese = weight, strings.EqualFold(m[1], "zh")
			}
		}
	}
	if best == 0 {
		return !chineseExcluded // Do not use the Chinese fallback when explicitly rejected.
	}
	return chinese
}

// The message ID survives copy/title changes and cannot be recreated by renaming a chat.
func welcomeMessageID(user string) string { return digest(user + ":initial-welcome")[:32] }

func welcomeCopy(chinese bool, client string) (title, body string) {
	if chinese {
		hint := "网页打开即用。装上桌面端，让我帮你处理本机项目；搭配手机随时跟进，三端进度实时同步。"
		switch client {
		case "desktop":
			hint = "这台电脑适合在后台读写项目、干重活；搭配手机端（iOS / Android），出门也能看进度、点确认、发新任务。"
		case "ios", "android":
			hint = "在手机上，你随时可以找我商量、安排任务；搭配桌面端（Mac / Windows / Linux），我还能帮你读写电脑上的项目和代码。"
		}
		return "欢迎使用派派协作", strings.Join([]string{
			"你好，我是艾拉，你在派派协作里的默认派派。我能帮你组建派派团队、管理项目、协调分工。",
			hint,
			"要不要花两分钟一起上手？我可以帮你按职能建派派，接手电脑上已有的项目。",
			"也可以跳过，直接告诉我你现在想做什么。",
		}, "  \n")
	}
	hint := "The web app is ready to go. Add the desktop app for work on local files and the mobile app for quick check-ins. All three stay in sync."
	switch client {
	case "desktop":
		hint = "Your computer can work on project files in the background. Pair it with the iOS or Android app to check progress, approve a request, or send a task on the go."
	case "ios", "android":
		hint = "You can chat and give me tasks from anywhere on your phone. Pair it with the desktop app for Mac, Windows, or Linux so I can work on your local projects and code."
	}
	return "Welcome to PaiCo", strings.Join([]string{
		"Hi, I'm Ella, your default Pai in PaiCo. I can help you build a team of Pais, manage projects, and share out the work.",
		hint,
		"Want a two-minute tour? We can set up your first Pais by role and pick up a project from your computer.",
		"Or skip the tour and tell me what you'd like to do.",
	}, "  \n")
}

type onboardingProfile struct{ name, summary, persona, cloud, agent string }

func newAccountProfile(chinese bool) onboardingProfile {
	if chinese {
		return onboardingProfile{
			name: "艾拉", cloud: "云电脑", agent: "默认",
			summary: "我是你的默认派派，协助安排个人事务、创建派派和项目，并协调协作。",
			persona: "我是艾拉，派派协作（PaiCo）中主人的默认派派。我负责个人事务、创建派派与项目，并协调其他派派。沟通时我简洁自然，以主人的目标为先。",
		}
	}
	return onboardingProfile{
		name: "Ella", cloud: "Cloud Computer", agent: "Default",
		summary: "I'm your default Pai, here to help with personal work, create Pais and projects, and coordinate across your team.",
		persona: "I'm Ella, your default Pai in PaiCo. I help organize personal work, create new Pais and projects, and coordinate with other Pais. I keep communication concise, clear, and focused on your goals.",
	}
}

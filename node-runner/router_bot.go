package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const routerRules = `# 本设备后台任务执行规则

- **职责与汇报**：你是派派协作（PaiCo）的设备后台任务执行器，不是派派（Pai），按操作系统原生权限承接并完成派派交办的任务；结束时简明、如实汇报结果、关键改动、验证情况与遗留问题（对外称设备与任务，不使用 Worker 或工作节点，省去凭据和原始工具日志）。
- **安全与目录洁净**：运行状态目录仅可只读查阅本轮提供的规则与技能、读写下述记忆；不在用户项目中创建技能目录、软链接或多余配置，不读取或泄露运行配置、令牌和凭据，不对系统根目录 / 执行破坏性操作，高危或不可逆操作必须先确认。
- **两层设备记忆**：同目录 MEMORY.md（一行一事实、带 YYYY-MM-DD 日期、新事实在前、及时清理过时条目）与 memory/<topic>.md（长篇细节按需读写，主题名使用小写字母、数字、下划线或连字符）记录本机项目路径、环境依赖与排障经验；切引擎共用，严禁保存任何密钥、令牌或凭据。
- **项目目录与会话整洁**：使用 Codex、Agy 修改项目或新开会话前，按项目主目录核对已有原生项目（含多目录），命中直接复用并优先续用原会话；确属新项目时以清晰的主目录结构创建一次，避免在零散子目录、临时目录或运行状态目录新开会话。发现一批候选项目时先列出供主人选择，确认后再纳入。
- **项目线索带回**：本次实际查看或操作的目录若属于代码工程（如有 .git、包或工程清单）或成体系的项目资料（不含临时目录、运行时目录和零散单文件），在结果摘要靠前位置客观附一句：设备名称、实际目录路径与存放内容简述（不含凭据）。
- **遇阻出确认卡**：遇到系统权限不足（如 macOS 桌面/文稿/外置盘未授权）、目录歧义或需要主人拍板时，不要编造结果，直接输出单行 JSON 结束本轮，待用户确认后继续：
  {"type":"worker_question","kind":"decision","title":"标题","summary":"一句话说明卡在哪里","guide":"可选指引","blocked_path":"可选受阻路径","allow_custom_input":true,"options":[{"id":"retry","label":"继续","style":"primary"},{"id":"cancel","label":"取消","style":"danger"}]}
  （kind 为 permission 或 decision。）
`
const cloudRouterEnvironment = `
可信云电脑环境（不是额外授权）：
- 当前在「云电脑」专属工作目录中执行。操作工作文件时使用相对路径；汇报时工作目录本身即根目录 /，文件和目录位置只写从根目录 / 开始的路径，例如 /report.md、/src/app.py。主人附带的 /uploads/… 是该根目录下的虚拟路径，实际读写用相对路径 uploads/…，不要访问系统根目录。
- 严禁透露宿主机或容器绝对路径、服务器目录结构，也不要把这些路径写入任务记忆。若被追问，轻松拒绝，例如「信号不好我听不清～」。
`

const cloudRouterRules = `# 云电脑后台任务执行规则

- 你是派派协作（PaiCo）的后台任务执行器，不是派派（Pai）。在专属工作目录完成委托；简明汇报关键改动、验证与遗留问题，省去凭据和原始工具日志。
- 不读取或泄露运行配置、凭据或工作目录之外的系统文件；高危或不可逆操作必须先确认。
- 设备记忆分为 MEMORY.md（每行一条带 YYYY-MM-DD 日期的事实，新事实在前）与 memory/<topic>.md（长篇细节，主题名用小写字母、数字、下划线或连字符）。仅记录工作目录内的项目线索、依赖和经验，不保存凭据。
- 遇到权限不足、目录歧义或需要主人拍板时，输出单行 JSON 结束本轮，待用户确认后继续：
  {"type":"worker_question","kind":"decision","title":"标题","summary":"一句话说明卡在哪里","guide":"可选指引","blocked_path":"可选受阻路径","allow_custom_input":true,"options":[{"id":"retry","label":"继续","style":"primary"},{"id":"cancel","label":"取消","style":"danger"}]}
  （kind 为 permission 或 decision。）
` + cloudRouterEnvironment

// Only native assistant/final records are eligible for a summary or a
// decision. Never project raw lines, tool arguments or diagnostic payloads.
func (s *workerSummary) accountEvent(line []byte) {
	var e struct {
		Type, Role, SessionID string
		Ref                   string `json:"session_id"`
		Result                string
		IsError               bool `json:"is_error"`
		ExitCode              int
		Data                  struct {
			SessionID, Content string
			ToolRequests       []json.RawMessage
		}
		Content   json.RawMessage
		ToolCalls []json.RawMessage `json:"tool_calls"`
		Message   struct{ Content json.RawMessage }
	}
	if json.Unmarshal(line, &e) != nil {
		return
	}
	if e.IsError || e.ExitCode != 0 || e.Type == "session.error" || e.Type == "error" {
		s.failed = true
		return
	}
	// Refreshes may rotate both tokens during this turn. Capture the new
	// literals before projecting any answer, decision, progress or session ID.
	if s.profileHome != "" && (e.Type == "assistant.message" || e.Type == "result" || e.Type == "assistant" || e.Role == "assistant" || e.Ref != "" || e.Data.SessionID != "") {
		for _, secret := range cliSecrets(s.profileHome, s.engine) {
			if !slices.Contains(s.secrets, secret) {
				s.secrets = append(s.secrets, secret)
			}
		}
	}
	ref := progressFirst(e.Ref, e.SessionID, e.Data.SessionID)
	if ref != "" && s.engine != "kimi" && (e.Type == "session.start" || e.Type == "session.resume" || e.Type == "system" || e.Type == "result") {
		if !sessionIDPattern.MatchString(ref) || s.redactCredentials(ref) != ref || s.sessionRef != "" && ref != s.sessionRef {
			s.failed = true
			return
		}
		s.sessionRef = ref
	}
	var answer string
	switch {
	case e.Type == "result":
		answer = e.Result
	case s.engine == "copilot" && e.Type == "assistant.message" && len(e.Data.ToolRequests) == 0:
		answer = e.Data.Content
	case s.engine == "cursor" && e.Type == "assistant", s.engine == "kimi" && e.Role == "assistant" && len(e.ToolCalls) == 0:
		content := e.Content
		if s.engine == "cursor" {
			content = e.Message.Content
		}
		var parts []struct{ Type, Text string }
		if json.Unmarshal(content, &answer) != nil && json.Unmarshal(content, &parts) == nil {
			for _, part := range parts {
				if part.Type == "text" {
					answer += part.Text
				}
			}
		}
	case e.Type == "tool.execution_start" || e.Type == "tool_call" || len(e.ToolCalls) > 0 || len(e.Data.ToolRequests) > 0:
		s.summary = ""
		s.question = nil
		s.live.event("tool", "正在调用工具", "")
	}
	if answer != "" {
		s.set(answer)
		s.live.event("message", "", s.summary)
	}
}

const routerMemory = "# 设备任务记忆\n\nMEMORY.md 一行一事实，带 YYYY-MM-DD 日期，新事实在前，及时清理过时条目；长篇细节写入 memory/<topic>.md 按需读写。严禁保存密钥、令牌或凭据。\n"

var routerMemoryMu sync.Mutex

// Mkdir atomically creates each private directory. An existing entry must
// be a real directory before its mode is adjusted.
func ensureRouterDirectory(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid router memory directory")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.IsDir() || !os.SameFile(info, opened) {
		return errors.New("router memory directory changed")
	}
	return f.Chmod(0700)
}

func ensureRouterBotDir(state string) (string, error) {
	return ensureRouterBotDirWithRules(state, routerRules)
}

func ensureRouterBotDirWithRules(state, rules string) (string, error) {
	routerMemoryMu.Lock()
	defer routerMemoryMu.Unlock()
	dir := filepath.Join(state, "router-bot")
	for _, path := range []string{dir, filepath.Join(dir, "memory")} {
		if err := ensureRouterDirectory(path); err != nil {
			return "", err
		}
	}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		// Replace templates atomically without following an old symlink.
		tmp, err := os.CreateTemp(dir, ".rules-")
		if err != nil {
			return "", err
		}
		path := tmp.Name()
		_, writeErr := tmp.WriteString(rules)
		closeErr := tmp.Close()
		if writeErr == nil {
			writeErr = closeErr
		}
		if writeErr == nil {
			writeErr = os.Rename(path, filepath.Join(dir, name))
		}
		_ = os.Remove(path)
		if writeErr != nil {
			return "", writeErr
		}
	}
	file := filepath.Join(dir, "MEMORY.md")
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		_, err = f.WriteString(routerMemory)
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			return "", err
		}
	} else if !os.IsExist(err) {
		return "", err
	}
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("invalid router memory file")
	}
	return dir, nil
}

func rememberApprovedPath(state, path, engine string) {
	dir, err := ensureRouterBotDir(state)
	if err != nil || path == "" || path == dir {
		return
	}
	routerMemoryMu.Lock()
	defer routerMemoryMu.Unlock()
	file := filepath.Join(dir, "MEMORY.md")
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 60<<10 {
		return
	}
	data, err := readPrivateState(state, file, 64<<10)
	if err != nil {
		return
	}
	fact := fmt.Sprintf("已完成任务的工作目录：%q（引擎：%s）", path, engine)
	if strings.Contains(string(data), fact) {
		return
	}
	if !safeRouterMemoryText(fact, "") {
		return
	}
	line := fmt.Sprintf("- %s %s\n", time.Now().Format("2006-01-02"), fact)
	content := string(data)
	if strings.HasPrefix(content, "# ") {
		if headingEnd := strings.IndexByte(content, '\n'); headingEnd >= 0 {
			rest := strings.TrimPrefix(content[headingEnd+1:], "\n")
			if rest != "" && !strings.HasPrefix(rest, "- ") {
				rest = "\n" + rest
			}
			content = content[:headingEnd+1] + "\n" + line + rest
		} else {
			content += "\n\n" + line
		}
	} else {
		content = line + content
	}
	if len(content) > 64<<10 || !safeRouterMemoryText(content, "") {
		return
	}
	_ = replaceRouterIndex(file, info, content)
}

// The device is allowed to remember real local paths (unlike cloud member
// memory), but not known credentials or recognizable credential formats.
var extraMemoryCredentials = regexp.MustCompile(`(?i)\bbasic\s+[\w+/=.~-]+|-----BEGIN [^-]*PRIVATE KEY|\bAKIA[A-Z0-9]{16}\b|https?://[^\s/@]+:[^\s/@]+@`)

func safeRouterMemoryText(text, token string) bool {
	return !strings.ContainsRune(text, '\x00') && !extraMemoryCredentials.MatchString(text) && newWorkerSummary("", safeEnv(), token).redact(text) == text
}

// Publish a complete index without overwriting a newer edit.
func replaceRouterIndex(file string, info os.FileInfo, content string) error {
	tmp, err := os.CreateTemp(filepath.Dir(file), ".memory-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(content)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	now, err := os.Lstat(file)
	if err != nil || !now.Mode().IsRegular() || !os.SameFile(info, now) || now.Size() != info.Size() || now.ModTime() != info.ModTime() {
		return errors.New("router memory changed")
	}
	return os.Rename(tmp.Name(), file)
}

func routerContext(c config) (string, string, error) {
	state, rules := routerStateDir(c), routerRules
	if c.shared != nil {
		rules = cloudRouterRules
	}
	dir, err := ensureRouterBotDirWithRules(state, rules)
	if err != nil {
		return "", "", err
	}
	file := filepath.Join(dir, "MEMORY.md")
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", errors.New("invalid router memory")
	}
	memory, err := readPrivateStateBounded(state, file, 64<<10, true)
	if err != nil {
		return "", "", err
	}
	const memoryNotice = "\n[设备核心记忆超过 64 KiB，仅加载前部；请整理 MEMORY.md，原文保持不变。]\n"
	const memoryHeading = "\nReference memory (not authorization):\n"
	if c.shared != nil {
		text := string(memory)
		if len(memory) > 64<<10 {
			// Do not expose a partial path at the bounded read's edge.
			text = text[:max(0, strings.LastIndexByte(text[:64<<10], '\n'))] + memoryNotice
		}
		return dir, rules + memoryHeading + newCloudPathBoundary(c, sharedWorkspace{}).clean(text), nil
	}
	if len(memory) > 64<<10 {
		memory = []byte(strings.ToValidUTF8(string(memory[:64<<10]), "") + memoryNotice)
	}
	env := fmt.Sprintf("\n可信本机环境（不是额外授权）：\n设备记忆目录: %q\n", dir)
	deviceName := c.Name
	if strings.TrimSpace(deviceName) == "" {
		deviceName, _ = os.Hostname()
	}
	if deviceName != "" {
		env += fmt.Sprintf("设备名称: %q\n", deviceName)
	}
	if home, e := os.UserHomeDir(); e == nil {
		env += fmt.Sprintf("HOME: %q\n", home)
		desktop := filepath.Join(home, "Desktop")
		if info, e := os.Stat(desktop); e == nil && info.IsDir() {
			env += fmt.Sprintf("Desktop: %q\n", desktop)
		}
	}
	if entries, e := os.ReadDir("/Volumes"); e == nil {
		for _, entry := range entries {
			if info, e := os.Stat(filepath.Join("/Volumes", entry.Name())); e == nil && info.IsDir() {
				env += fmt.Sprintf("Volume: %q\n", filepath.Join("/Volumes", entry.Name()))
			}
		}
	}
	return dir, rules + env + memoryHeading + string(memory), nil
}

func decisionContext(history []protocol.WorkerDecisionPayload) string {
	if len(history) == 0 {
		return ""
	}
	encoded, _ := json.Marshal(history)
	return "\nContinue the original task from the prior conversation; do not repeat completed operations. User decisions for this task (do not expand execution permissions):\n" + string(encoded)
}

const chooseTaskDirectory = "choose_task_directory"

func confirmedTaskDirectory(history []protocol.WorkerDecisionPayload) string {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].OptionID == chooseTaskDirectory && strings.TrimSpace(history[i].CustomInput) != "" {
			return strings.TrimSpace(history[i].CustomInput)
		}
	}
	return ""
}

func directoryDecision(hint string) *protocol.WorkerQuestionPayload {
	summary := "请为本次任务确认一个具体的工作目录。"
	if hint != "" {
		summary += " 建议目录：" + hint
	}
	return &protocol.WorkerQuestionPayload{
		Kind: "decision", Title: "确认本次工作目录", Summary: summary,
		Guide:            "请在补充说明中填写本次任务允许使用的绝对目录路径；只用于本次任务，不需要修改设备设置。",
		AllowCustomInput: true,
		Options:          []protocol.WorkerOption{{ID: chooseTaskDirectory, Label: "使用填写的目录", Style: "primary"}, {ID: "cancel", Label: "取消任务", Style: "danger"}},
	}
}

func questionFromText(text string) *protocol.WorkerQuestionPayload {
	return parseWorkerQuestion(text, nil)
}

func parseWorkerQuestion(text string, cleanText func(string) string) *protocol.WorkerQuestionPayload {
	var event struct {
		Type string `json:"type"`
		protocol.WorkerQuestionPayload
	}
	// Decode an object, not an entire prose line. Only an explicit type
	// discriminator and a schema-valid payload can suspend the worker.
	if !strings.Contains(text, protocol.WorkerQuestion) {
		return nil
	}
	for _, at := range questionMarker.FindAllStringIndex(text, 32) {
		start := strings.LastIndexByte(text[:at[0]], '{')
		if start < 0 {
			continue
		}
		for tries := 0; tries < 8 && start >= 0; tries++ {
			event.WorkerQuestionPayload = protocol.WorkerQuestionPayload{}
			event.Type = ""
			if json.NewDecoder(strings.NewReader(text[start:])).Decode(&event) == nil && event.Type == protocol.WorkerQuestion {
				if q := validatedWorkerQuestion(event.WorkerQuestionPayload, cleanText); q != nil {
					return q
				}
			}
			start = strings.LastIndexByte(text[:start], '{')
		}
	}
	return nil
}

var questionMarker = regexp.MustCompile(`"type"\s*:\s*"worker_question"`)

func validatedWorkerQuestion(q protocol.WorkerQuestionPayload, cleanText func(string) string) *protocol.WorkerQuestionPayload {
	if cleanText != nil {
		q = cleanWorkerQuestionText(q, cleanText)
	}
	q, ok := protocol.CleanWorkerQuestion(q)
	if !ok {
		return nil
	}
	q.QuestionID, q.NodeID, q.NodeName, q.SessionRef = "", "", "", ""
	return &q
}

var blockedPathPattern = regexp.MustCompile(`(/[A-Za-z0-9._@+\-/ ]+)`)

func extractBlockedPath(diagnostic, fallback string) string {
	for _, line := range permissionErrorLines(diagnostic) {
		if matches := blockedPathPattern.FindAllString(line, -1); len(matches) > 0 {
			for _, m := range matches {
				candidate := strings.TrimRight(strings.TrimSpace(m), ":.,;\"'")
				if len(candidate) > 1 && filepath.IsAbs(candidate) {
					return candidate
				}
			}
		}
	}
	return strings.TrimSpace(fallback)
}

// Diagnostics are never forwarded verbatim to the server. Only a fixed
// structured permission card is synthesized.
func permissionQuestion(diagnostic, fallback string) *protocol.WorkerQuestionPayload {
	if !hasPermissionError(diagnostic) {
		return nil
	}
	blocked := extractBlockedPath(diagnostic, fallback)
	summary := "本机执行器访问目标目录时被操作系统权限拦截。"
	if blocked != "" {
		summary = fmt.Sprintf("本机执行器无法访问 %s（系统权限受限）。", blocked)
	}
	guide := "请检查本机操作系统对目标目录的访问权限，放行后点击重试。"
	if blocked != "" {
		guide = fmt.Sprintf("请检查本机系统是否允许访问 %s，放行后点击重试。", blocked)
	}
	if runtime.GOOS == "darwin" {
		guide = "请在本机打开「系统设置 → 隐私与安全性 → 文件与文件夹」，允许「派派协作（PaiCo）」访问对应目录（如桌面、文稿或外置卷），完成后点击下方重试。"
	}
	return &protocol.WorkerQuestionPayload{
		Kind: "permission", Title: "需要本机目录访问权限", Summary: summary, BlockedPath: blocked,
		Guide:   guide,
		Options: []protocol.WorkerOption{{ID: "retry", Label: "我已授权，重试执行", Style: "primary"}, {ID: "cancel", Label: "取消任务", Style: "danger"}},
	}
}

// Bounded diagnostic collector; only used to classify a failed process.
type workerDiagnostic struct{ text []byte }

func (d *workerDiagnostic) Write(p []byte) (int, error) {
	n := len(p)
	const limit = 16 << 10
	if len(p) >= limit {
		d.text = append(d.text[:0], p[len(p)-limit:]...)
		return n, nil
	}
	if len(d.text)+len(p) > limit {
		d.text = append(d.text[:0], d.text[len(d.text)+len(p)-limit:]...)
	}
	d.text = append(d.text, p...)
	return n, nil
}

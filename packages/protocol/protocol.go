// Package protocol defines the shared device transport. A job references immutable
// skill snapshots; the node verifies content hashes before using them.
package protocol

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const GrantRequired = "GRANT_REQUIRED: 请在这台电脑上选择工作文件夹后重试"

// NodeMetrics includes physical disks or a tenant quota, never both.
type NodeMetrics struct {
	UserHome string        `json:"user_home,omitempty"`
	Disks    []Disk        `json:"disks,omitempty"`
	Storage  *StorageUsage `json:"storage,omitempty"`

	WorkingFolders   []string   `json:"working_folders,omitempty"`
	CPUPercent       *float64   `json:"cpu_percent,omitempty"`
	GPUPercent       *float64   `json:"gpu_percent,omitempty"`
	GPUName          string     `json:"gpu_name,omitempty"`
	GPUMemoryUsedMB  *uint64    `json:"gpu_memory_used_mb,omitempty"`
	GPUMemoryTotalMB *uint64    `json:"gpu_memory_total_mb,omitempty"`
	DiskUsedBytes    *uint64    `json:"disk_used_bytes,omitempty"`
	DiskTotalBytes   *uint64    `json:"disk_total_bytes,omitempty"`
	MemoryUsedBytes  *uint64    `json:"memory_used_bytes,omitempty"`
	MemoryTotalBytes *uint64    `json:"memory_total_bytes,omitempty"`
	Scope            string     `json:"scope,omitempty"`
	SampledAt        *time.Time `json:"sampled_at,omitempty"`
}

type QuotaWindow struct {
	Name        string     `json:"name"`
	Group       string     `json:"group,omitempty"`
	UsedPercent *float64   `json:"used_percent"`
	ResetsAt    *time.Time `json:"resets_at,omitempty"`
}

type AgentQuota struct {
	Scope     string        `json:"scope,omitempty"`
	Label     string        `json:"label,omitempty"`
	Windows   []QuotaWindow `json:"windows,omitempty"`
	Summary   string        `json:"summary,omitempty"`
	UpdatedAt *time.Time    `json:"updated_at,omitempty"`
}

// Codex reset credits are opaque, account-local identifiers. No account
// credentials or app-server diagnostics are carried over the node transport.
const (
	CodexResetCreditsRead    = "codex_reset_credits_read"
	CodexResetCreditsConsume = "codex_reset_credits_consume"
	CodexResetCreditsResult  = "codex_reset_credits_result"
)

// A probe request carries only RequestID. The result echoes that ID and
// carries DetectedEngines and AgentProbes (or Error on failure).
const (
	ManageCLI             = "manage_cli"
	ManageCLIResult       = "manage_cli_result"
	ProbeAgentsRequest    = "probe_agents_request"
	ProbeAgentsResult     = "probe_agents_result"
	AgentProbeBusy        = "AGENT_PROBE_BUSY"
	AgentProbeTimeout     = "AGENT_PROBE_TIMEOUT"
	AgentProbeUnavailable = "AGENT_PROBE_UNAVAILABLE"
)

type CodexResetCredit struct {
	ID          string  `json:"id"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Status      string  `json:"status"`
	ResetType   string  `json:"reset_type"`
	GrantedAt   int64   `json:"granted_at"`
	ExpiresAt   *int64  `json:"expires_at"`
}

type CodexResetCredits struct {
	AvailableCount int                `json:"available_count"`
	Credits        []CodexResetCredit `json:"credits"`
}

type CodexResetCreditRequest struct {
	CreditID       *string `json:"credit_id"`
	IdempotencyKey string  `json:"idempotency_key"`
}

type CodexResetCreditResult struct {
	*CodexResetCredits
	Outcome string      `json:"outcome,omitempty"`
	Quota   *AgentQuota `json:"quota,omitempty"`
}

// DeviceCapabilities are advertised by the physical device itself.
type DeviceCapabilities struct {
	DeviceType            string          `json:"device_type"`
	SupportsAgents        bool            `json:"supports_agents"`
	SupportsFileTransfer  bool            `json:"supports_file_transfer"`
	SupportsTerminal      bool            `json:"supports_terminal"`
	SupportsRemoteDesktop bool            `json:"supports_remote_desktop"`
	MCPCapabilities       json.RawMessage `json:"mcp_capabilities"`
}

// ICEServer is scoped to an active transfer, not durable device configuration.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

type Transfer struct {
	ChatSessionID    string      `json:"chat_session_id,omitempty"`
	ICEServers       []ICEServer `json:"ice_servers,omitzero"`
	BytesTransferred *int64      `json:"bytes_transferred,omitempty"`
	SourceNodeID     string      `json:"source_node_id,omitempty"`
	SourceName       string      `json:"source_name,omitempty"`
	TargetNodeID     string      `json:"target_node_id,omitempty"`
	ID               string      `json:"id"`
	FileName         string      `json:"file_name"`
	FileSize         int64       `json:"file_size"`
	SHA256           string      `json:"sha256"`
	Status           string      `json:"status,omitempty"`
	SavedPath        string      `json:"saved_path,omitempty"`
}

// Signal contains only WebRTC handshake data; file bytes travel on the peer data channel.
type Signal struct {
	Type      string          `json:"type"`
	SDP       string          `json:"sdp,omitempty"`
	Candidate json.RawMessage `json:"candidate,omitempty"`
}

const (
	TransferFailure           = "点对点连接失败，请检查双方网络后重试。"
	TransferPermissionFailure = "目标设备没有写入接收目录的权限，请检查系统文件夹权限或在设置中更改接收目录"
	TransferStorageFull       = "目标设备磁盘空间不足，请释放空间后重试"
	TransferFilesystemFailure = "目标设备接收目录不可写或文件系统异常，请检查接收目录和磁盘"
	TransferChecksumFailure   = "文件大小或 SHA-256 校验失败"
	TransferDataFailure       = "文件数据不完整或格式异常，请重新发送"
	TransferFilenameFailure   = "无法为接收文件选取可用文件名，请清理接收目录后重试"
	TransferBusy              = "节点正在处理其他文件"
)

var DefaultSTUN = []string{"stun:stun.miwifi.com:3478", "stun:stun.cloudflare.com:3478"}

type Skill struct {
	ID          string           `json:"skill_id"`
	Version     int              `json:"version"`
	Hash        string           `json:"content_hash"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	References  []SkillReference `json:"references,omitempty"`
}

type SkillReference struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Hash string `json:"content_hash"`
}

// ValidSkillReferencePath accepts only portable relative package paths.
// In particular a reference cannot replace the skill body or metadata.
func ValidSkillReferencePath(p string) bool {
	if !fs.ValidPath(p) || p == "." || len(p) > 512 || strings.ContainsAny(p, "\\:\x00\r\n") || strings.EqualFold(p, "SKILL.md") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") || len(part) > 255 || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.ContainsAny(part, `<>"|?*`) {
			return false
		}
		// Windows devices remain reserved even with an extension.
		base := strings.ToUpper(strings.SplitN(part, ".", 2)[0])
		switch base {
		case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return false
		}
	}
	return true
}

type WorkerOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Style       string `json:"style,omitempty"`
	Description string `json:"description,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// A milestone is reference data. WorkerID and ConnectionID belong to the
// authenticated envelope, not to the assistant's structured message.
type WorkerMilestonePayload struct {
	Seq     int64  `json:"seq,omitempty"`
	Key     string `json:"milestone_key"`
	Version int32  `json:"version"`
	Digest  string `json:"digest"`
	Summary string `json:"summary"`
}

var milestoneKey = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
var milestoneDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (p WorkerMilestonePayload) Valid() bool {
	return p.Version > 0 && milestoneKey.MatchString(p.Key) && milestoneDigest.MatchString(p.Digest) &&
		strings.TrimSpace(p.Summary) != "" && !strings.ContainsRune(p.Summary, 0) && utf8.RuneCountInString(p.Summary) <= 240
}

type WorkerQuestionPayload struct {
	SessionRef       string         `json:"session_ref,omitempty"`
	QuestionID       string         `json:"question_id,omitempty"`
	Kind             string         `json:"kind"`
	NodeID           string         `json:"node_id,omitempty"`
	NodeName         string         `json:"node_name,omitempty"`
	Title            string         `json:"title"`
	Summary          string         `json:"summary"`
	Guide            string         `json:"guide,omitempty"`
	BlockedPath      string         `json:"blocked_path,omitempty"`
	Options          []WorkerOption `json:"options"`
	AllowCustomInput bool           `json:"allow_custom_input,omitempty"`
}
type WorkerDecisionPayload struct {
	Guidance        string `json:"guidance,omitempty"`
	QuestionTitle   string `json:"question_title,omitempty"`
	QuestionSummary string `json:"question_summary,omitempty"`
	QuestionID      string `json:"question_id"`
	OptionID        string `json:"option_id"`
	OptionLabel     string `json:"option_label,omitempty"`
	CustomInput     string `json:"custom_input,omitempty"`
}

// ProviderPool names only the credential source, never the job owner.
const ProviderPool = "00000000000000000000000000000000"

const (
	ReviewOnly    = "review_only"
	ReviewRequest = "workspace_review"
	ReviewResult  = "workspace_review_result"
)

// Only owner inspection includes a redacted text preview.
type WorkspaceReview struct {
	Diff      string            `json:"diff,omitempty"`
	ID        string            `json:"id"`
	Version   string            `json:"version"`
	Epoch     int64             `json:"epoch"`
	Baseline  string            `json:"baseline"`
	ExpiresAt int64             `json:"expires_at"`
	Changes   []WorkspaceChange `json:"changes"`
}
type WorkspaceChange struct {
	Path   string          `json:"path"`
	Before *WorkspaceEntry `json:"before,omitempty"`
	After  *WorkspaceEntry `json:"after,omitempty"`
}
type WorkspaceEntry struct {
	Mode   uint32 `json:"mode"`
	SHA256 string `json:"sha256,omitempty"`
}

type Job struct {
	DeliveryMode  string                  `json:"delivery_mode,omitempty"`
	TaskEpoch     int64                   `json:"task_epoch,omitempty"`
	SecretRefs    []string                `json:"secret_refs,omitempty"`
	AuthKind      string                  `json:"auth_kind,omitempty"`
	TaskID        string                  `json:"task_id,omitempty"`
	SessionRef    string                  `json:"session_ref,omitempty"`
	ID            string                  `json:"worker_id"`
	UserID        string                  `json:"user_id"`
	BotID         string                  `json:"bot_id"`
	NodeID        string                  `json:"node_id"`
	Engine        string                  `json:"engine"`
	Path          string                  `json:"local_path"`
	Task          string                  `json:"task"`
	Provider      string                  `json:"provider,omitempty"`
	Speed         string                  `json:"speed,omitempty"`
	Model         string                  `json:"model,omitempty"`
	Thinking      string                  `json:"thinking,omitempty"`
	Skills        []Skill                 `json:"skills"`
	ResumeHistory []WorkerDecisionPayload `json:"resume_history,omitempty"`
}

const (
	WorkerRunning         = "worker_running"
	WorkerMilestone       = "worker_milestone"
	WorkerQuestion        = "worker_question"
	WorkerResume          = "worker_resume"
	WorkerCancel          = "worker_cancel"
	WorkerCommandAck      = "worker_command_ack"
	WorkerReconcile       = "worker_reconcile"
	WorkerReconcileResult = "worker_reconcile_result"
	WorkerResult          = "worker_result"
	WorkerProgressRead    = "worker_progress_read"
	WorkerProgressResult  = "worker_progress_result"
	WorkerReportChunk     = "worker_report_chunk"
	MaxReportChunkBytes   = 32 << 10 // transport frame, not a report limit
	MaxWorkerSummaryChars = 1600
	MaxWorkerSummaryBytes = MaxWorkerSummaryChars * utf8.UTFMax
)

// WorkerLiveProgress is an ephemeral, read-only observation of a worker on
// its assigned node. It is not a lifecycle update or a terminal result.
const (
	MaxWorkerLiveProgressBytes = 4 << 10
	MaxWorkerProgressTailBytes = 2 << 10
	MaxWorkerProgressEvents    = 12
)

type WorkerProgressEvent struct {
	At      time.Time `json:"at"`
	Type    string    `json:"type"`
	Summary string    `json:"summary"`
}

type WorkerLiveProgress struct {
	WorkerID        string                `json:"worker_id"`
	Phase           string                `json:"phase"`
	QueuePosition   int                   `json:"queue_position,omitempty"`
	Engine          string                `json:"engine,omitempty"`
	StartedAt       *time.Time            `json:"started_at,omitempty"`
	ElapsedSeconds  int64                 `json:"elapsed_seconds"`
	LastActivityAt  *time.Time            `json:"last_activity_at,omitempty"`
	IdleSeconds     int64                 `json:"idle_seconds"`
	CurrentActivity string                `json:"current_activity,omitempty"`
	RecentEvents    []WorkerProgressEvent `json:"recent_events"`
	OutputTail      string                `json:"output_tail,omitempty"`
}

func ValidWorkerProgressPhase(phase string) bool {
	switch phase {
	case "queued", "skills", "launch", "running", "waiting_user", "finishing", "not_found":
		return true
	}
	return false
}

// BoundProgressText keeps the first or last complete UTF-8 runes within
// the byte budget. It also drops NUL and normalizes invalid input.
func BoundProgressText(s string, limit int, tail bool) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", ""))
	if limit <= 0 {
		return ""
	}
	if len(s) <= limit {
		return s
	}
	if tail {
		start := len(s) - limit
		for start < len(s) && !utf8.RuneStart(s[start]) {
			start++
		}
		return strings.Clone(s[start:])
	}
	end := limit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return strings.Clone(s[:end])
}

// BoundWorkerLiveProgress budgets the serialized JSON too: escaping controls
// and HTML characters can otherwise make a byte-limited text much larger.
func BoundWorkerLiveProgress(p WorkerLiveProgress) WorkerLiveProgress {
	p.WorkerID = BoundProgressText(p.WorkerID, 64, false)
	p.Engine = BoundProgressText(p.Engine, 32, false)
	p.CurrentActivity = BoundProgressText(p.CurrentActivity, 320, false)
	p.OutputTail = BoundProgressText(p.OutputTail, MaxWorkerProgressTailBytes, true)
	events := p.RecentEvents
	if len(events) > MaxWorkerProgressEvents {
		events = events[len(events)-MaxWorkerProgressEvents:]
	}
	p.RecentEvents = make([]WorkerProgressEvent, len(events))
	for i, event := range events {
		event.Type = BoundProgressText(event.Type, 16, false)
		event.Summary = BoundProgressText(event.Summary, 160, false)
		p.RecentEvents[i] = event
	}
	for {
		b, err := json.Marshal(p)
		// Leave room for the RPC envelope, too.
		if err == nil && len(b) <= MaxWorkerLiveProgressBytes-256 {
			return p
		}
		if len(p.RecentEvents) > 1 {
			p.RecentEvents = p.RecentEvents[1:]
			continue
		}
		if len(p.OutputTail) > 0 {
			p.OutputTail = BoundProgressText(p.OutputTail, len(p.OutputTail)/2, true)
			continue
		}
		if len(p.CurrentActivity) > 0 {
			p.CurrentActivity = BoundProgressText(p.CurrentActivity, len(p.CurrentActivity)/2, false)
			continue
		}
		// Invalid timestamps from an untrusted peer must not escape.
		return WorkerLiveProgress{WorkerID: p.WorkerID, Phase: "not_found", RecentEvents: []WorkerProgressEvent{}}
	}
}

type WorkerReconcileItem struct {
	WorkerID   string `json:"worker_id"`
	CommandID  string `json:"command_id,omitempty"`
	DecisionID string `json:"decision_id,omitempty"`
	Status     string `json:"status,omitempty"`
}

// BoundWorkerSummary keeps terminal summaries small, valid UTF-8 and PostgreSQL-safe.
func BoundWorkerSummary(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", ""))
	if utf8.RuneCountInString(s) <= MaxWorkerSummaryChars {
		return s
	}
	i := 0
	// Return a rune-aligned prefix including space for the ellipsis.
	for range MaxWorkerSummaryChars - 1 {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s[:i] + "…"
}

// ModelOption is safe to project to an owner without runtime or credential details.
type ModelOption struct {
	ContextWindow  int      `json:"context_window,omitempty"`
	CustomProvider bool     `json:"custom_provider,omitempty"`
	Thinking       string   `json:"thinking,omitempty"`
	Speed          string   `json:"speed,omitempty"`
	Engine         string   `json:"engine,omitempty"`
	Provider       string   `json:"provider"`
	ProviderLabel  string   `json:"provider_label"`
	Model          string   `json:"model"`
	ModelLabel     string   `json:"model_label"`
	ThinkingLevels []string `json:"thinking_levels"`
	SpeedLevels    []string `json:"speed_levels"`
	SupportsChat   bool     `json:"supports_chat"`
	SupportsWorker bool     `json:"supports_worker"`
}

type AgentModelCapability struct {
	ModelOption
	// Legacy selectors use the CLI-qualified id.
	ID                      string   `json:"id"`
	Name                    string   `json:"name"`
	IsDefault               bool     `json:"is_default,omitempty"`
	SupportedThinkingLevels []string `json:"supported_thinking_levels,omitempty"`
	DefaultThinking         string   `json:"default_thinking,omitempty"`
}

var agentModelID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:/+@-]{0,199}$`)

// Model identifiers are metadata and CLI arguments, never filesystem paths.
func ValidAgentModelID(id string) bool {
	return agentModelID.MatchString(id) && !strings.Contains(id, "..") && !strings.Contains(id, "://") && !(len(id) > 2 && id[1:3] == ":/")
}

// ExternalEngines returns the stable discovery and recommendation order.
func ExternalEngines() []string {
	return []string{"codex", "claude", "agy", "zcode", "gemini", "copilot", "cursor", "kimi", "pi-agent", "opencode", "qwen"}
}

// Bound each engine's contribution to the node WebSocket snapshot.
const MaxAgentModelCapabilities = 512

func AgentThinkingLevels(engine string) []string {
	switch engine {
	case "codex":
		return []string{"off", "minimal", "low", "medium", "high", "xhigh"}
	case "gemini":
		return []string{"low", "medium", "high"}
	case "pi-agent", "opencode":
		return []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
	case "copilot", "cursor", "kimi", "qwen":
		// Native model defaults; no portable effort flag across account models.
		return []string{}
	case "claude", "zcode":
		return []string{"off", "low", "medium", "high", "max"}
	case "agy":
		return []string{"low", "medium", "high", "xhigh", "max"}
	default:
		return nil
	}
}

func ManagedCLI(name string) bool {
	switch name {
	case "codex", "claude", "gemini", "agy", "pi-agent", "opencode", "qwen", "kimi":
		return true
	}
	return false
}

func CLIAction(action string) bool {
	switch action {
	case "install", "update", "cancel", "uninstall", "logout":
		return true
	}
	return false
}

// Never send arbitrary CLI output, paths or OS errors as diagnostics.
func CLISelfTestFailure(code string) bool {
	switch code {
	case "self_test", "self_test_launch", "self_test_denied", "self_test_missing", "self_test_exit",
		"self_test_timeout", "self_test_output", "self_test_mismatch":
		return true
	}
	return false
}

type CLIProgress struct {
	Action string `json:"action"`
	Bytes  int64  `json:"bytes,omitempty"`
	Total  int64  `json:"total,omitempty"`
	Error  string `json:"error,omitempty"`
}

// AgentProbeStatus describes local installation and login/model readiness
// without transmitting executable paths, arguments or credentials.
type AgentProbeStatus struct {
	SupportsChat        bool                   `json:"supports_chat,omitempty"`
	Managed             bool                   `json:"managed,omitempty"`
	LatestVersion       string                 `json:"latest_version,omitempty"`
	Progress            *CLIProgress           `json:"progress,omitempty"`
	InteractiveApproval bool                   `json:"interactive_approval"`
	Engine              string                 `json:"engine"`
	Found               bool                   `json:"found"`
	Runnable            bool                   `json:"runnable"`
	Reason              string                 `json:"reason,omitempty"`
	Available           bool                   `json:"available"`
	Status              string                 `json:"status,omitempty"`
	Version             string                 `json:"version,omitempty"`
	Models              []AgentModelCapability `json:"models,omitempty"`
	DefaultModel        string                 `json:"default_model,omitempty"`
	DefaultThinking     string                 `json:"default_thinking,omitempty"`
}

const NodeProtocol = 1

type NodeVersion struct {
	ClientVersion   string `json:"client_version,omitempty"`
	BuildNumber     int    `json:"build_number,omitempty"`
	ProtocolVersion int    `json:"protocol_version,omitempty"`
	SelfUpdate      bool   `json:"self_update,omitempty"`
}

// WorkerUsage is one complete snapshot for a launch, not a delta.
type WorkerUsage struct {
	ResumeIndex int    `json:"resume_index"`
	Cached      int64  `json:"cached_input_tokens,omitempty"`
	Model       string `json:"model,omitempty"`
	Input       int64  `json:"input_tokens"`
	Output      int64  `json:"output_tokens"`
	Seq         int64  `json:"seq"`
	Final       bool   `json:"final"`
}

type Message struct {
	RunnerBusy bool `json:"runner_busy,omitempty"`
	NodeVersion
	ReviewSupported             bool                `json:"review_supported,omitempty"`
	HostProtocol                int                 `json:"host_protocol,omitempty"`
	ResolveModels               bool                `json:"resolve_models,omitempty"`
	ManagedModels               bool                `json:"managed_models,omitempty"`
	BotID                       string              `json:"bot_id,omitempty"`
	HostEpoch                   int64               `json:"host_epoch,omitempty"`
	TurnID                      string              `json:"turn_id,omitempty"`
	Payload                     json.RawMessage     `json:"payload,omitempty"`
	ChatUploads                 bool                `json:"chat_uploads,omitempty"`
	MessageResources            bool                `json:"message_resources,omitempty"`
	Resource                    *ResourceRPC        `json:"resource,omitempty"`
	DeviceSecretKey             []byte              `json:"device_secret_key,omitempty"`
	SecretRequest               *SecretRequest      `json:"secret_request,omitempty"`
	Secrets                     []SecretMeta        `json:"secrets,omitempty"`
	PiWorkerSupported           bool                `json:"pi_worker_supported,omitempty"`
	UserCLISupported            bool                `json:"user_cli_supported,omitempty"`
	WorkerSteerSupported        bool                `json:"worker_steer_supported,omitempty"`
	WorkerLiveProgressSupported bool                `json:"worker_live_progress_supported,omitempty"`
	ManagedCLISupported         bool                `json:"managed_cli_supported,omitempty"`
	FolderGrantSupported        bool                `json:"folder_grant_supported,omitempty"`
	RegisterModels              bool                `json:"register_models,omitempty"`
	ProbeAgentsSupported        bool                `json:"probe_agents_supported,omitempty"`
	LiveProgress                *WorkerLiveProgress `json:"live_progress,omitempty"`
	SupportsWorkerUsage         bool                `json:"supports_worker_usage,omitempty"`
	Usage                       *WorkerUsage        `json:"usage,omitempty"`
	WorkerMilestoneSupported    bool                `json:"worker_milestone_supported,omitempty"`
	WorkerProgress              bool                `json:"worker_progress,omitempty"`
	RemoveWorkspace             bool                `json:"remove_workspace,omitempty"`
	Path                        string              `json:"path,omitempty"`
	CommandID                   string              `json:"command_id,omitempty"`
	DecisionID                  string              `json:"decision_id,omitempty"`
	SessionRef                  string              `json:"session_ref,omitempty"`
	ConnectionID                string              `json:"connection_id,omitempty"`
	Type                        string              `json:"type"`
	UserID                      string              `json:"user_id,omitempty"`
	NodeID                      string              `json:"node_id,omitempty"`
	Name                        string              `json:"name,omitempty"`
	OSVersion                   string              `json:"os_version,omitempty"`
	Engines                     []string            `json:"engines,omitzero"`
	AllowedRepos                *[]string           `json:"allowed_repos,omitempty"`
	// Distinct from configured, enabled execution adapters.
	DetectedEngines *[]string              `json:"detected_engines,omitempty"`
	Tools           []DeviceTool           `json:"tools,omitempty"`
	Tool            string                 `json:"tool,omitempty"`
	ToolLogin       *DeviceToolLogin       `json:"tool_login,omitempty"`
	AgentProbes     *[]AgentProbeStatus    `json:"agent_probes,omitempty"`
	Question        *WorkerQuestionPayload `json:"question,omitempty"`
	Decision        *WorkerDecisionPayload `json:"decision,omitempty"`
	WorkerID        string                 `json:"worker_id,omitempty"`
	Status          string                 `json:"status,omitempty"`
	// Log carries only the terminal result summary; ignored on other frames.
	Log               string         `json:"log,omitempty"`
	Failure           *WorkerFailure `json:"failure,omitempty"`
	ReportChunk       string         `json:"report_chunk,omitempty"`
	ReportOffset      int64          `json:"report_offset,omitempty"`
	ReportBytes       int64          `json:"report_bytes,omitempty"`
	ReportDigest      string         `json:"report_digest,omitempty"`
	ReportUnavailable bool           `json:"report_unavailable,omitempty"`
	// nil means no active-set capability; a pointer to an empty slice means idle.
	ActiveWorkerIDs *[]string             `json:"active_worker_ids,omitempty"`
	Reconcile       []WorkerReconcileItem `json:"reconcile,omitempty"`
	Job             *Job                  `json:"job,omitempty"`
	SkillID         string                `json:"skill_id,omitempty"`
	Version         int                   `json:"version,omitempty"`
	Capabilities    *DeviceCapabilities   `json:"capabilities,omitempty"`
	Metrics         *NodeMetrics          `json:"metrics,omitempty"`
	// Keyed by advertised engine. A null value clears a previously available
	// snapshot; an absent key leaves it unchanged until the next probe.
	AgentQuotas        map[string]*AgentQuota   `json:"agent_quotas,omitempty"`
	RequestID          string                   `json:"request_id,omitempty"`
	ResetCreditRequest *CodexResetCreditRequest `json:"reset_credit_request,omitempty"`
	ResetCreditResult  *CodexResetCreditResult  `json:"reset_credit_result,omitempty"`
	Transfer           *Transfer                `json:"transfer,omitempty"`
	Signal             *Signal                  `json:"signal,omitempty"`
	SessionID          string                   `json:"session_id,omitempty"`
	Data               []byte                   `json:"data,omitempty"`
	Rows               uint16                   `json:"rows,omitempty"`
	Cols               uint16                   `json:"cols,omitempty"`
	Error              string                   `json:"error,omitempty"`
}

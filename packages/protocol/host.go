package protocol

import (
	"bytes"
	"encoding/json"
	"time"
)

// HostProtocol is negotiated independently from the Worker protocol.
// Desktop, server and cloud registrations require Host v1; mobile file transfers omit it.
const (
	HostProtocol       = 1
	ManagedEngine      = "managed"
	SessionTitleOrigin = "session_title"

	MaxHostFrameBytes  = 256 << 10
	ChatTextLimit      = 2000
	ChatTextCorrection = "文字过长（超过 2,000 字），请精简正文，将超长内容改用作品或文件附件形式发送"
	MaxAnswerBytes     = 128 << 10 // Exclusive, before JSON encoding.
	TurnOfferTimeout   = 3 * time.Second

	HostInvalidate = "host.invalidate"
	HostSync       = "host.sync"
	HostState      = "host.state"
	PaiSetup       = "pai.setup"
	PaiSetupResult = "pai.setup_result"
	PaiPrepare     = "pai.prepare"
	PaiPrepared    = "pai.prepared"
	TurnOffer      = "turn.offer"
	TurnReady      = "turn.ready"
	TurnStart      = "turn.start"
	TurnCancel     = "turn.cancel"
	TurnStream     = "turn.stream"
	TurnFinish     = "turn.finish"
	TurnCommitted  = "turn.committed"
	HostToolCall   = "tool.call"
	HostToolResult = "tool.result"
	MemoryChanged  = "memory.changed"
	UpkeepContext  = "upkeep.context"
	UpkeepResult   = "upkeep.result"

	CodePaiHostOffline         = "PAI_HOST_OFFLINE"
	CodeHostInitializing       = "HOST_INITIALIZING"
	CodeHostStorageUnavailable = "HOST_STORAGE_UNAVAILABLE"
	CodeHostAgentUnavailable   = "HOST_AGENT_UNAVAILABLE"
	CodeHostModelUnavailable   = "HOST_MODEL_UNAVAILABLE"
	CodeHostMoving             = "HOST_MOVING"
	CodeHostTimeout            = "HOST_TIMEOUT"
	CodeHostChanged            = "HOST_CHANGED"
	CodeHostInUse              = "HOST_IN_USE"
	CodeHostNotFound           = "HOST_NOT_FOUND"
	CodeHostUnsupported        = "HOST_UNSUPPORTED"
	CodeHostManaged            = "HOST_MANAGED"
	CodeHostMoveRequired       = "HOST_MOVE_REQUIRED"
	CodeFirstPaiExists         = "FIRST_PAI_EXISTS"
	CodeFirstPaiRequired       = "FIRST_PAI_REQUIRED"
	CodeMemoryEntryNotFound    = "MEMORY_ENTRY_NOT_FOUND"
	CodeActiveTurnsExist       = "ACTIVE_TURNS_EXIST"
	CodeActiveWorkersExist     = "ACTIVE_WORKERS_EXIST"
	CodeInvalidInput           = "INVALID_INPUT"
	CodeInvalidClientMessageID = "INVALID_CLIENT_MESSAGE_ID"
	CodeVersionConflict        = "VERSION_CONFLICT"
	CodeIntentConflict         = "INTENT_CONFLICT"
	CodeIntentCanceled         = "INTENT_CANCELED"
	CodeSessionIDConflict      = "SESSION_ID_CONFLICT"
)

// Host frames travel as JSON over a socket, never inside HTML. Use the
// same encoding for the payload, the size check and the actual write.
func MarshalHost(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes()[:buf.Len()-1], nil // Drop Encoder's newline.
}

func (m Message) FitsHostFrame() bool {
	b, err := MarshalHost(m)
	return err == nil && len(b) <= MaxHostFrameBytes
}

type PaiSetupOutput struct {
	Soul          string   `json:"soul"`
	DescriptionZH string   `json:"description_zh"`
	DescriptionEN string   `json:"description_en"`
	Skills        []string `json:"skill_ids"`
	MCP           []string `json:"mcp_server_ids"`
}

type HostAssignment struct {
	SetupAttempt string `json:"setup_attempt,omitempty"`
	ID           string `json:"id"`
	HostEpoch    int64  `json:"host_epoch"`
	ProfileSeq   int64  `json:"profile_seq"`
	Soul         string `json:"soul,omitempty"`
}

type HostSyncPayload struct {
	Cleanup       []string         `json:"cleanup,omitempty"`
	Bots          []HostAssignment `json:"bots"`
	Timezone      string           `json:"timezone"`
	UpkeepEnabled bool             `json:"upkeep_enabled"`
	NightlyHour   int              `json:"nightly_hour"`
}

type HostBotState struct {
	MemoryUpdatedAt *time.Time `json:"memory_updated_at,omitempty"`
	ID              string     `json:"id"`
	HostEpoch       int64      `json:"host_epoch"`
	State           string     `json:"state"` // ready, initializing, storage_unavailable
}

type HostStatePayload struct {
	Cleaned      []string       `json:"cleaned,omitempty"`
	RuntimeReady bool           `json:"runtime_ready"`
	Bots         []HostBotState `json:"bots"`
}

type PaiPreparePayload struct{}
type PaiPreparedPayload struct {
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
}

type TurnEngine struct {
	// The host revalidates the resolved source at the first inference.
	SelectionRevision string `json:"selection_revision,omitempty"`
	PlatformDefault   bool   `json:"platform_default,omitempty"`

	Provider         string `json:"provider,omitempty"`
	Speed            string `json:"speed,omitempty"`
	MessageID        string `json:"message_id"`
	Engine           string `json:"engine"`
	Model            string `json:"model"`
	Thinking         string `json:"thinking"`
	EngineGeneration int64  `json:"engine_generation"`
}

type TurnOfferPayload struct {
	TurnEngine
	Mode     string    `json:"mode"` // direct, queue, interrupt, internal
	Deadline time.Time `json:"deadline"`
}

type TurnReadyPayload struct {
	OK              bool   `json:"ok"`
	Code            string `json:"code,omitempty"`
	MaxContextBytes int    `json:"max_context_bytes,omitempty"`
}

// Start follows committed admission. Embedded documents are scoped by Core;
// no authority, credentials or memory are inferred from model input.
type TurnStartPayload struct {
	BodyFollows   bool   `json:"body_follows,omitempty"`
	ContextWindow int    `json:"context_window,omitempty"`
	MemoryCount   int    `json:"memory_count,omitempty"`
	CacheID       string `json:"cache_id,omitempty"`
	TurnEngine
	BotID, SessionID string            `json:"-"` // Local scope from the verified frame, never the prompt.
	Origin           string            `json:"origin"`
	Profile          json.RawMessage   `json:"profile"`
	History          []json.RawMessage `json:"history"`
	Input            json.RawMessage   `json:"input,omitempty"`
	Resources        []json.RawMessage `json:"resources"`
	AllowedTools     []string          `json:"allowed_tools"`
	MemoryRules      string            `json:"memory_rules,omitempty"`
	Soul             string            `json:"soul,omitempty"`
	MemoryMode       string            `json:"memory_mode"`
	ExpiresAt        time.Time         `json:"expires_at"`
}

type TurnCancelPayload struct {
	Reason string `json:"reason"`
}

type TurnStreamPayload struct {
	StepID string  `json:"step_id,omitempty"` // Tool activity; legacy step text is consumed but never published.
	Tool   string  `json:"tool,omitempty"`
	Status string  `json:"status,omitempty"`
	Seq    int64   `json:"seq"`
	Delta  *string `json:"delta,omitempty"`
	Text   *string `json:"text,omitempty"`
}

// Input includes cached reads and writes; Cached is the read subset.
// Output includes reasoning. Missing usage is unknown, never estimated.
type TokenUsage struct {
	Input  int64 `json:"input_tokens"`
	Cached int64 `json:"cached_input_tokens,omitempty"`
	Output int64 `json:"output_tokens"`
}

func (u TokenUsage) Valid() bool {
	return u.Input >= 0 && u.Input < 1<<53 && u.Output >= 0 && u.Output < 1<<53 && u.Cached >= 0 && u.Cached <= u.Input && u.Input+u.Output > 0 && u.Input+u.Output < 1<<53
}

type CLIDiagnostics struct {
	Reason      string   `json:"reason,omitempty"`
	Signal      string   `json:"signal,omitempty"`
	Terminal    string   `json:"terminal,omitempty"`
	StreamBytes uint64   `json:"stream_bytes"`
	Frames      uint64   `json:"frames"`
	StderrBytes uint64   `json:"stderr_bytes"`
	ToolBytes   []uint32 `json:"tool_bytes,omitempty"`
}

type TurnFinishPayload struct {
	HistoryTokens int             `json:"history_tokens,omitempty"`
	Usage         *TokenUsage     `json:"usage,omitempty"`
	Seq           int64           `json:"seq"`
	Status        string          `json:"status"` // succeeded, failed, canceled
	Text          *string         `json:"text,omitempty"`
	Code          string          `json:"code,omitempty"`
	Stage         string          `json:"stage,omitempty"`
	ElapsedMS     int64           `json:"elapsed_ms,omitempty"`
	ExitCode      *int            `json:"exit_code,omitempty"`
	Diagnostics   *CLIDiagnostics `json:"diagnostics,omitempty"`
}

// Hosts and Core both receive untrusted frames. No diagnostic text crosses
// either boundary, including when an older peer omits the optional fields.
func (v *TurnFinishPayload) SanitizeFailure() {
	v.Text = nil
	switch v.Code {
	case CodeHostContextCapacity, CodeHostStorageUnavailable, CodeHostTimeout, CodeHostAgentUnavailable, CodeHostModelUnavailable,
		"CLI_ACTION_DENIED", "CLI_INCOMPLETE", "CLI_AUTH_REQUIRED", "CLI_NOT_FOUND", "CLI_MODEL_UNAVAILABLE",
		"CLI_QUOTA_EXHAUSTED", "CLI_INPUT_TOO_LARGE", "MODEL_IMAGE_UNSUPPORTED", "MODEL_TIMEOUT", "MODEL_NETWORK",
		"MODEL_RATE_LIMITED", "CREDENTIAL_DENIED", "EMPTY_REPLY", "CLI_EXIT", "CLI_INVALID_TOOL":
	default:
		v.Code = "RUNTIME_FAILED"
	}
	switch v.Stage {
	case "setup", "inference", "tool":
	default:
		v.Stage = "runtime"
	}
	if v.ElapsedMS < 0 || v.ElapsedMS > 86400000 {
		v.ElapsedMS = 0
	}
	if v.ExitCode != nil && (*v.ExitCode < 0 || *v.ExitCode > 255) {
		v.ExitCode = nil
	}
	if d := v.Diagnostics; d != nil {
		switch d.Reason {
		case "frame_too_large", "invalid_frame", "rpc_error", "turn_failed", "missing_answer", "answer_too_large",
			"duplicate_item", "item_mismatch", "early_eof", "nonzero_exit", "signal", "read_error", "write_error":
		default:
			d.Reason = ""
		}
		switch d.Terminal {
		case "none", "completed", "failed", "interrupted", "unknown":
		default:
			d.Terminal = ""
		}
		switch d.Signal {
		case "SIGTERM", "SIGKILL", "SIGINT", "SIGHUP", "SIGQUIT", "SIGABRT", "SIGPIPE", "SIGSEGV", "SIGILL",
			"SIGBUS", "SIGTRAP", "SIGFPE", "SIGXCPU", "SIGXFSZ", "SIGSYS", "SIGUSR1", "SIGUSR2", "SIGALRM",
			"SIGVTALRM", "SIGPROF", "SIGIO", "SIGPOLL", "SIGPWR", "SIGSTKFLT", "SIGEMT", "SIGBREAK":
		default:
			d.Signal = ""
		}
		if len(d.ToolBytes) > 12 {
			d.ToolBytes = nil
		}
	}
}

type TurnCommittedPayload struct {
	MemoryWrite bool   `json:"memory_write,omitempty"`
	Status      string `json:"status"`
	MessageID   string `json:"message_id"`
}

type ToolCallPayload struct {
	Usage       *TokenUsage     `json:"usage,omitempty"`
	OperationID string          `json:"operation_id"`
	Tool        string          `json:"tool"`
	Args        json.RawMessage `json:"args"`
}

type ToolResultPayload struct {
	Committed *TurnCommittedPayload `json:"committed,omitempty"`
	OK        bool                  `json:"ok"`
	Result    json.RawMessage       `json:"result,omitempty"`
	Code      string                `json:"code,omitempty"`
}

const MaxMemoryChanges = 16

func IsMemoryTool(name string) bool {
	return name == "read_memory_index" || name == "remember_fact" || name == "forget_fact"
}

type MemoryChangedPayload struct {
	Added   int `json:"added"`
	Edited  int `json:"edited"`
	Removed int `json:"removed"`
}

type UpkeepContextPayload struct {
	AfterMessage   string    `json:"after_message"`
	AfterMessageAt time.Time `json:"after_message_at,omitzero"`
	AfterActivity  string    `json:"after_activity"`
	Limit          int       `json:"limit"`
}

type UpkeepResultPayload struct {
	Chat     *TurnEngine       `json:"chat,omitempty"`
	Messages []json.RawMessage `json:"messages"`
	Closures []json.RawMessage `json:"closures"`
	Next     json.RawMessage   `json:"next"`
	Enabled  bool              `json:"enabled"`
	Timezone string            `json:"timezone"`
}

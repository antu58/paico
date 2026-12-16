package push

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Platform string

const (
	PlatformIOS     Platform = "ios"
	PlatformIPadOS  Platform = "ipados"
	PlatformMacOS   Platform = "macos"
	PlatformAndroid Platform = "android"
	PlatformDesktop Platform = "desktop"
	PlatformWeb     Platform = "web"
)

type Vendor string

const (
	VendorApple  Vendor = "apple"
	VendorGoogle Vendor = "google"
	VendorXiaomi Vendor = "xiaomi"
	VendorOPPO   Vendor = "oppo"
	VendorVivo   Vendor = "vivo"
	VendorHonor  Vendor = "honor"
	VendorOther  Vendor = "other"
)

type Channel string

const (
	ChannelAPNs     Channel = "apns"
	ChannelFCM      Channel = "fcm"
	ChannelXiaomi   Channel = "xiaomi"
	ChannelOPPO     Channel = "oppo"
	ChannelVivo     Channel = "vivo"
	ChannelHonor    Channel = "honor"
	ChannelWebLocal Channel = "web_local"
)

type DeliveryStatus string

const (
	DeliveryQueued     DeliveryStatus = "queued"
	DeliverySending    DeliveryStatus = "sending"
	DeliverySent       DeliveryStatus = "sent"
	DeliverySuppressed DeliveryStatus = "suppressed"
	DeliveryFailed     DeliveryStatus = "failed"
	DeliveryExpired    DeliveryStatus = "expired"
)

type Priority string

const (
	PriorityNormal Priority = "normal"
	PriorityHigh   Priority = "high"
)

// AllOfficialChannels lists the 6 official direct push channels configured per app.
var AllOfficialChannels = []Channel{
	ChannelAPNs,
	ChannelFCM,
	ChannelXiaomi,
	ChannelOPPO,
	ChannelVivo,
	ChannelHonor,
}

var (
	validAppIDPattern        = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,62}$`)
	validTemplateCodePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)
	validIdentifierPattern   = regexp.MustCompile(`^[a-zA-Z0-9._:@/-]{1,192}$`)
)

// Fault represents a structured HTTP domain error.
type Fault struct {
	Status  int
	Code    string
	Message string
}

func (f *Fault) Error() string {
	if f == nil {
		return ""
	}
	return f.Message
}

func IsValidPlatform(p Platform) bool {
	switch p {
	case PlatformIOS, PlatformIPadOS, PlatformMacOS, PlatformAndroid, PlatformDesktop, PlatformWeb:
		return true
	default:
		return false
	}
}

func IsMobilePlatform(p Platform) bool {
	return p == PlatformIOS || p == PlatformIPadOS || p == PlatformAndroid
}

func IsValidVendor(v Vendor) bool {
	switch v {
	case VendorApple, VendorGoogle, VendorXiaomi, VendorOPPO, VendorVivo, VendorHonor, VendorOther:
		return true
	default:
		return false
	}
}

func IsValidOfficialChannel(c Channel) bool {
	switch c {
	case ChannelAPNs, ChannelFCM, ChannelXiaomi, ChannelOPPO, ChannelVivo, ChannelHonor:
		return true
	default:
		return false
	}
}

func IsValidDeviceChannel(c Channel) bool {
	return IsValidOfficialChannel(c) || c == ChannelWebLocal
}

func IsValidPriority(p Priority) bool {
	return p == PriorityNormal || p == PriorityHigh
}

func ValidateAppID(appID string) error {
	if !validAppIDPattern.MatchString(appID) {
		return &Fault{Status: http.StatusBadRequest, Code: "invalid_app_id", Message: "app_id must be 2-63 lowercase letters, digits, hyphens, or underscores"}
	}
	return nil
}

func ValidateTemplateCode(code string) error {
	if !validTemplateCodePattern.MatchString(code) {
		return &Fault{Status: http.StatusBadRequest, Code: "invalid_template_code", Message: "template_code contains invalid characters"}
	}
	return nil
}

func ValidateIdentifier(field, value string) error {
	value = strings.TrimSpace(value)
	if value == "" || !validIdentifierPattern.MatchString(value) {
		return &Fault{Status: http.StatusBadRequest, Code: "invalid_" + field, Message: fmt.Sprintf("%s is required and must be a valid identifier", field)}
	}
	return nil
}

// Principal describes an authenticated caller (end user, backend service, or admin).
type Principal struct {
	Type          string // "USER", "SERVICE", "ADMIN"
	ID            string
	Issuer        string
	AllowedApps   map[string]bool // nil or {"*": true} means wildcard for internal services
	IsAdmin       bool
	CanAdminWrite bool
}

func (p Principal) AllowsApp(appID string) bool {
	if p.IsAdmin {
		return true
	}
	if len(p.AllowedApps) == 0 {
		return false
	}
	return p.AllowedApps["*"] || p.AllowedApps[appID]
}

// App represents a multi-tenant push application (e.g. skiff, example-app).
type App struct {
	AppID            string    `json:"app_id"`
	Name             string    `json:"name"`
	Enabled          bool      `json:"enabled"`
	ServiceKeyHash   string    `json:"-"`
	ServiceKeyPrefix string    `json:"service_key_prefix,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// AppChannel holds public metadata and encrypted credentials for one official channel.
type AppChannel struct {
	AppID                        string         `json:"app_id"`
	Channel                      Channel        `json:"channel"`
	Enabled                      bool           `json:"enabled"`
	Environment                  string         `json:"environment"`
	PublicConfig                 map[string]any `json:"public_config"`
	EncryptedCredentials         string         `json:"-"`
	CredentialsConfigured        bool           `json:"credentials_configured"`
	PrimaryCredentialsConfigured bool           `json:"primary_credentials_configured"`
	SandboxCredentialsConfigured bool           `json:"sandbox_credentials_configured"`
	UpdatedAt                    time.Time      `json:"updated_at"`
}

// Template maps a product template_code to vendor-specific template/channel identifiers.
type Template struct {
	AppID              string    `json:"app_id"`
	TemplateCode       string    `json:"template_code"`
	Channel            Channel   `json:"channel"`
	ExternalTemplateID string    `json:"external_template_id"`
	ChannelID          string    `json:"channel_id"`
	Description        string    `json:"description"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// Device is a registered user device token entry.
type Device struct {
	AppID         string    `json:"app_id"`
	UserID        string    `json:"user_id"`
	DeviceID      string    `json:"device_id"`
	Platform      Platform  `json:"platform"`
	Vendor        Vendor    `json:"vendor"`
	Channel       Channel   `json:"channel"`
	PushToken     string    `json:"push_token,omitempty"`
	Sandbox       bool      `json:"sandbox"`
	AppVersion    string    `json:"app_version,omitempty"`
	Locale        string    `json:"locale,omitempty"`
	Active        bool      `json:"active"`
	LastSeenAt    time.Time `json:"last_seen_at"`
	InvalidReason string    `json:"invalid_reason,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// Message is the master push dispatch record.
type Message struct {
	MessageID                 string            `json:"message_id"`
	AppID                     string            `json:"app_id"`
	IdempotencyKey            string            `json:"idempotency_key,omitempty"`
	RequestHash               string            `json:"-"`
	TargetUserIDs             []string          `json:"target_user_ids,omitempty"`
	TargetDeviceIDs           []string          `json:"target_device_ids,omitempty"`
	Title                     string            `json:"title,omitempty"`
	Subtitle                  string            `json:"subtitle,omitempty"`
	Body                      string            `json:"body,omitempty"`
	TemplateCode              string            `json:"template_code,omitempty"`
	TemplateVars              map[string]string `json:"template_vars,omitempty"`
	DeepLink                  string            `json:"deep_link,omitempty"`
	Data                      map[string]any    `json:"data,omitempty"`
	CollapseKey               string            `json:"collapse_key,omitempty"`
	Badge                     *int              `json:"badge,omitempty"`
	Silent                    bool              `json:"silent"`
	Priority                  Priority          `json:"priority"`
	TTLSeconds                int               `json:"ttl_seconds"`
	ExpiresAt                 time.Time         `json:"expires_at"`
	SuppressIfActivePlatforms []Platform        `json:"suppress_if_active_platforms,omitempty"`
	SuppressWindowSeconds     int               `json:"suppress_window_seconds"`
	CreatedBy                 string            `json:"created_by,omitempty"`
	CreatedAt                 time.Time         `json:"created_at"`
}

// Delivery tracks delivery to a single registered device.
type Delivery struct {
	DeviceLocale      string         `json:"-"` // transient, joined at claim time
	DeliveryID        string         `json:"delivery_id"`
	MessageID         string         `json:"message_id"`
	AppID             string         `json:"app_id"`
	UserID            string         `json:"user_id"`
	DeviceID          string         `json:"device_id"`
	Platform          Platform       `json:"platform"`
	Vendor            Vendor         `json:"vendor"`
	Channel           Channel        `json:"channel"`
	PushToken         string         `json:"-"`
	Sandbox           bool           `json:"sandbox"`
	Status            DeliveryStatus `json:"status"`
	Attempt           int            `json:"attempt"`
	MaxAttempts       int            `json:"max_attempts"`
	NextRetryAt       time.Time      `json:"next_retry_at"`
	ProviderMessageID string         `json:"provider_message_id,omitempty"`
	ErrorCode         string         `json:"error_code,omitempty"`
	ErrorSummary      string         `json:"error_summary,omitempty"`
	SuppressedReason  string         `json:"suppressed_reason,omitempty"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
	SentAt            *time.Time     `json:"sent_at,omitempty"`
}

// DeliverySummary aggregates delivery counts for a message.
type DeliverySummary struct {
	Total      int `json:"total"`
	Queued     int `json:"queued"`
	Sending    int `json:"sending"`
	Sent       int `json:"sent"`
	Suppressed int `json:"suppressed"`
	Failed     int `json:"failed"`
	Expired    int `json:"expired"`
}

// MessageResponse is returned by POST /v1/messages and GET /v1/messages/{messageId}.
type MessageResponse struct {
	Message    Message         `json:"message"`
	Summary    DeliverySummary `json:"summary"`
	Deliveries []Delivery      `json:"deliveries"`
}

func SummarizeDeliveries(deliveries []Delivery) DeliverySummary {
	var s DeliverySummary
	s.Total = len(deliveries)
	for _, d := range deliveries {
		switch d.Status {
		case DeliveryQueued:
			s.Queued++
		case DeliverySending:
			s.Sending++
		case DeliverySent:
			s.Sent++
		case DeliverySuppressed:
			s.Suppressed++
		case DeliveryFailed:
			s.Failed++
		case DeliveryExpired:
			s.Expired++
		}
	}
	return s
}

func NewID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func NormalizeStrings(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func NormalizePlatforms(items []Platform) []Platform {
	seen := make(map[Platform]bool, len(items))
	out := make([]Platform, 0, len(items))
	for _, raw := range items {
		p := Platform(strings.ToLower(strings.TrimSpace(string(raw))))
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func ComputeRequestHash(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func CloneMap[K comparable, V any](src map[K]V) map[K]V {
	if src == nil {
		return map[K]V{}
	}
	dst := make(map[K]V, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func SortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

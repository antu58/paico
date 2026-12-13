package push

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	pcrypto "github.com/antu58/paico/platform/push-platform/internal/crypto"
)

// Config holds operational defaults for Service and WorkerPool.
type Config struct {
	DefaultTTL             time.Duration
	MaxTTL                 time.Duration
	DefaultSuppressWindow  time.Duration
	MaxRetryAttempts       int
	InitialRetryBackoff    time.Duration
	MaxRetryBackoff        time.Duration
	WorkerPollInterval     time.Duration
	WorkerBatchSize        int
	Clock                  func() time.Time
}

func (c Config) withDefaults() Config {
	if c.DefaultTTL <= 0 {
		c.DefaultTTL = 24 * time.Hour
	}
	if c.MaxTTL <= 0 {
		c.MaxTTL = 7 * 24 * time.Hour
	}
	if c.DefaultSuppressWindow <= 0 {
		c.DefaultSuppressWindow = 30 * time.Second
	}
	if c.MaxRetryAttempts <= 0 {
		c.MaxRetryAttempts = 5
	}
	if c.InitialRetryBackoff <= 0 {
		c.InitialRetryBackoff = 5 * time.Second
	}
	if c.MaxRetryBackoff <= 0 {
		c.MaxRetryBackoff = 10 * time.Minute
	}
	if c.WorkerPollInterval <= 0 {
		c.WorkerPollInterval = 500 * time.Millisecond
	}
	if c.WorkerBatchSize <= 0 {
		c.WorkerBatchSize = 20
	}
	if c.Clock == nil {
		c.Clock = time.Now
	}
	return c
}

type Service struct {
	store     Store
	cipher    *pcrypto.MasterCipher
	providers *ProviderRegistry
	config    Config
	wakeupCh  chan struct{}
}

func NewService(store Store, cipher *pcrypto.MasterCipher, providers *ProviderRegistry, cfg Config) *Service {
	cfg = cfg.withDefaults()
	if providers == nil {
		providers = DefaultProviderRegistry(nil, cfg.Clock)
	}
	return &Service{
		store:     store,
		cipher:    cipher,
		providers: providers,
		config:    cfg,
		wakeupCh:  make(chan struct{}, 1),
	}
}

func (s *Service) Store() Store               { return s.store }
func (s *Service) Providers() *ProviderRegistry { return s.providers }
func (s *Service) now() time.Time             { return s.config.Clock().UTC() }

func (s *Service) signalWorkers() {
	select {
	case s.wakeupCh <- struct{}{}:
	default:
	}
}

// --- Admin: Apps ---

type CreateAppInput struct {
	AppID   string `json:"app_id"`
	Name    string `json:"name"`
	Enabled *bool  `json:"enabled,omitempty"`
}

type AppWithSecret struct {
	App        App    `json:"app"`
	ServiceKey string `json:"service_key,omitempty"`
}

func (s *Service) CreateApp(ctx context.Context, input CreateAppInput) (AppWithSecret, error) {
	appID := strings.TrimSpace(input.AppID)
	if err := ValidateAppID(appID); err != nil {
		return AppWithSecret{}, err
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 120 {
		return AppWithSecret{}, &Fault{Status: http.StatusBadRequest, Code: "invalid_app_name", Message: "name must be between 1 and 120 characters"}
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	plainKey, keyHash, keyPrefix, err := pcrypto.GenerateAppKey()
	if err != nil {
		return AppWithSecret{}, err
	}
	now := s.now()
	app, err := s.store.CreateApp(ctx, App{
		AppID:            appID,
		Name:             name,
		Enabled:          enabled,
		ServiceKeyHash:   keyHash,
		ServiceKeyPrefix: keyPrefix,
		CreatedAt:        now,
		UpdatedAt:        now,
	})
	if err != nil {
		return AppWithSecret{}, err
	}
	return AppWithSecret{App: app, ServiceKey: plainKey}, nil
}

func (s *Service) ListApps(ctx context.Context) ([]App, error) {
	return s.store.ListApps(ctx)
}

type UpdateAppInput struct {
	Name    *string `json:"name,omitempty"`
	Enabled *bool   `json:"enabled,omitempty"`
}

func (s *Service) UpdateApp(ctx context.Context, appID string, input UpdateAppInput) (App, error) {
	if input.Name != nil {
		trimmed := strings.TrimSpace(*input.Name)
		if trimmed == "" || len(trimmed) > 120 {
			return App{}, &Fault{Status: http.StatusBadRequest, Code: "invalid_app_name", Message: "name must be between 1 and 120 characters"}
		}
		input.Name = &trimmed
	}
	return s.store.UpdateApp(ctx, appID, input.Name, input.Enabled, s.now())
}

func (s *Service) RotateAppKey(ctx context.Context, appID string) (AppWithSecret, error) {
	plainKey, keyHash, keyPrefix, err := pcrypto.GenerateAppKey()
	if err != nil {
		return AppWithSecret{}, err
	}
	app, err := s.store.RotateAppKey(ctx, appID, keyHash, keyPrefix, s.now())
	if err != nil {
		return AppWithSecret{}, err
	}
	return AppWithSecret{App: app, ServiceKey: plainKey}, nil
}

// --- Admin: Channels ---

type UpsertChannelInput struct {
	Enabled                 bool              `json:"enabled"`
	Environment             string            `json:"environment"`
	PublicConfig            map[string]any    `json:"public_config"`
	Credentials             map[string]string `json:"credentials,omitempty"`
	ClearSandboxCredentials bool              `json:"clear_sandbox_credentials,omitempty"`
}

func (s *Service) UpsertAppChannel(ctx context.Context, appID string, channel Channel, input UpsertChannelInput) (AppChannel, error) {
	if !IsValidOfficialChannel(channel) {
		return AppChannel{}, &Fault{Status: http.StatusBadRequest, Code: "invalid_channel", Message: "unsupported push channel"}
	}
	if _, err := s.store.GetApp(ctx, appID); err != nil {
		return AppChannel{}, err
	}
	env := strings.ToLower(strings.TrimSpace(input.Environment))
	if env == "" {
		env = "production"
	}
	if env != "production" && env != "sandbox" {
		return AppChannel{}, &Fault{Status: http.StatusBadRequest, Code: "invalid_environment", Message: "environment must be production or sandbox"}
	}

	existing, err := s.store.GetAppChannel(ctx, appID, channel)
	if err != nil {
		var fault *Fault
		if !errors.As(err, &fault) || fault.Status != http.StatusNotFound {
			return AppChannel{}, err
		}
	}

	pubCfg := CloneMap(input.PublicConfig)
	if channel == ChannelAPNs {
		if input.PublicConfig == nil {
			pubCfg = CloneMap(existing.PublicConfig)
		}
		// Updating one signing identity must not drop the other, including
		// when a legacy client doesn't know about sandbox_key_id.
		for _, key := range []string{"bundle_id", "team_id", "key_id", "sandbox_key_id"} {
			if _, provided := pubCfg[key]; !provided {
				if value, ok := existing.PublicConfig[key]; ok {
					pubCfg[key] = value
				}
			}
		}
		for _, key := range []string{"private_key", "private_key_p8", "sandbox_private_key_p8"} {
			if _, exposed := pubCfg[key]; exposed {
				return AppChannel{}, &Fault{Status: http.StatusBadRequest, Code: "private_key_in_public_config", Message: "APNs private keys belong in credentials, not public_config"}
			}
		}
	}

	merged, err := s.channelCredentials(existing)
	if err != nil {
		return AppChannel{}, err
	}
	changed := false
	for k, v := range input.Credentials {
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k != "" && v != "" && merged[k] != v {
			merged[k] = v
			changed = true
		}
	}
	if channel == ChannelAPNs {
		if input.ClearSandboxCredentials {
			delete(pubCfg, "sandbox_key_id")
			if _, ok := merged["sandbox_private_key_p8"]; ok {
				delete(merged, "sandbox_private_key_p8")
				changed = true
			}
		}
		id, isString := pubCfg["sandbox_key_id"].(string)
		if pubCfg["sandbox_key_id"] != nil && !isString {
			return AppChannel{}, &Fault{Status: http.StatusBadRequest, Code: "invalid_sandbox_key_id", Message: "sandbox_key_id must be a string"}
		}
		if (strings.TrimSpace(id) != "") != (credString(merged, "sandbox_private_key_p8") != "") {
			return AppChannel{}, &Fault{Status: http.StatusBadRequest, Code: "incomplete_sandbox_credentials", Message: "Sandbox Key ID (sandbox_key_id) 与 Sandbox .p8 私钥 (sandbox_private_key_p8) 必须成对配置"}
		}
		if strings.TrimSpace(id) == "" {
			delete(pubCfg, "sandbox_key_id")
		}
	}
	encrypted := existing.EncryptedCredentials
	if changed {
		encrypted = ""
		if len(merged) > 0 {
			raw, err := json.Marshal(merged)
			if err != nil {
				return AppChannel{}, err
			}
			encrypted, err = s.cipher.Encrypt(raw)
			if err != nil {
				return AppChannel{}, err
			}
		}
	}

	saved, err := s.store.UpsertAppChannel(ctx, AppChannel{
		AppID:                 appID,
		Channel:               channel,
		Enabled:               input.Enabled,
		Environment:           env,
		PublicConfig:          pubCfg,
		EncryptedCredentials:  encrypted,
		CredentialsConfigured: len(merged) != 0,
		UpdatedAt:             s.now(),
	})
	if err != nil {
		return AppChannel{}, err
	}
	saved.setAPNsCredentialStatus(merged)
	return saved, nil
}

func (s *Service) channelCredentials(ch AppChannel) (map[string]string, error) {
	creds := map[string]string{}
	if ch.EncryptedCredentials != "" {
		raw, err := s.cipher.Decrypt(ch.EncryptedCredentials)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &creds); err != nil || creds == nil {
			return nil, errors.New("invalid stored channel credentials")
		}
	}
	return creds, nil
}

func (ch *AppChannel) setAPNsCredentialStatus(creds map[string]string) {
	if ch.Channel == ChannelAPNs {
		ch.PrimaryCredentialsConfigured = credString(creds, "private_key_p8") != "" || credString(creds, "private_key") != ""
		ch.SandboxCredentialsConfigured = credString(creds, "sandbox_private_key_p8") != ""
	}
}

func (s *Service) ListAppChannels(ctx context.Context, appID string) ([]AppChannel, error) {
	if _, err := s.store.GetApp(ctx, appID); err != nil {
		return nil, err
	}
	existing, err := s.store.ListAppChannels(ctx, appID)
	if err != nil {
		return nil, err
	}
	byChannel := make(map[Channel]AppChannel, len(existing))
	for _, ch := range existing {
		if ch.Channel == ChannelAPNs {
			creds, err := s.channelCredentials(ch)
			if err != nil {
				return nil, err
			}
			ch.setAPNsCredentialStatus(creds)
		}
		byChannel[ch.Channel] = ch
	}
	out := make([]AppChannel, 0, len(AllOfficialChannels))
	for _, ch := range AllOfficialChannels {
		if cfg, ok := byChannel[ch]; ok {
			out = append(out, cfg)
		} else {
			out = append(out, AppChannel{
				AppID:                 appID,
				Channel:               ch,
				Enabled:               false,
				Environment:           "production",
				PublicConfig:          map[string]any{},
				CredentialsConfigured: false,
			})
		}
	}
	return out, nil
}

// --- Admin: Templates ---

type UpsertTemplateInput struct {
	ExternalTemplateID string `json:"external_template_id"`
	ChannelID          string `json:"channel_id"`
	Description        string `json:"description"`
}

func (s *Service) UpsertTemplate(ctx context.Context, appID, templateCode string, channel Channel, input UpsertTemplateInput) (Template, error) {
	if err := ValidateTemplateCode(templateCode); err != nil {
		return Template{}, err
	}
	if !IsValidOfficialChannel(channel) {
		return Template{}, &Fault{Status: http.StatusBadRequest, Code: "invalid_channel", Message: "unsupported push channel"}
	}
	now := s.now()
	return s.store.UpsertTemplate(ctx, Template{
		AppID:              appID,
		TemplateCode:       strings.TrimSpace(templateCode),
		Channel:            channel,
		ExternalTemplateID: strings.TrimSpace(input.ExternalTemplateID),
		ChannelID:          strings.TrimSpace(input.ChannelID),
		Description:        strings.TrimSpace(input.Description),
		CreatedAt:          now,
		UpdatedAt:          now,
	})
}

func (s *Service) ListTemplates(ctx context.Context, appID string) ([]Template, error) {
	if _, err := s.store.GetApp(ctx, appID); err != nil {
		return nil, err
	}
	return s.store.ListTemplates(ctx, appID)
}

func (s *Service) DeleteTemplate(ctx context.Context, appID, templateCode string, channel Channel) error {
	return s.store.DeleteTemplate(ctx, appID, templateCode, channel)
}

// --- User: Devices ---

type RegisterDeviceInput struct {
	AppID      string   `json:"app_id"`
	DeviceID   string   `json:"device_id"`
	Platform   Platform `json:"platform"`
	Vendor     Vendor   `json:"vendor"`
	Channel    Channel  `json:"channel"`
	PushToken  string   `json:"push_token"`
	Sandbox    bool     `json:"sandbox"`
	AppVersion string   `json:"app_version"`
	Locale     string   `json:"locale"`
}

func (s *Service) RegisterDevice(ctx context.Context, userID string, input RegisterDeviceInput) (Device, error) {
	appID := strings.TrimSpace(input.AppID)
	if err := ValidateAppID(appID); err != nil {
		return Device{}, err
	}
	deviceID := strings.TrimSpace(input.DeviceID)
	if err := ValidateIdentifier("device_id", deviceID); err != nil {
		return Device{}, err
	}
	platform := Platform(strings.ToLower(strings.TrimSpace(string(input.Platform))))
	if !IsValidPlatform(platform) {
		return Device{}, &Fault{Status: http.StatusBadRequest, Code: "invalid_platform", Message: "unsupported platform"}
	}
	vendor := Vendor(strings.ToLower(strings.TrimSpace(string(input.Vendor))))
	if vendor == "" {
		vendor = inferVendor(platform, input.Channel)
	}
	if !IsValidVendor(vendor) {
		return Device{}, &Fault{Status: http.StatusBadRequest, Code: "invalid_vendor", Message: "unsupported vendor"}
	}
	channel := Channel(strings.ToLower(strings.TrimSpace(string(input.Channel))))
	if !IsValidDeviceChannel(channel) {
		return Device{}, &Fault{Status: http.StatusBadRequest, Code: "invalid_channel", Message: "unsupported device channel"}
	}
	token := strings.TrimSpace(input.PushToken)
	if channel != ChannelWebLocal && token == "" {
		return Device{}, &Fault{Status: http.StatusBadRequest, Code: "missing_push_token", Message: "push_token is required for mobile/official push channels"}
	}
	app, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return Device{}, err
	}
	if !app.Enabled {
		return Device{}, &Fault{Status: http.StatusForbidden, Code: "app_disabled", Message: "application is disabled"}
	}
	now := s.now()
	return s.store.UpsertDevice(ctx, Device{
		AppID:      appID,
		UserID:     userID,
		DeviceID:   deviceID,
		Platform:   platform,
		Vendor:     vendor,
		Channel:    channel,
		PushToken:  token,
		Sandbox:    input.Sandbox,
		AppVersion: strings.TrimSpace(input.AppVersion),
		Locale:     strings.TrimSpace(input.Locale),
		Active:     true,
		LastSeenAt: now,
		CreatedAt:  now,
		UpdatedAt:  now,
	})
}

func inferVendor(p Platform, ch Channel) Vendor {
	switch ch {
	case ChannelAPNs:
		return VendorApple
	case ChannelFCM:
		return VendorGoogle
	case ChannelXiaomi:
		return VendorXiaomi
	case ChannelOPPO:
		return VendorOPPO
	case ChannelVivo:
		return VendorVivo
	case ChannelHonor:
		return VendorHonor
	default:
		if p == PlatformIOS || p == PlatformIPadOS || p == PlatformMacOS {
			return VendorApple
		}
		return VendorOther
	}
}

func (s *Service) HeartbeatDevice(ctx context.Context, userID, appID, deviceID string) (int, error) {
	if err := ValidateAppID(strings.TrimSpace(appID)); err != nil {
		return 0, err
	}
	if err := ValidateIdentifier("device_id", deviceID); err != nil {
		return 0, err
	}
	return s.store.HeartbeatDevice(ctx, strings.TrimSpace(appID), userID, strings.TrimSpace(deviceID), s.now())
}

func (s *Service) UnregisterDevice(ctx context.Context, userID, appID, deviceID string) (int, error) {
	if err := ValidateAppID(strings.TrimSpace(appID)); err != nil {
		return 0, err
	}
	if err := ValidateIdentifier("device_id", deviceID); err != nil {
		return 0, err
	}
	return s.store.UnregisterDevice(ctx, strings.TrimSpace(appID), userID, strings.TrimSpace(deviceID), s.now())
}

// --- Business Backend: Send & Query Messages ---

type SendMessageInput struct {
	AppID                     string            `json:"app_id"`
	IdempotencyKey            string            `json:"idempotency_key,omitempty"`
	UserIDs                   []string          `json:"user_ids,omitempty"`
	DeviceIDs                 []string          `json:"device_ids,omitempty"`
	Title                     string            `json:"title,omitempty"`
	Subtitle                  string            `json:"subtitle,omitempty"`
	Body                      string            `json:"body,omitempty"`
	TemplateCode              string            `json:"template_code,omitempty"`
	TemplateVars              map[string]string `json:"template_vars,omitempty"`
	DeepLink                  string            `json:"deep_link,omitempty"`
	Data                      map[string]any    `json:"data,omitempty"`
	CollapseKey               string            `json:"collapse_key,omitempty"`
	Badge                     *int              `json:"badge,omitempty"`
	Silent                    bool              `json:"silent,omitempty"`
	Priority                  Priority          `json:"priority,omitempty"`
	TTLSeconds                int               `json:"ttl_seconds,omitempty"`
	SuppressIfActivePlatforms []Platform        `json:"suppress_if_active_platforms,omitempty"`
	SuppressWindowSeconds     int               `json:"suppress_window_seconds,omitempty"`
}

func (s *Service) SendMessage(ctx context.Context, principal Principal, input SendMessageInput) (MessageResponse, bool, error) {
	appID := strings.TrimSpace(input.AppID)
	if err := ValidateAppID(appID); err != nil {
		return MessageResponse{}, false, err
	}
	if !principal.AllowsApp(appID) {
		return MessageResponse{}, false, &Fault{Status: http.StatusForbidden, Code: "app_forbidden", Message: "caller is not authorized to send notifications for this app_id"}
	}
	app, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return MessageResponse{}, false, err
	}
	if !app.Enabled {
		return MessageResponse{}, false, &Fault{Status: http.StatusForbidden, Code: "app_disabled", Message: "application is disabled"}
	}

	userIDs := NormalizeStrings(input.UserIDs)
	deviceIDs := NormalizeStrings(input.DeviceIDs)
	if len(userIDs) == 0 && len(deviceIDs) == 0 {
		return MessageResponse{}, false, &Fault{Status: http.StatusBadRequest, Code: "missing_targets", Message: "at least one user_id or device_id is required"}
	}
	if !input.Silent && strings.TrimSpace(input.Title) == "" && strings.TrimSpace(input.Body) == "" && strings.TrimSpace(input.TemplateCode) == "" {
		return MessageResponse{}, false, &Fault{Status: http.StatusBadRequest, Code: "empty_notification", Message: "title, body, or template_code is required for non-silent notifications"}
	}
	if input.TemplateCode != "" {
		if err := ValidateTemplateCode(strings.TrimSpace(input.TemplateCode)); err != nil {
			return MessageResponse{}, false, err
		}
	}

	priority := Priority(strings.ToLower(strings.TrimSpace(string(input.Priority))))
	if priority == "" {
		priority = PriorityNormal
	}
	if !IsValidPriority(priority) {
		return MessageResponse{}, false, &Fault{Status: http.StatusBadRequest, Code: "invalid_priority", Message: "priority must be normal or high"}
	}

	ttl := s.config.DefaultTTL
	if input.TTLSeconds > 0 {
		ttl = time.Duration(input.TTLSeconds) * time.Second
	}
	if ttl > s.config.MaxTTL {
		ttl = s.config.MaxTTL
	}

	suppressPlatforms := NormalizePlatforms(input.SuppressIfActivePlatforms)
	for _, p := range suppressPlatforms {
		if !IsValidPlatform(p) {
			return MessageResponse{}, false, &Fault{Status: http.StatusBadRequest, Code: "invalid_suppress_platform", Message: "invalid platform in suppress_if_active_platforms"}
		}
	}
	suppressWindow := s.config.DefaultSuppressWindow
	if input.SuppressWindowSeconds > 0 {
		suppressWindow = time.Duration(input.SuppressWindowSeconds) * time.Second
	}

	now := s.now()
	idempotencyKey := strings.TrimSpace(input.IdempotencyKey)
	requestHash := ComputeRequestHash(struct {
		AppID                     string            `json:"app_id"`
		UserIDs                   []string          `json:"user_ids"`
		DeviceIDs                 []string          `json:"device_ids"`
		Title                     string            `json:"title"`
		Subtitle                  string            `json:"subtitle"`
		Body                      string            `json:"body"`
		TemplateCode              string            `json:"template_code"`
		TemplateVars              map[string]string `json:"template_vars"`
		DeepLink                  string            `json:"deep_link"`
		CollapseKey               string            `json:"collapse_key"`
		Silent                    bool              `json:"silent"`
		Priority                  Priority          `json:"priority"`
		SuppressIfActivePlatforms []Platform        `json:"suppress_if_active_platforms"`
	}{
		AppID:                     appID,
		UserIDs:                   userIDs,
		DeviceIDs:                 deviceIDs,
		Title:                     strings.TrimSpace(input.Title),
		Subtitle:                  strings.TrimSpace(input.Subtitle),
		Body:                      strings.TrimSpace(input.Body),
		TemplateCode:              strings.TrimSpace(input.TemplateCode),
		TemplateVars:              CloneMap(input.TemplateVars),
		DeepLink:                  strings.TrimSpace(input.DeepLink),
		CollapseKey:               strings.TrimSpace(input.CollapseKey),
		Silent:                    input.Silent,
		Priority:                  priority,
		SuppressIfActivePlatforms: suppressPlatforms,
	})

	devices, err := s.store.ListTargetDevices(ctx, appID, userIDs, deviceIDs)
	if err != nil {
		return MessageResponse{}, false, err
	}

	// Cache active suppression lookups per user_id in this dispatch.
	type activeResult struct {
		active   bool
		platform Platform
	}
	activeByUser := map[string]activeResult{}
	since := now.Add(-suppressWindow)

	messageID := NewID("msg")
	deliveries := make([]Delivery, 0, len(devices))
	hasQueued := false

	for _, dev := range devices {
		// web_local devices receive live notifications via the product's own web/desktop channel
		// and exist in push_devices to provide active presence for mobile suppression.
		if !IsValidOfficialChannel(dev.Channel) {
			continue
		}

		status := DeliveryQueued
		suppressedReason := ""
		if len(suppressPlatforms) > 0 && IsMobilePlatform(dev.Platform) {
			res, checked := activeByUser[dev.UserID]
			if !checked {
				active, plat, checkErr := s.store.HasActivePlatformSince(ctx, appID, dev.UserID, suppressPlatforms, since)
				if checkErr != nil {
					return MessageResponse{}, false, checkErr
				}
				res = activeResult{active: active, platform: plat}
				activeByUser[dev.UserID] = res
			}
			if res.active {
				status = DeliverySuppressed
				suppressedReason = "active_on_" + string(res.platform)
			}
		}
		if status == DeliveryQueued {
			hasQueued = true
		}

		deliveries = append(deliveries, Delivery{
			DeliveryID:       NewID("dlv"),
			MessageID:        messageID,
			AppID:            appID,
			UserID:           dev.UserID,
			DeviceID:         dev.DeviceID,
			Platform:         dev.Platform,
			Vendor:           dev.Vendor,
			Channel:          dev.Channel,
			PushToken:        dev.PushToken,
			Sandbox:          dev.Sandbox,
			Status:           status,
			Attempt:          0,
			MaxAttempts:      s.config.MaxRetryAttempts,
			NextRetryAt:      now,
			SuppressedReason: suppressedReason,
			CreatedAt:        now,
			UpdatedAt:        now,
		})
	}

	msg := Message{
		MessageID:                 messageID,
		AppID:                     appID,
		IdempotencyKey:            idempotencyKey,
		RequestHash:               requestHash,
		TargetUserIDs:             userIDs,
		TargetDeviceIDs:           deviceIDs,
		Title:                     strings.TrimSpace(input.Title),
		Subtitle:                  strings.TrimSpace(input.Subtitle),
		Body:                      strings.TrimSpace(input.Body),
		TemplateCode:              strings.TrimSpace(input.TemplateCode),
		TemplateVars:              CloneMap(input.TemplateVars),
		DeepLink:                  strings.TrimSpace(input.DeepLink),
		Data:                      CloneMap(input.Data),
		CollapseKey:               strings.TrimSpace(input.CollapseKey),
		Badge:                     input.Badge,
		Silent:                    input.Silent,
		Priority:                  priority,
		TTLSeconds:                int(ttl.Seconds()),
		ExpiresAt:                 now.Add(ttl),
		SuppressIfActivePlatforms: suppressPlatforms,
		SuppressWindowSeconds:     int(suppressWindow.Seconds()),
		CreatedBy:                 principal.ID,
		CreatedAt:                 now,
	}

	resp, created, err := s.store.CreateMessageWithDeliveries(ctx, msg, deliveries)
	if err != nil {
		return MessageResponse{}, false, err
	}
	if created && hasQueued {
		s.signalWorkers()
	}
	return resp, created, nil
}

func (s *Service) GetMessage(ctx context.Context, principal Principal, messageID string) (MessageResponse, error) {
	resp, err := s.store.GetMessageWithDeliveries(ctx, strings.TrimSpace(messageID))
	if err != nil {
		return MessageResponse{}, err
	}
	if !principal.AllowsApp(resp.Message.AppID) {
		return MessageResponse{}, &Fault{Status: http.StatusForbidden, Code: "app_forbidden", Message: "caller is not authorized to inspect this message"}
	}
	return resp, nil
}

func (s *Service) ListDeliveries(ctx context.Context, filter DeliveryListFilter) ([]Delivery, error) {
	return s.store.ListDeliveries(ctx, filter)
}

func (s *Service) ListDevices(ctx context.Context, filter DeviceListFilter) ([]Device, error) {
	return s.store.ListDevices(ctx, filter)
}

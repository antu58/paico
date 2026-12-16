package push

import (
	"context"
	"net/http"
	"sort"
	"sync"
	"time"
)

type channelKey struct {
	appID   string
	channel Channel
}

type templateKey struct {
	appID        string
	templateCode string
	channel      Channel
}

type deviceKey struct {
	appID    string
	deviceID string
	channel  Channel
}

type idempotencyKey struct {
	appID string
	key   string
}

// MemoryStore provides an in-memory Store for local development and unit tests.
type MemoryStore struct {
	mu          sync.Mutex
	apps        map[string]App
	channels    map[channelKey]AppChannel
	templates   map[templateKey]Template
	devices     map[deviceKey]Device
	messages    map[string]Message
	idempotency map[idempotencyKey]string
	deliveries  map[string]Delivery
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		apps:        map[string]App{},
		channels:    map[channelKey]AppChannel{},
		templates:   map[templateKey]Template{},
		devices:     map[deviceKey]Device{},
		messages:    map[string]Message{},
		idempotency: map[idempotencyKey]string{},
		deliveries:  map[string]Delivery{},
	}
}

func (m *MemoryStore) Backend() string            { return "memory" }
func (m *MemoryStore) Ping(context.Context) error { return nil }
func (m *MemoryStore) Close() error               { return nil }

func (m *MemoryStore) CreateApp(_ context.Context, app App) (App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.apps[app.AppID]; exists {
		return App{}, &Fault{Status: http.StatusConflict, Code: "app_exists", Message: "application already exists"}
	}
	m.apps[app.AppID] = app
	return app, nil
}

func (m *MemoryStore) GetApp(_ context.Context, appID string) (App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	app, ok := m.apps[appID]
	if !ok {
		return App{}, &Fault{Status: http.StatusNotFound, Code: "app_not_found", Message: "application not found"}
	}
	return app, nil
}

func (m *MemoryStore) GetAppByKeyHash(_ context.Context, keyHash string) (App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if keyHash == "" {
		return App{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_app_key", Message: "invalid application service key"}
	}
	for _, app := range m.apps {
		if app.ServiceKeyHash == keyHash {
			return app, nil
		}
	}
	return App{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_app_key", Message: "invalid application service key"}
}

func (m *MemoryStore) ListApps(_ context.Context) ([]App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]App, 0, len(m.apps))
	for _, app := range m.apps {
		out = append(out, app)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].AppID < out[j].AppID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

func (m *MemoryStore) UpdateApp(_ context.Context, appID string, name *string, enabled *bool, now time.Time) (App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	app, ok := m.apps[appID]
	if !ok {
		return App{}, &Fault{Status: http.StatusNotFound, Code: "app_not_found", Message: "application not found"}
	}
	if name != nil {
		app.Name = *name
	}
	if enabled != nil {
		app.Enabled = *enabled
	}
	app.UpdatedAt = now
	m.apps[appID] = app
	return app, nil
}

func (m *MemoryStore) RotateAppKey(_ context.Context, appID, keyHash, keyPrefix string, now time.Time) (App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	app, ok := m.apps[appID]
	if !ok {
		return App{}, &Fault{Status: http.StatusNotFound, Code: "app_not_found", Message: "application not found"}
	}
	app.ServiceKeyHash = keyHash
	app.ServiceKeyPrefix = keyPrefix
	app.UpdatedAt = now
	m.apps[appID] = app
	return app, nil
}

func (m *MemoryStore) UpsertAppChannel(_ context.Context, ch AppChannel) (AppChannel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.apps[ch.AppID]; !ok {
		return AppChannel{}, &Fault{Status: http.StatusNotFound, Code: "app_not_found", Message: "application not found"}
	}
	ch.PublicConfig = CloneMap(ch.PublicConfig)
	m.channels[channelKey{appID: ch.AppID, channel: ch.Channel}] = ch
	return ch, nil
}

func (m *MemoryStore) GetAppChannel(_ context.Context, appID string, channel Channel) (AppChannel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch, ok := m.channels[channelKey{appID: appID, channel: channel}]
	if !ok {
		return AppChannel{}, &Fault{Status: http.StatusNotFound, Code: "channel_not_found", Message: "channel configuration not found"}
	}
	ch.PublicConfig = CloneMap(ch.PublicConfig)
	return ch, nil
}

func (m *MemoryStore) ListAppChannels(_ context.Context, appID string) ([]AppChannel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []AppChannel{}
	for k, ch := range m.channels {
		if k.appID == appID {
			ch.PublicConfig = CloneMap(ch.PublicConfig)
			out = append(out, ch)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Channel < out[j].Channel })
	return out, nil
}

func (m *MemoryStore) UpsertTemplate(_ context.Context, tpl Template) (Template, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.apps[tpl.AppID]; !ok {
		return Template{}, &Fault{Status: http.StatusNotFound, Code: "app_not_found", Message: "application not found"}
	}
	k := templateKey{appID: tpl.AppID, templateCode: tpl.TemplateCode, channel: tpl.Channel}
	if existing, ok := m.templates[k]; ok {
		tpl.CreatedAt = existing.CreatedAt
	}
	m.templates[k] = tpl
	return tpl, nil
}

func (m *MemoryStore) GetTemplate(_ context.Context, appID, templateCode string, channel Channel) (Template, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tpl, ok := m.templates[templateKey{appID: appID, templateCode: templateCode, channel: channel}]
	if !ok {
		return Template{}, &Fault{Status: http.StatusNotFound, Code: "template_not_found", Message: "template mapping not found"}
	}
	return tpl, nil
}

func (m *MemoryStore) ListTemplates(_ context.Context, appID string) ([]Template, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Template{}
	for _, tpl := range m.templates {
		if tpl.AppID == appID {
			out = append(out, tpl)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TemplateCode == out[j].TemplateCode {
			return out[i].Channel < out[j].Channel
		}
		return out[i].TemplateCode < out[j].TemplateCode
	})
	return out, nil
}

func (m *MemoryStore) DeleteTemplate(_ context.Context, appID, templateCode string, channel Channel) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := templateKey{appID: appID, templateCode: templateCode, channel: channel}
	if _, ok := m.templates[k]; !ok {
		return &Fault{Status: http.StatusNotFound, Code: "template_not_found", Message: "template mapping not found"}
	}
	delete(m.templates, k)
	return nil
}

func (m *MemoryStore) UpsertDevice(_ context.Context, device Device) (Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.apps[device.AppID]; !ok {
		return Device{}, &Fault{Status: http.StatusNotFound, Code: "app_not_found", Message: "application not found"}
	}
	k := deviceKey{appID: device.AppID, deviceID: device.DeviceID, channel: device.Channel}
	if existing, ok := m.devices[k]; ok {
		device.CreatedAt = existing.CreatedAt
	}
	device.Active = true
	device.InvalidReason = ""
	m.devices[k] = device
	return device, nil
}

func (m *MemoryStore) HeartbeatDevice(_ context.Context, appID, userID, deviceID string, now time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	updated := 0
	for k, d := range m.devices {
		if d.AppID == appID && d.UserID == userID && d.DeviceID == deviceID && d.Active {
			d.LastSeenAt = now
			d.UpdatedAt = now
			m.devices[k] = d
			updated++
		}
	}
	return updated, nil
}

func (m *MemoryStore) UnregisterDevice(_ context.Context, appID, userID, deviceID string, now time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	updated := 0
	for k, d := range m.devices {
		if d.AppID == appID && d.UserID == userID && d.DeviceID == deviceID && d.Active {
			d.Active = false
			d.InvalidReason = "user_unregistered"
			d.UpdatedAt = now
			m.devices[k] = d
			updated++
		}
	}
	return updated, nil
}

func (m *MemoryStore) MarkDeviceInvalid(_ context.Context, appID, deviceID string, channel Channel, reason string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := deviceKey{appID: appID, deviceID: deviceID, channel: channel}
	if d, ok := m.devices[k]; ok {
		d.Active = false
		d.InvalidReason = reason
		d.UpdatedAt = now
		m.devices[k] = d
	}
	return nil
}

func (m *MemoryStore) ListTargetDevices(_ context.Context, appID string, userIDs, deviceIDs []string) ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	userSet := make(map[string]bool, len(userIDs))
	for _, u := range userIDs {
		userSet[u] = true
	}
	deviceSet := make(map[string]bool, len(deviceIDs))
	for _, d := range deviceIDs {
		deviceSet[d] = true
	}
	out := []Device{}
	for _, d := range m.devices {
		if d.AppID != appID || !d.Active {
			continue
		}
		if userSet[d.UserID] || deviceSet[d.DeviceID] {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].DeviceID < out[j].DeviceID
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

func (m *MemoryStore) ListDevices(_ context.Context, filter DeviceListFilter) ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	out := []Device{}
	for _, d := range m.devices {
		if filter.AppID != "" && d.AppID != filter.AppID {
			continue
		}
		if filter.UserID != "" && d.UserID != filter.UserID {
			continue
		}
		if filter.DeviceID != "" && d.DeviceID != filter.DeviceID {
			continue
		}
		if filter.ActiveOnly && !d.Active {
			continue
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) HasActivePlatformSince(_ context.Context, appID, userID string, platforms []Platform, since time.Time) (bool, Platform, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pset := make(map[Platform]bool, len(platforms))
	for _, p := range platforms {
		pset[p] = true
	}
	var best Device
	found := false
	for _, d := range m.devices {
		if d.AppID == appID && d.UserID == userID && d.Active && pset[d.Platform] && !d.LastSeenAt.Before(since) {
			if !found || d.LastSeenAt.After(best.LastSeenAt) {
				best = d
				found = true
			}
		}
	}
	if !found {
		return false, "", nil
	}
	return true, best.Platform, nil
}

func (m *MemoryStore) CreateMessageWithDeliveries(_ context.Context, msg Message, deliveries []Delivery) (MessageResponse, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if msg.IdempotencyKey != "" {
		ik := idempotencyKey{appID: msg.AppID, key: msg.IdempotencyKey}
		if existingID, ok := m.idempotency[ik]; ok {
			existing := m.messages[existingID]
			if existing.RequestHash != msg.RequestHash {
				return MessageResponse{}, false, &Fault{
					Status:  http.StatusConflict,
					Code:    "idempotency_conflict",
					Message: "idempotency_key was already used with a different push payload",
				}
			}
			ds := m.deliveriesForMessageLocked(existingID)
			return MessageResponse{Message: existing, Summary: SummarizeDeliveries(ds), Deliveries: ds}, false, nil
		}
		m.idempotency[ik] = msg.MessageID
	}
	msg.TemplateVars = CloneMap(msg.TemplateVars)
	msg.Data = CloneMap(msg.Data)
	m.messages[msg.MessageID] = msg
	outDeliveries := make([]Delivery, len(deliveries))
	for i, d := range deliveries {
		m.deliveries[d.DeliveryID] = d
		outDeliveries[i] = d
	}
	return MessageResponse{
		Message:    msg,
		Summary:    SummarizeDeliveries(outDeliveries),
		Deliveries: outDeliveries,
	}, true, nil
}

func (m *MemoryStore) deliveriesForMessageLocked(messageID string) []Delivery {
	out := []Delivery{}
	for _, d := range m.deliveries {
		if d.MessageID == messageID {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].DeliveryID < out[j].DeliveryID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

func (m *MemoryStore) GetMessage(_ context.Context, messageID string) (Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg, ok := m.messages[messageID]
	if !ok {
		return Message{}, &Fault{Status: http.StatusNotFound, Code: "message_not_found", Message: "push message not found"}
	}
	msg.TemplateVars = CloneMap(msg.TemplateVars)
	msg.Data = CloneMap(msg.Data)
	return msg, nil
}

func (m *MemoryStore) GetMessageWithDeliveries(_ context.Context, messageID string) (MessageResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg, ok := m.messages[messageID]
	if !ok {
		return MessageResponse{}, &Fault{Status: http.StatusNotFound, Code: "message_not_found", Message: "push message not found"}
	}
	msg.TemplateVars = CloneMap(msg.TemplateVars)
	msg.Data = CloneMap(msg.Data)
	ds := m.deliveriesForMessageLocked(messageID)
	return MessageResponse{Message: msg, Summary: SummarizeDeliveries(ds), Deliveries: ds}, nil
}

func (m *MemoryStore) ClaimPendingDeliveries(_ context.Context, now time.Time, limit int) ([]Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit <= 0 {
		limit = 10
	}
	due := []Delivery{}
	for _, d := range m.deliveries {
		if d.Status == DeliveryQueued && !d.NextRetryAt.After(now) {
			due = append(due, d)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if due[i].NextRetryAt.Equal(due[j].NextRetryAt) {
			return due[i].CreatedAt.Before(due[j].CreatedAt)
		}
		return due[i].NextRetryAt.Before(due[j].NextRetryAt)
	})
	if len(due) > limit {
		due = due[:limit]
	}
	claimed := make([]Delivery, len(due))
	for i, d := range due {
		d.Status = DeliverySending
		d.UpdatedAt = now
		m.deliveries[d.DeliveryID] = d
		if dev, ok := m.devices[deviceKey{appID: d.AppID, deviceID: d.DeviceID, channel: d.Channel}]; ok && dev.UserID == d.UserID && dev.PushToken == d.PushToken && dev.Active {
			d.DeviceLocale = dev.Locale
		}
		claimed[i] = d
	}
	return claimed, nil
}

func (m *MemoryStore) UpdateDeliveryResult(_ context.Context, update DeliveryUpdate) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.deliveries[update.DeliveryID]
	if !ok {
		return nil
	}
	d.Status = update.Status
	d.Attempt = update.Attempt
	d.NextRetryAt = update.NextRetryAt
	d.ProviderMessageID = update.ProviderMessageID
	d.ErrorCode = update.ErrorCode
	d.ErrorSummary = update.ErrorSummary
	d.SuppressedReason = update.SuppressedReason
	d.SentAt = update.SentAt
	d.UpdatedAt = update.UpdatedAt
	m.deliveries[update.DeliveryID] = d
	return nil
}

func (m *MemoryStore) ListDeliveries(_ context.Context, filter DeliveryListFilter) ([]Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	out := []Delivery{}
	for _, d := range m.deliveries {
		if filter.AppID != "" && d.AppID != filter.AppID {
			continue
		}
		if filter.MessageID != "" && d.MessageID != filter.MessageID {
			continue
		}
		if filter.UserID != "" && d.UserID != filter.UserID {
			continue
		}
		if filter.Channel != "" && d.Channel != filter.Channel {
			continue
		}
		if filter.Status != "" && d.Status != filter.Status {
			continue
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].DeliveryID > out[j].DeliveryID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if offset >= len(out) {
		return []Delivery{}, nil
	}
	end := offset + limit
	if end > len(out) {
		end = len(out)
	}
	return out[offset:end], nil
}

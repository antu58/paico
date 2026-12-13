package push

import (
	"context"
	"time"
)

// DeliveryListFilter filters operational delivery log queries.
type DeliveryListFilter struct {
	AppID     string
	MessageID string
	UserID    string
	Channel   Channel
	Status    DeliveryStatus
	Limit     int
	Offset    int
}

// DeviceListFilter filters device lookup queries.
type DeviceListFilter struct {
	AppID      string
	UserID     string
	DeviceID   string
	ActiveOnly bool
	Limit      int
}

// DeliveryUpdate records the result of a delivery attempt.
type DeliveryUpdate struct {
	DeliveryID        string
	Status            DeliveryStatus
	Attempt           int
	NextRetryAt       time.Time
	ProviderMessageID string
	ErrorCode         string
	ErrorSummary      string
	SuppressedReason  string
	SentAt            *time.Time
	UpdatedAt         time.Time
}

// Store abstracts persistence for PostgreSQL (production) and in-memory (dev/tests).
type Store interface {
	Backend() string
	Ping(ctx context.Context) error
	Close() error

	// Apps
	CreateApp(ctx context.Context, app App) (App, error)
	GetApp(ctx context.Context, appID string) (App, error)
	GetAppByKeyHash(ctx context.Context, keyHash string) (App, error)
	ListApps(ctx context.Context) ([]App, error)
	UpdateApp(ctx context.Context, appID string, name *string, enabled *bool, now time.Time) (App, error)
	RotateAppKey(ctx context.Context, appID, keyHash, keyPrefix string, now time.Time) (App, error)

	// Channels
	UpsertAppChannel(ctx context.Context, ch AppChannel) (AppChannel, error)
	GetAppChannel(ctx context.Context, appID string, channel Channel) (AppChannel, error)
	ListAppChannels(ctx context.Context, appID string) ([]AppChannel, error)

	// Templates
	UpsertTemplate(ctx context.Context, tpl Template) (Template, error)
	GetTemplate(ctx context.Context, appID, templateCode string, channel Channel) (Template, error)
	ListTemplates(ctx context.Context, appID string) ([]Template, error)
	DeleteTemplate(ctx context.Context, appID, templateCode string, channel Channel) error

	// Devices
	UpsertDevice(ctx context.Context, device Device) (Device, error)
	HeartbeatDevice(ctx context.Context, appID, userID, deviceID string, now time.Time) (int, error)
	UnregisterDevice(ctx context.Context, appID, userID, deviceID string, now time.Time) (int, error)
	MarkDeviceInvalid(ctx context.Context, appID, deviceID string, channel Channel, reason string, now time.Time) error
	ListTargetDevices(ctx context.Context, appID string, userIDs, deviceIDs []string) ([]Device, error)
	ListDevices(ctx context.Context, filter DeviceListFilter) ([]Device, error)
	HasActivePlatformSince(ctx context.Context, appID, userID string, platforms []Platform, since time.Time) (bool, Platform, error)

	// Messages & Deliveries
	CreateMessageWithDeliveries(ctx context.Context, msg Message, deliveries []Delivery) (MessageResponse, bool, error)
	GetMessageWithDeliveries(ctx context.Context, messageID string) (MessageResponse, error)
	ClaimPendingDeliveries(ctx context.Context, now time.Time, limit int) ([]Delivery, error)
	GetMessage(ctx context.Context, messageID string) (Message, error)
	UpdateDeliveryResult(ctx context.Context, update DeliveryUpdate) error
	ListDeliveries(ctx context.Context, filter DeliveryListFilter) ([]Delivery, error)
}

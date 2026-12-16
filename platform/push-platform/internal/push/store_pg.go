package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/antu58/paico/platform/push-platform/migrations"
)

const pgIdempotencyAdvisoryLock int64 = 734928106312

// PGStore is the production PostgreSQL-backed Store supporting multi-instance
// deployments with transactional idempotency and FOR UPDATE SKIP LOCKED claiming.
type PGStore struct {
	pool *pgxpool.Pool
}

// MigrateUp applies the idempotent PostgreSQL baseline schema migration.
func MigrateUp(ctx context.Context, dsn string) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres for migration: %w", err)
	}
	defer pool.Close()
	return migratePoolUp(ctx, pool)
}

// MigrateDown drops all push-platform tables. Intended for testing and explicit teardown.
func MigrateDown(ctx context.Context, dsn string) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres for rollback: %w", err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, migrations.InitDownSQL); err != nil {
		return fmt.Errorf("apply down migration: %w", err)
	}
	return nil
}

func migratePoolUp(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, migrations.InitUpSQL); err != nil {
		return fmt.Errorf("apply up migration: %w", err)
	}
	return nil
}

// OpenPGStore connects to PostgreSQL, verifies connectivity, optionally applies
// idempotent migrations, and returns a PGStore.
func OpenPGStore(ctx context.Context, dsn string, autoMigrate bool) (*PGStore, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("PUSH_DATABASE_URL is required for postgres store")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse PUSH_DATABASE_URL: %w", err)
	}
	if cfg.MaxConns == 0 || cfg.MaxConns < 16 {
		cfg.MaxConns = 32
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect postgres: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	if autoMigrate {
		migCtx, migCancel := context.WithTimeout(ctx, 30*time.Second)
		defer migCancel()
		if err := migratePoolUp(migCtx, pool); err != nil {
			pool.Close()
			return nil, err
		}
	}
	return &PGStore{pool: pool}, nil
}

func (p *PGStore) Backend() string { return "postgres" }

func (p *PGStore) Ping(ctx context.Context) error {
	pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return p.pool.Ping(pingCtx)
}

func (p *PGStore) Close() error {
	p.pool.Close()
	return nil
}

func isPGUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func isPGForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// --- Apps ---

func (p *PGStore) CreateApp(ctx context.Context, app App) (App, error) {
	err := p.pool.QueryRow(ctx, `
		INSERT INTO push_apps (app_id, name, enabled, service_key_hash, service_key_prefix, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING app_id, name, enabled, service_key_hash, service_key_prefix, created_at, updated_at`,
		app.AppID, app.Name, app.Enabled, app.ServiceKeyHash, app.ServiceKeyPrefix, app.CreatedAt, app.UpdatedAt,
	).Scan(&app.AppID, &app.Name, &app.Enabled, &app.ServiceKeyHash, &app.ServiceKeyPrefix, &app.CreatedAt, &app.UpdatedAt)
	if err != nil {
		if isPGUniqueViolation(err) {
			return App{}, &Fault{Status: http.StatusConflict, Code: "app_exists", Message: "application already exists"}
		}
		return App{}, err
	}
	return app, nil
}

func (p *PGStore) GetApp(ctx context.Context, appID string) (App, error) {
	var app App
	err := p.pool.QueryRow(ctx, `
		SELECT app_id, name, enabled, service_key_hash, service_key_prefix, created_at, updated_at
		FROM push_apps WHERE app_id = $1`, appID,
	).Scan(&app.AppID, &app.Name, &app.Enabled, &app.ServiceKeyHash, &app.ServiceKeyPrefix, &app.CreatedAt, &app.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, &Fault{Status: http.StatusNotFound, Code: "app_not_found", Message: "application not found"}
	}
	return app, err
}

func (p *PGStore) GetAppByKeyHash(ctx context.Context, keyHash string) (App, error) {
	var app App
	err := p.pool.QueryRow(ctx, `
		SELECT app_id, name, enabled, service_key_hash, service_key_prefix, created_at, updated_at
		FROM push_apps WHERE service_key_hash = $1 AND service_key_hash <> ''`, keyHash,
	).Scan(&app.AppID, &app.Name, &app.Enabled, &app.ServiceKeyHash, &app.ServiceKeyPrefix, &app.CreatedAt, &app.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_app_key", Message: "invalid application service key"}
	}
	return app, err
}

func (p *PGStore) ListApps(ctx context.Context) ([]App, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT app_id, name, enabled, service_key_hash, service_key_prefix, created_at, updated_at
		FROM push_apps ORDER BY created_at ASC, app_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	apps := []App{}
	for rows.Next() {
		var app App
		if err := rows.Scan(&app.AppID, &app.Name, &app.Enabled, &app.ServiceKeyHash, &app.ServiceKeyPrefix, &app.CreatedAt, &app.UpdatedAt); err != nil {
			return nil, err
		}
		apps = append(apps, app)
	}
	return apps, rows.Err()
}

func (p *PGStore) UpdateApp(ctx context.Context, appID string, name *string, enabled *bool, now time.Time) (App, error) {
	app, err := p.GetApp(ctx, appID)
	if err != nil {
		return App{}, err
	}
	if name != nil {
		app.Name = *name
	}
	if enabled != nil {
		app.Enabled = *enabled
	}
	app.UpdatedAt = now
	err = p.pool.QueryRow(ctx, `
		UPDATE push_apps SET name = $2, enabled = $3, updated_at = $4
		WHERE app_id = $1
		RETURNING app_id, name, enabled, service_key_hash, service_key_prefix, created_at, updated_at`,
		appID, app.Name, app.Enabled, app.UpdatedAt,
	).Scan(&app.AppID, &app.Name, &app.Enabled, &app.ServiceKeyHash, &app.ServiceKeyPrefix, &app.CreatedAt, &app.UpdatedAt)
	return app, err
}

func (p *PGStore) RotateAppKey(ctx context.Context, appID, keyHash, keyPrefix string, now time.Time) (App, error) {
	var app App
	err := p.pool.QueryRow(ctx, `
		UPDATE push_apps SET service_key_hash = $2, service_key_prefix = $3, updated_at = $4
		WHERE app_id = $1
		RETURNING app_id, name, enabled, service_key_hash, service_key_prefix, created_at, updated_at`,
		appID, keyHash, keyPrefix, now,
	).Scan(&app.AppID, &app.Name, &app.Enabled, &app.ServiceKeyHash, &app.ServiceKeyPrefix, &app.CreatedAt, &app.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, &Fault{Status: http.StatusNotFound, Code: "app_not_found", Message: "application not found"}
	}
	return app, err
}

// --- Channels ---

func (p *PGStore) UpsertAppChannel(ctx context.Context, ch AppChannel) (AppChannel, error) {
	pubBytes, err := json.Marshal(CloneMap(ch.PublicConfig))
	if err != nil {
		return AppChannel{}, err
	}
	var outPub []byte
	var chName string
	err = p.pool.QueryRow(ctx, `
		INSERT INTO push_app_channels (app_id, channel, enabled, environment, public_config_json, encrypted_credentials, credentials_configured, updated_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8)
		ON CONFLICT (app_id, channel) DO UPDATE SET
			enabled = EXCLUDED.enabled,
			environment = EXCLUDED.environment,
			public_config_json = EXCLUDED.public_config_json,
			encrypted_credentials = EXCLUDED.encrypted_credentials,
			credentials_configured = EXCLUDED.credentials_configured,
			updated_at = EXCLUDED.updated_at
		RETURNING app_id, channel, enabled, environment, public_config_json, encrypted_credentials, credentials_configured, updated_at`,
		ch.AppID, string(ch.Channel), ch.Enabled, ch.Environment, string(pubBytes), ch.EncryptedCredentials, ch.CredentialsConfigured, ch.UpdatedAt,
	).Scan(&ch.AppID, &chName, &ch.Enabled, &ch.Environment, &outPub, &ch.EncryptedCredentials, &ch.CredentialsConfigured, &ch.UpdatedAt)
	if err != nil {
		if isPGForeignKeyViolation(err) {
			return AppChannel{}, &Fault{Status: http.StatusNotFound, Code: "app_not_found", Message: "application not found"}
		}
		return AppChannel{}, err
	}
	ch.Channel = Channel(chName)
	ch.PublicConfig = map[string]any{}
	_ = json.Unmarshal(outPub, &ch.PublicConfig)
	return ch, nil
}

func (p *PGStore) GetAppChannel(ctx context.Context, appID string, channel Channel) (AppChannel, error) {
	var ch AppChannel
	var chName string
	var outPub []byte
	err := p.pool.QueryRow(ctx, `
		SELECT app_id, channel, enabled, environment, public_config_json, encrypted_credentials, credentials_configured, updated_at
		FROM push_app_channels WHERE app_id = $1 AND channel = $2`, appID, string(channel),
	).Scan(&ch.AppID, &chName, &ch.Enabled, &ch.Environment, &outPub, &ch.EncryptedCredentials, &ch.CredentialsConfigured, &ch.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AppChannel{}, &Fault{Status: http.StatusNotFound, Code: "channel_not_found", Message: "channel configuration not found"}
	}
	if err != nil {
		return AppChannel{}, err
	}
	ch.Channel = Channel(chName)
	ch.PublicConfig = map[string]any{}
	_ = json.Unmarshal(outPub, &ch.PublicConfig)
	return ch, nil
}

func (p *PGStore) ListAppChannels(ctx context.Context, appID string) ([]AppChannel, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT app_id, channel, enabled, environment, public_config_json, encrypted_credentials, credentials_configured, updated_at
		FROM push_app_channels WHERE app_id = $1 ORDER BY channel ASC`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AppChannel{}
	for rows.Next() {
		var ch AppChannel
		var chName string
		var outPub []byte
		if err := rows.Scan(&ch.AppID, &chName, &ch.Enabled, &ch.Environment, &outPub, &ch.EncryptedCredentials, &ch.CredentialsConfigured, &ch.UpdatedAt); err != nil {
			return nil, err
		}
		ch.Channel = Channel(chName)
		ch.PublicConfig = map[string]any{}
		_ = json.Unmarshal(outPub, &ch.PublicConfig)
		out = append(out, ch)
	}
	return out, rows.Err()
}

// --- Templates ---

func (p *PGStore) UpsertTemplate(ctx context.Context, tpl Template) (Template, error) {
	var chName string
	err := p.pool.QueryRow(ctx, `
		INSERT INTO push_templates (app_id, template_code, channel, external_template_id, channel_id, description, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (app_id, template_code, channel) DO UPDATE SET
			external_template_id = EXCLUDED.external_template_id,
			channel_id = EXCLUDED.channel_id,
			description = EXCLUDED.description,
			updated_at = EXCLUDED.updated_at
		RETURNING app_id, template_code, channel, external_template_id, channel_id, description, created_at, updated_at`,
		tpl.AppID, tpl.TemplateCode, string(tpl.Channel), tpl.ExternalTemplateID, tpl.ChannelID, tpl.Description, tpl.CreatedAt, tpl.UpdatedAt,
	).Scan(&tpl.AppID, &tpl.TemplateCode, &chName, &tpl.ExternalTemplateID, &tpl.ChannelID, &tpl.Description, &tpl.CreatedAt, &tpl.UpdatedAt)
	if err != nil {
		if isPGForeignKeyViolation(err) {
			return Template{}, &Fault{Status: http.StatusNotFound, Code: "app_not_found", Message: "application not found"}
		}
		return Template{}, err
	}
	tpl.Channel = Channel(chName)
	return tpl, nil
}

func (p *PGStore) GetTemplate(ctx context.Context, appID, templateCode string, channel Channel) (Template, error) {
	var tpl Template
	var chName string
	err := p.pool.QueryRow(ctx, `
		SELECT app_id, template_code, channel, external_template_id, channel_id, description, created_at, updated_at
		FROM push_templates WHERE app_id = $1 AND template_code = $2 AND channel = $3`,
		appID, templateCode, string(channel),
	).Scan(&tpl.AppID, &tpl.TemplateCode, &chName, &tpl.ExternalTemplateID, &tpl.ChannelID, &tpl.Description, &tpl.CreatedAt, &tpl.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Template{}, &Fault{Status: http.StatusNotFound, Code: "template_not_found", Message: "template mapping not found"}
	}
	tpl.Channel = Channel(chName)
	return tpl, err
}

func (p *PGStore) ListTemplates(ctx context.Context, appID string) ([]Template, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT app_id, template_code, channel, external_template_id, channel_id, description, created_at, updated_at
		FROM push_templates WHERE app_id = $1 ORDER BY template_code ASC, channel ASC`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Template{}
	for rows.Next() {
		var tpl Template
		var chName string
		if err := rows.Scan(&tpl.AppID, &tpl.TemplateCode, &chName, &tpl.ExternalTemplateID, &tpl.ChannelID, &tpl.Description, &tpl.CreatedAt, &tpl.UpdatedAt); err != nil {
			return nil, err
		}
		tpl.Channel = Channel(chName)
		out = append(out, tpl)
	}
	return out, rows.Err()
}

func (p *PGStore) DeleteTemplate(ctx context.Context, appID, templateCode string, channel Channel) error {
	tag, err := p.pool.Exec(ctx, `
		DELETE FROM push_templates WHERE app_id = $1 AND template_code = $2 AND channel = $3`,
		appID, templateCode, string(channel),
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return &Fault{Status: http.StatusNotFound, Code: "template_not_found", Message: "template mapping not found"}
	}
	return nil
}

// --- Devices ---

func (p *PGStore) UpsertDevice(ctx context.Context, device Device) (Device, error) {
	var platform, vendor, channel string
	err := p.pool.QueryRow(ctx, `
		INSERT INTO push_devices (
			app_id, device_id, channel, user_id, platform, vendor, push_token, sandbox,
			app_version, locale, active, last_seen_at, invalid_reason, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, TRUE, $11, '', $12, $13)
		ON CONFLICT (app_id, device_id, channel) DO UPDATE SET
			user_id = EXCLUDED.user_id,
			platform = EXCLUDED.platform,
			vendor = EXCLUDED.vendor,
			push_token = EXCLUDED.push_token,
			sandbox = EXCLUDED.sandbox,
			app_version = EXCLUDED.app_version,
			locale = EXCLUDED.locale,
			active = TRUE,
			last_seen_at = EXCLUDED.last_seen_at,
			invalid_reason = '',
			updated_at = EXCLUDED.updated_at
		RETURNING app_id, device_id, channel, user_id, platform, vendor, push_token, sandbox,
			app_version, locale, active, last_seen_at, invalid_reason, created_at, updated_at`,
		device.AppID, device.DeviceID, string(device.Channel), device.UserID,
		string(device.Platform), string(device.Vendor), device.PushToken, device.Sandbox,
		device.AppVersion, device.Locale, device.LastSeenAt, device.CreatedAt, device.UpdatedAt,
	).Scan(
		&device.AppID, &device.DeviceID, &channel, &device.UserID, &platform, &vendor,
		&device.PushToken, &device.Sandbox, &device.AppVersion, &device.Locale,
		&device.Active, &device.LastSeenAt, &device.InvalidReason, &device.CreatedAt, &device.UpdatedAt,
	)
	if err != nil {
		if isPGForeignKeyViolation(err) {
			return Device{}, &Fault{Status: http.StatusNotFound, Code: "app_not_found", Message: "application not found"}
		}
		return Device{}, err
	}
	device.Platform = Platform(platform)
	device.Vendor = Vendor(vendor)
	device.Channel = Channel(channel)
	return device, nil
}

func (p *PGStore) HeartbeatDevice(ctx context.Context, appID, userID, deviceID string, now time.Time) (int, error) {
	tag, err := p.pool.Exec(ctx, `
		UPDATE push_devices SET last_seen_at = $4, updated_at = $4
		WHERE app_id = $1 AND user_id = $2 AND device_id = $3 AND active = TRUE`,
		appID, userID, deviceID, now,
	)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (p *PGStore) UnregisterDevice(ctx context.Context, appID, userID, deviceID string, now time.Time) (int, error) {
	tag, err := p.pool.Exec(ctx, `
		UPDATE push_devices SET active = FALSE, invalid_reason = 'user_unregistered', updated_at = $4
		WHERE app_id = $1 AND user_id = $2 AND device_id = $3 AND active = TRUE`,
		appID, userID, deviceID, now,
	)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (p *PGStore) MarkDeviceInvalid(ctx context.Context, appID, deviceID string, channel Channel, reason string, now time.Time) error {
	_, err := p.pool.Exec(ctx, `
		UPDATE push_devices SET active = FALSE, invalid_reason = $4, updated_at = $5
		WHERE app_id = $1 AND device_id = $2 AND channel = $3`,
		appID, deviceID, string(channel), reason, now,
	)
	return err
}

func (p *PGStore) ListTargetDevices(ctx context.Context, appID string, userIDs, deviceIDs []string) ([]Device, error) {
	var rows pgx.Rows
	var err error
	switch {
	case len(userIDs) > 0 && len(deviceIDs) > 0:
		rows, err = p.pool.Query(ctx, `
			SELECT app_id, device_id, channel, user_id, platform, vendor, push_token, sandbox,
				app_version, locale, active, last_seen_at, invalid_reason, created_at, updated_at
			FROM push_devices
			WHERE app_id = $1 AND active = TRUE AND (user_id = ANY($2) OR device_id = ANY($3))
			ORDER BY updated_at DESC, device_id ASC`,
			appID, userIDs, deviceIDs,
		)
	case len(userIDs) > 0:
		rows, err = p.pool.Query(ctx, `
			SELECT app_id, device_id, channel, user_id, platform, vendor, push_token, sandbox,
				app_version, locale, active, last_seen_at, invalid_reason, created_at, updated_at
			FROM push_devices
			WHERE app_id = $1 AND active = TRUE AND user_id = ANY($2)
			ORDER BY updated_at DESC, device_id ASC`,
			appID, userIDs,
		)
	case len(deviceIDs) > 0:
		rows, err = p.pool.Query(ctx, `
			SELECT app_id, device_id, channel, user_id, platform, vendor, push_token, sandbox,
				app_version, locale, active, last_seen_at, invalid_reason, created_at, updated_at
			FROM push_devices
			WHERE app_id = $1 AND active = TRUE AND device_id = ANY($2)
			ORDER BY updated_at DESC, device_id ASC`,
			appID, deviceIDs,
		)
	default:
		return []Device{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDevices(rows)
}

func (p *PGStore) ListDevices(ctx context.Context, filter DeviceListFilter) ([]Device, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	clauses := []string{"1=1"}
	args := []any{}
	argIdx := 1
	if filter.AppID != "" {
		clauses = append(clauses, fmt.Sprintf("app_id = $%d", argIdx))
		args = append(args, filter.AppID)
		argIdx++
	}
	if filter.UserID != "" {
		clauses = append(clauses, fmt.Sprintf("user_id = $%d", argIdx))
		args = append(args, filter.UserID)
		argIdx++
	}
	if filter.DeviceID != "" {
		clauses = append(clauses, fmt.Sprintf("device_id = $%d", argIdx))
		args = append(args, filter.DeviceID)
		argIdx++
	}
	if filter.ActiveOnly {
		clauses = append(clauses, "active = TRUE")
	}
	args = append(args, limit)
	query := fmt.Sprintf(`
		SELECT app_id, device_id, channel, user_id, platform, vendor, push_token, sandbox,
			app_version, locale, active, last_seen_at, invalid_reason, created_at, updated_at
		FROM push_devices
		WHERE %s
		ORDER BY updated_at DESC
		LIMIT $%d`, strings.Join(clauses, " AND "), argIdx)
	rows, err := p.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDevices(rows)
}

func scanDevices(rows pgx.Rows) ([]Device, error) {
	out := []Device{}
	for rows.Next() {
		var d Device
		var platform, vendor, channel string
		if err := rows.Scan(
			&d.AppID, &d.DeviceID, &channel, &d.UserID, &platform, &vendor,
			&d.PushToken, &d.Sandbox, &d.AppVersion, &d.Locale,
			&d.Active, &d.LastSeenAt, &d.InvalidReason, &d.CreatedAt, &d.UpdatedAt,
		); err != nil {
			return nil, err
		}
		d.Platform = Platform(platform)
		d.Vendor = Vendor(vendor)
		d.Channel = Channel(channel)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (p *PGStore) HasActivePlatformSince(ctx context.Context, appID, userID string, platforms []Platform, since time.Time) (bool, Platform, error) {
	if len(platforms) == 0 {
		return false, "", nil
	}
	pStrs := make([]string, len(platforms))
	for i, pl := range platforms {
		pStrs[i] = string(pl)
	}
	var found string
	err := p.pool.QueryRow(ctx, `
		SELECT platform
		FROM push_devices
		WHERE app_id = $1 AND user_id = $2 AND active = TRUE AND platform = ANY($3) AND last_seen_at >= $4
		ORDER BY last_seen_at DESC
		LIMIT 1`,
		appID, userID, pStrs, since,
	).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	return true, Platform(found), nil
}

// --- Messages & Deliveries ---

func (p *PGStore) CreateMessageWithDeliveries(ctx context.Context, msg Message, deliveries []Delivery) (MessageResponse, bool, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return MessageResponse{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if msg.IdempotencyKey != "" {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", pgIdempotencyAdvisoryLock); err != nil {
			return MessageResponse{}, false, err
		}
		var existingID, existingHash string
		err := tx.QueryRow(ctx, `
			SELECT message_id, request_hash
			FROM push_messages WHERE app_id = $1 AND idempotency_key = $2`,
			msg.AppID, msg.IdempotencyKey,
		).Scan(&existingID, &existingHash)
		if err == nil {
			if existingHash != msg.RequestHash {
				return MessageResponse{}, false, &Fault{
					Status:  http.StatusConflict,
					Code:    "idempotency_conflict",
					Message: "idempotency_key was already used with a different push payload",
				}
			}
			resp, err := loadMessageResponseTx(ctx, tx, existingID)
			if err != nil {
				return MessageResponse{}, false, err
			}
			if err := tx.Commit(ctx); err != nil {
				return MessageResponse{}, false, err
			}
			return resp, false, nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return MessageResponse{}, false, err
		}
	}

	tplVarsBytes, _ := json.Marshal(CloneMap(msg.TemplateVars))
	dataBytes, _ := json.Marshal(CloneMap(msg.Data))
	suppressStrs := make([]string, len(msg.SuppressIfActivePlatforms))
	for i, pl := range msg.SuppressIfActivePlatforms {
		suppressStrs[i] = string(pl)
	}
	targetUsers := msg.TargetUserIDs
	if targetUsers == nil {
		targetUsers = []string{}
	}
	targetDevices := msg.TargetDeviceIDs
	if targetDevices == nil {
		targetDevices = []string{}
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO push_messages (
			message_id, app_id, idempotency_key, request_hash, target_user_ids, target_device_ids,
			title, subtitle, body, template_code, template_vars_json, deep_link, data_json,
			collapse_key, badge, silent, priority, ttl_seconds, expires_at,
			suppress_if_active_platforms, suppress_window_seconds, created_by, created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11::jsonb, $12, $13::jsonb,
			$14, $15, $16, $17, $18, $19,
			$20, $21, $22, $23
		)`,
		msg.MessageID, msg.AppID, msg.IdempotencyKey, msg.RequestHash, targetUsers, targetDevices,
		msg.Title, msg.Subtitle, msg.Body, msg.TemplateCode, string(tplVarsBytes), msg.DeepLink, string(dataBytes),
		msg.CollapseKey, msg.Badge, msg.Silent, string(msg.Priority), msg.TTLSeconds, msg.ExpiresAt,
		suppressStrs, msg.SuppressWindowSeconds, msg.CreatedBy, msg.CreatedAt,
	)
	if err != nil {
		return MessageResponse{}, false, err
	}

	for _, d := range deliveries {
		_, err = tx.Exec(ctx, `
			INSERT INTO push_deliveries (
				delivery_id, message_id, app_id, user_id, device_id, platform, vendor, channel,
				push_token, sandbox, status, attempt, max_attempts, next_retry_at,
				provider_message_id, error_code, error_summary, suppressed_reason,
				created_at, updated_at, sent_at
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7, $8,
				$9, $10, $11, $12, $13, $14,
				$15, $16, $17, $18,
				$19, $20, $21
			)`,
			d.DeliveryID, d.MessageID, d.AppID, d.UserID, d.DeviceID, string(d.Platform), string(d.Vendor), string(d.Channel),
			d.PushToken, d.Sandbox, string(d.Status), d.Attempt, d.MaxAttempts, d.NextRetryAt,
			d.ProviderMessageID, d.ErrorCode, d.ErrorSummary, d.SuppressedReason,
			d.CreatedAt, d.UpdatedAt, d.SentAt,
		)
		if err != nil {
			return MessageResponse{}, false, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return MessageResponse{}, false, err
	}
	if deliveries == nil {
		deliveries = []Delivery{}
	}
	return MessageResponse{
		Message:    msg,
		Summary:    SummarizeDeliveries(deliveries),
		Deliveries: deliveries,
	}, true, nil
}

func (p *PGStore) GetMessage(ctx context.Context, messageID string) (Message, error) {
	return queryMessage(ctx, p.pool, messageID)
}

func (p *PGStore) GetMessageWithDeliveries(ctx context.Context, messageID string) (MessageResponse, error) {
	msg, err := queryMessage(ctx, p.pool, messageID)
	if err != nil {
		return MessageResponse{}, err
	}
	rows, err := p.pool.Query(ctx, `
		SELECT delivery_id, message_id, app_id, user_id, device_id, platform, vendor, channel,
			push_token, sandbox, status, attempt, max_attempts, next_retry_at,
			provider_message_id, error_code, error_summary, suppressed_reason,
			created_at, updated_at, sent_at
		FROM push_deliveries WHERE message_id = $1 ORDER BY created_at ASC, delivery_id ASC`, messageID)
	if err != nil {
		return MessageResponse{}, err
	}
	defer rows.Close()
	deliveries, err := scanDeliveries(rows, false)
	if err != nil {
		return MessageResponse{}, err
	}
	return MessageResponse{
		Message:    msg,
		Summary:    SummarizeDeliveries(deliveries),
		Deliveries: deliveries,
	}, nil
}

func loadMessageResponseTx(ctx context.Context, tx pgx.Tx, messageID string) (MessageResponse, error) {
	msg, err := queryMessage(ctx, tx, messageID)
	if err != nil {
		return MessageResponse{}, err
	}
	rows, err := tx.Query(ctx, `
		SELECT delivery_id, message_id, app_id, user_id, device_id, platform, vendor, channel,
			push_token, sandbox, status, attempt, max_attempts, next_retry_at,
			provider_message_id, error_code, error_summary, suppressed_reason,
			created_at, updated_at, sent_at
		FROM push_deliveries WHERE message_id = $1 ORDER BY created_at ASC, delivery_id ASC`, messageID)
	if err != nil {
		return MessageResponse{}, err
	}
	defer rows.Close()
	deliveries, err := scanDeliveries(rows, false)
	if err != nil {
		return MessageResponse{}, err
	}
	return MessageResponse{
		Message:    msg,
		Summary:    SummarizeDeliveries(deliveries),
		Deliveries: deliveries,
	}, nil
}

type pgQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func queryMessage(ctx context.Context, q pgQuerier, messageID string) (Message, error) {
	var msg Message
	var tplVarsBytes, dataBytes []byte
	var priority string
	var suppressStrs []string
	err := q.QueryRow(ctx, `
		SELECT message_id, app_id, idempotency_key, request_hash, target_user_ids, target_device_ids,
			title, subtitle, body, template_code, template_vars_json, deep_link, data_json,
			collapse_key, badge, silent, priority, ttl_seconds, expires_at,
			suppress_if_active_platforms, suppress_window_seconds, created_by, created_at
		FROM push_messages WHERE message_id = $1`, messageID,
	).Scan(
		&msg.MessageID, &msg.AppID, &msg.IdempotencyKey, &msg.RequestHash, &msg.TargetUserIDs, &msg.TargetDeviceIDs,
		&msg.Title, &msg.Subtitle, &msg.Body, &msg.TemplateCode, &tplVarsBytes, &msg.DeepLink, &dataBytes,
		&msg.CollapseKey, &msg.Badge, &msg.Silent, &priority, &msg.TTLSeconds, &msg.ExpiresAt,
		&suppressStrs, &msg.SuppressWindowSeconds, &msg.CreatedBy, &msg.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, &Fault{Status: http.StatusNotFound, Code: "message_not_found", Message: "push message not found"}
	}
	if err != nil {
		return Message{}, err
	}
	msg.Priority = Priority(priority)
	msg.TemplateVars = map[string]string{}
	_ = json.Unmarshal(tplVarsBytes, &msg.TemplateVars)
	msg.Data = map[string]any{}
	_ = json.Unmarshal(dataBytes, &msg.Data)
	msg.SuppressIfActivePlatforms = make([]Platform, len(suppressStrs))
	for i, s := range suppressStrs {
		msg.SuppressIfActivePlatforms[i] = Platform(s)
	}
	return msg, nil
}

func scanDeliveries(rows pgx.Rows, withLocale bool) ([]Delivery, error) {
	out := []Delivery{}
	for rows.Next() {
		var d Delivery
		var platform, vendor, channel, status string
		fields := []any{
			&d.DeliveryID, &d.MessageID, &d.AppID, &d.UserID, &d.DeviceID, &platform, &vendor, &channel,
			&d.PushToken, &d.Sandbox, &status, &d.Attempt, &d.MaxAttempts, &d.NextRetryAt,
			&d.ProviderMessageID, &d.ErrorCode, &d.ErrorSummary, &d.SuppressedReason,
			&d.CreatedAt, &d.UpdatedAt, &d.SentAt,
		}
		if withLocale {
			fields = append(fields, &d.DeviceLocale)
		}
		if err := rows.Scan(fields...); err != nil {
			return nil, err
		}
		d.Platform = Platform(platform)
		d.Vendor = Vendor(vendor)
		d.Channel = Channel(channel)
		d.Status = DeliveryStatus(status)
		out = append(out, d)
	}
	return out, rows.Err()
}

// ClaimPendingDeliveries atomically claims up to limit due queued deliveries
// using FOR UPDATE SKIP LOCKED so multiple push-service replicas never double-send.
func (p *PGStore) ClaimPendingDeliveries(ctx context.Context, now time.Time, limit int) ([]Delivery, error) {
	if limit <= 0 {
		limit = 10
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		WITH due AS (
			SELECT delivery_id
			FROM push_deliveries
			WHERE status = 'queued' AND next_retry_at <= $1
			ORDER BY next_retry_at ASC, created_at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE push_deliveries d
		SET status = 'sending', updated_at = $1
		FROM due
		WHERE d.delivery_id = due.delivery_id
		RETURNING d.delivery_id, d.message_id, d.app_id, d.user_id, d.device_id, d.platform, d.vendor, d.channel,
			d.push_token, d.sandbox, d.status, d.attempt, d.max_attempts, d.next_retry_at,
			d.provider_message_id, d.error_code, d.error_summary, d.suppressed_reason,
			d.created_at, d.updated_at, d.sent_at,coalesce((SELECT locale FROM push_devices v WHERE (v.app_id,v.user_id,v.device_id,v.channel,v.push_token)=(d.app_id,d.user_id,d.device_id,d.channel,d.push_token) AND v.active),'')`,
		now, limit,
	)
	if err != nil {
		return nil, err
	}
	deliveries, err := scanDeliveries(rows, true)
	rows.Close()
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return deliveries, nil
}

func (p *PGStore) UpdateDeliveryResult(ctx context.Context, update DeliveryUpdate) error {
	_, err := p.pool.Exec(ctx, `
		UPDATE push_deliveries SET
			status = $2,
			attempt = $3,
			next_retry_at = $4,
			provider_message_id = $5,
			error_code = $6,
			error_summary = $7,
			suppressed_reason = $8,
			sent_at = $9,
			updated_at = $10
		WHERE delivery_id = $1`,
		update.DeliveryID, string(update.Status), update.Attempt, update.NextRetryAt,
		update.ProviderMessageID, update.ErrorCode, update.ErrorSummary, update.SuppressedReason,
		update.SentAt, update.UpdatedAt,
	)
	return err
}

func (p *PGStore) ListDeliveries(ctx context.Context, filter DeliveryListFilter) ([]Delivery, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	clauses := []string{"1=1"}
	args := []any{}
	idx := 1
	if filter.AppID != "" {
		clauses = append(clauses, fmt.Sprintf("app_id = $%d", idx))
		args = append(args, filter.AppID)
		idx++
	}
	if filter.MessageID != "" {
		clauses = append(clauses, fmt.Sprintf("message_id = $%d", idx))
		args = append(args, filter.MessageID)
		idx++
	}
	if filter.UserID != "" {
		clauses = append(clauses, fmt.Sprintf("user_id = $%d", idx))
		args = append(args, filter.UserID)
		idx++
	}
	if filter.Channel != "" {
		clauses = append(clauses, fmt.Sprintf("channel = $%d", idx))
		args = append(args, string(filter.Channel))
		idx++
	}
	if filter.Status != "" {
		clauses = append(clauses, fmt.Sprintf("status = $%d", idx))
		args = append(args, string(filter.Status))
		idx++
	}
	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT delivery_id, message_id, app_id, user_id, device_id, platform, vendor, channel,
			push_token, sandbox, status, attempt, max_attempts, next_retry_at,
			provider_message_id, error_code, error_summary, suppressed_reason,
			created_at, updated_at, sent_at
		FROM push_deliveries
		WHERE %s
		ORDER BY created_at DESC, delivery_id DESC
		LIMIT $%d OFFSET $%d`, strings.Join(clauses, " AND "), idx, idx+1)
	rows, err := p.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDeliveries(rows, false)
}

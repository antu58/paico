package main

import (
	"context"
	"encoding/json"
	"log"

	"github.com/antu58/paico/server/internal/connector"
)

// The server owns encrypted storage and event publication. The manager and
// provider drivers see only the enabled IM configurations and these callbacks.
func (a *app) imManager() *connector.Manager {
	a.managerOnce.Do(func() { a.connectorManager = connector.NewManager(a) })
	return a.connectorManager
}

func (a *app) LoadIMConfigs(ctx context.Context) ([]connector.Config, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT c.user_id,c.id,c.bot_id,c.kind,c.app_id,c.secret_ciphertext,c.config FROM connectors c
 JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.bot_id) JOIN users u ON u.id=c.user_id AND u.deleted_at IS NULL WHERE c.enabled AND c.kind IN ('feishu','wechat') AND b.deleted_at IS NULL AND b.deleting_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var configs []connector.Config
	for rows.Next() {
		var c connector.Config
		var secret string
		var raw []byte
		if err := rows.Scan(&c.UserID, &c.ID, &c.BotID, &c.Kind, &c.AppID, &secret, &raw); err != nil {
			return nil, err
		}
		var settings connectorSettings
		if err := json.Unmarshal(raw, &settings); err != nil {
			return nil, err
		}
		c.AllowedSenders = settings.AllowedSenders
		c.Secret, _ = a.connectorClear(secret)
		configs = append(configs, c)
	}
	return configs, rows.Err()
}

func (a *app) ReportIMState(ctx context.Context, c connector.Config, status string) {
	_, err := a.db.ExecContext(ctx, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
 SELECT 'connector.updated',user_id,'connector',id,jsonb_build_object('status',$4::text,'bot_id',bot_id)
 FROM connectors WHERE user_id=$1 AND id=$2 AND app_id=$3`, c.UserID, c.ID, c.AppID, status)
	if err != nil && ctx.Err() == nil {
		log.Print("connector state notification failed")
	}
}

func (a *app) testIM(ctx context.Context, c connectorRow) connectorTestResult {
	secret, ok := a.connectorClear(c.Encrypted)
	if !ok || secret == "" {
		return connectorTestResult{Message: "连接器凭据不可用"}
	}
	cfg := connector.Config{UserID: c.UserID, ID: c.ID, BotID: c.BotID, Kind: c.Kind, AppID: c.AppID, Secret: secret, AllowedSenders: c.Settings.AllowedSenders}
	if err := a.imManager().Test(ctx, cfg); err != nil {
		return connectorTestResult{Message: "平台连接或认证失败"}
	}
	return connectorTestResult{OK: true, Message: "平台认证成功"}
}

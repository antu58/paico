package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	im "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

type feishu struct {
	config  Config
	baseURL string
	client  *lark.Client
}

// SDK diagnostics can contain complete inbound text, identifiers or credentials.
// The manager reports sanitized lifecycle states to the host instead.
type sdkLogger struct{}

func (sdkLogger) Debug(context.Context, ...any) {}
func (sdkLogger) Info(context.Context, ...any)  {}
func (sdkLogger) Warn(context.Context, ...any)  {}
func (sdkLogger) Error(context.Context, ...any) {}

func newFeishu(c Config, base string) *feishu {
	client := lark.NewClient(c.AppID, c.Secret, lark.WithOpenBaseUrl(base), lark.WithReqTimeout(10*time.Second), lark.WithLogger(sdkLogger{}), lark.WithLogLevel(larkcore.LogLevelError))
	return &feishu{config: c, baseURL: base, client: client}
}
func stringValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (f *feishu) run(ctx context.Context, set func(string), submit func(context.Context, Inbound) error) error {
	handler := dispatcher.NewEventDispatcher("", "").OnP2MessageReceiveV1(func(ctx context.Context, e *im.P2MessageReceiveV1) error {
		if e == nil || e.Event == nil || e.Event.Message == nil || e.Event.Sender == nil || e.Event.Sender.SenderId == nil {
			return nil
		}
		if e.EventV2Base != nil && e.EventV2Base.Header != nil && e.EventV2Base.Header.AppID != "" && e.EventV2Base.Header.AppID != f.config.AppID {
			return nil
		}
		m, s := e.Event.Message, e.Event.Sender
		if stringValue(s.SenderType) != "user" || stringValue(m.MessageType) != "text" {
			return nil
		}
		var content struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(stringValue(m.Content)), &content) != nil {
			return nil
		}
		// A group command can follow the leading bot mention.
		for _, mention := range m.Mentions {
			if mention != nil && stringValue(mention.MentionedType) == "bot" {
				content.Text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(content.Text), stringValue(mention.Key)))
			}
		}
		var sentAt time.Time
		if ms, err := strconv.ParseInt(stringValue(m.CreateTime), 10, 64); err == nil && ms > 0 {
			sentAt = time.UnixMilli(ms)
		}
		return submit(ctx, Inbound{SentAt: sentAt, ChatID: stringValue(m.ChatId), ChatType: stringValue(m.ChatType), MessageID: stringValue(m.MessageId), ReplyID: stringValue(m.MessageId), SenderID: stringValue(s.SenderId.UserId), SenderOpenID: stringValue(s.SenderId.OpenId), Text: content.Text})
	})
	handler.InitConfig(larkevent.WithLogger(sdkLogger{}))
	ws := larkws.NewClient(f.config.AppID, f.config.Secret,
		larkws.WithDomain(f.baseURL), larkws.WithEventHandler(handler),
		larkws.WithLogger(sdkLogger{}), larkws.WithLogLevel(larkcore.LogLevelError),
		larkws.WithOnReady(func() { set("connected") }),
		larkws.WithOnReconnected(func() { set("connected") }),
		larkws.WithOnReconnecting(func() { set("reconnecting") }),
		larkws.WithOnDisconnected(func() { set("disconnected") }),
	)
	err := ws.Start(ctx)
	var clientErr *larkws.ClientError
	if errors.As(err, &clientErr) {
		return errCredentials
	}
	return errDisconnected
}

func (f *feishu) send(ctx context.Context, d Delivery) error {
	content, _ := json.Marshal(map[string]string{"text": d.Text})
	id := uuid.NewString()
	if d.DeliveryID != "" {
		id = uuid.NewSHA1(uuid.NameSpaceOID, []byte(d.DeliveryID)).String()
	}
	if d.ReplyID != "" {
		body := im.NewReplyMessageReqBodyBuilder().MsgType("text").Content(string(content)).Uuid(id).Build()
		resp, err := f.client.Im.V1.Message.Reply(ctx, im.NewReplyMessageReqBuilder().MessageId(d.ReplyID).Body(body).Build())
		if err != nil || resp == nil || !resp.Success() {
			return errDelivery
		}
		return nil
	}
	body := im.NewCreateMessageReqBodyBuilder().MsgType("text").Content(string(content)).Uuid(id).ReceiveId(d.ChatID).Build()
	resp, err := f.client.Im.V1.Message.Create(ctx, im.NewCreateMessageReqBuilder().ReceiveIdType("chat_id").Body(body).Build())
	if err != nil || resp == nil || !resp.Success() {
		return errDelivery
	}
	return nil
}

func (f *feishu) test(ctx context.Context) error {
	// Check the credentials directly. A token cached by the SDK can outlive a
	// change to the application's secret.
	body, _ := json.Marshal(map[string]string{"app_id": f.config.AppID, "app_secret": f.config.Secret})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.baseURL+"/open-apis/auth/v3/tenant_access_token/internal", bytes.NewReader(body))
	if err != nil {
		return errDisconnected
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return errDisconnected
	}
	defer resp.Body.Close()
	var result struct {
		Code  *int   `json:"code"`
		Token string `json:"tenant_access_token"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result) != nil || result.Code == nil {
		return errDisconnected
	}
	if *result.Code != 0 || result.Token == "" {
		return errCredentials
	}
	return nil
}

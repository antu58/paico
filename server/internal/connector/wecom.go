package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// WeCom's application heartbeat has a JSON acknowledgement (no cmd). This
// is separate from RFC 6455 ping/pong, which gorilla handles automatically.
type wecomFrame struct {
	Cmd     string `json:"cmd,omitempty"`
	Headers struct {
		RequestID string `json:"req_id"`
	} `json:"headers"`
	Body json.RawMessage `json:"body,omitempty"`
	Code *int            `json:"errcode,omitempty"`
}

func wecomCommand(cmd, id string, body any) wecomFrame {
	frame := wecomFrame{Cmd: cmd}
	frame.Headers.RequestID = id
	if body != nil {
		frame.Body, _ = json.Marshal(body)
	}
	return frame
}

func requestID(cmd string) string { return cmd + "_" + uuid.NewString() }

type wecom struct {
	config    Config
	endpoint  string
	heartbeat time.Duration
	mu        sync.RWMutex
	live      *wecomSession
}

type wecomSession struct {
	socket  *websocket.Conn
	writeMu sync.Mutex
	mu      sync.Mutex
	waiters map[string]chan int
	done    chan struct{}
}

func (w *wecom) connect(ctx context.Context) (*wecomSession, error) {
	socket, _, err := websocket.DefaultDialer.DialContext(ctx, w.endpoint, nil)
	if err != nil {
		return nil, errDisconnected
	}
	socket.SetReadLimit(1 << 20)
	ok := false
	defer func() {
		if !ok {
			socket.Close()
		}
	}()
	stop := context.AfterFunc(ctx, func() { socket.Close() })
	defer stop()
	s := &wecomSession{socket: socket, waiters: make(map[string]chan int), done: make(chan struct{})}
	id := requestID("aibot_subscribe")
	if err := s.write(ctx, wecomCommand("aibot_subscribe", id, map[string]string{"bot_id": w.config.AppID, "secret": w.config.Secret})); err != nil {
		return nil, err
	}
	socket.SetReadDeadline(time.Now().Add(10 * time.Second))
	var ack wecomFrame
	if socket.ReadJSON(&ack) != nil || ack.Cmd != "" || ack.Headers.RequestID != id || ack.Code == nil {
		return nil, errDisconnected
	}
	if *ack.Code != 0 {
		return nil, errCredentials
	}
	socket.SetReadDeadline(time.Time{})
	ok = true
	return s, nil
}

func (s *wecomSession) write(ctx context.Context, f wecomFrame) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	s.socket.SetWriteDeadline(deadline)
	if err := s.socket.WriteJSON(f); err != nil {
		s.socket.Close()
		return errDisconnected
	}
	return nil
}

type wecomError int

func (code wecomError) Error() string {
	return fmt.Sprintf("WeCom rejected command (errcode %d)", int(code))
}

func (s *wecomSession) request(ctx context.Context, frame wecomFrame) error {
	id := frame.Headers.RequestID
	reply := make(chan int, 1)
	s.mu.Lock()
	if s.waiters[id] != nil {
		s.mu.Unlock()
		return errors.New("connector delivery in progress")
	}
	s.waiters[id] = reply
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.waiters, id); s.mu.Unlock() }()
	if err := s.write(ctx, frame); err != nil {
		return err
	}
	select {
	case code := <-reply:
		if code != 0 {
			return wecomError(code)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return errDisconnected
	}
}

func (w *wecom) run(ctx context.Context, set func(string), submit func(context.Context, Inbound) error) error {
	s, err := w.connect(ctx)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { s.socket.Close() })
	defer stop()
	w.mu.Lock()
	w.live = s
	w.mu.Unlock()
	sessionCtx, cancel := context.WithCancel(ctx)
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(w.heartbeat)
		defer ticker.Stop()
		misses := 0
		for {
			select {
			case <-sessionCtx.Done():
				return
			case <-ticker.C:
				pingCtx, stopPing := context.WithTimeout(sessionCtx, w.heartbeat)
				err := s.request(pingCtx, wecomCommand("ping", requestID("ping"), nil))
				stopPing()
				if err == nil {
					misses = 0
					continue
				}
				misses++
				if misses >= 2 || sessionCtx.Err() != nil {
					s.socket.Close()
					return
				}
			}
		}
	}()
	defer func() {
		cancel()
		close(s.done)
		s.socket.Close()
		<-heartbeatDone
		w.mu.Lock()
		w.live = nil
		w.mu.Unlock()
	}()
	set("connected")
	for {
		var f wecomFrame
		if err := s.socket.ReadJSON(&f); err != nil {
			return errDisconnected
		}
		switch f.Cmd {
		case "", "pong":
			if f.Code == nil {
				continue
			}
			s.mu.Lock()
			if waiter := s.waiters[f.Headers.RequestID]; waiter != nil {
				select {
				case waiter <- *f.Code:
				default:
				}
			}
			s.mu.Unlock()
		case "aibot_msg_callback":
			in, ok := w.message(f)
			if ok {
				// There is no inbound ACK command on this protocol. Hold the
				// frame until the host accepts it, even if storage is restarting.
				for submit(ctx, in) != nil {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(time.Second):
					}
				}
			}
		case "aibot_event_callback":
			var event struct {
				Event struct {
					Type string `json:"eventtype"`
				} `json:"event"`
			}
			if json.Unmarshal(f.Body, &event) == nil && event.Event.Type == "disconnected_event" {
				return errSuperseded
			}
		}
	}
}

func (w *wecom) message(f wecomFrame) (Inbound, bool) {
	var b struct {
		CreateTime int64  `json:"create_time"`
		BotID      string `json:"aibotid"`
		MessageID  string `json:"msgid"`
		ChatID     string `json:"chatid"`
		ChatType   string `json:"chattype"`
		Type       string `json:"msgtype"`
		From       struct {
			UserID string `json:"userid"`
		} `json:"from"`
		Text struct {
			Content string `json:"content"`
		} `json:"text"`
	}
	if json.Unmarshal(f.Body, &b) != nil || b.Type != "text" || (b.BotID != "" && b.BotID != w.config.AppID) {
		return Inbound{}, false
	}
	// Only group callbacks contain a chatid. Proactive sends to a private
	// chat must use the sender's userid as the destination.
	if b.ChatType != "single" && b.ChatType != "group" {
		return Inbound{}, false
	}
	if b.ChatType == "single" {
		b.ChatType, b.ChatID = "p2p", b.From.UserID
	}
	var sentAt time.Time
	if b.CreateTime > 0 {
		sentAt = time.Unix(b.CreateTime, 0)
	}
	return Inbound{SentAt: sentAt, ChatID: b.ChatID, ChatType: b.ChatType, MessageID: b.MessageID, ReplyID: f.Headers.RequestID, SenderID: b.From.UserID, Text: b.Text.Content}, true
}

func (w *wecom) send(ctx context.Context, d Delivery) error {
	w.mu.RLock()
	s := w.live
	w.mu.RUnlock()
	if s == nil {
		return errDisconnected
	}
	// The stream and Markdown payloads are limited to 20,480 UTF-8 bytes.
	// Use the callback for the first part, then the same chat for continuations.
	for part := 0; len(d.Text) > 0; part++ {
		end := min(len(d.Text), 20480)
		if end < len(d.Text) {
			for !utf8.RuneStart(d.Text[end]) {
				end--
			}
		}
		content := d.Text[:end]
		d.Text = d.Text[end:]
		if part == 0 && d.ReplyID != "" {
			streamID := uuid.NewSHA1(uuid.NameSpaceOID, []byte(d.ReplyID)).String()
			body := map[string]any{"msgtype": "stream", "stream": map[string]any{"id": streamID, "finish": true, "content": content}}
			err := s.request(ctx, wecomCommand("aibot_respond_msg", d.ReplyID, body))
			if err == nil {
				continue
			}
			// A durable turn may outlive the original request. Only an explicit
			// expired-context rejection is safe to resend as a fresh message.
			if err != wecomError(846608) && err != wecomError(846604) {
				return err
			}
		}
		body := map[string]any{"chatid": d.ChatID, "msgtype": "markdown", "markdown": map[string]string{"content": content}}
		id := requestID("aibot_send_msg")
		if d.DeliveryID != "" {
			id = "aibot_send_msg_" + uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("%s/%d", d.DeliveryID, part))).String()
		}
		if err := s.request(ctx, wecomCommand("aibot_send_msg", id, body)); err != nil {
			return err
		}
	}
	return nil
}

func (w *wecom) ping(ctx context.Context) error {
	w.mu.RLock()
	s := w.live
	w.mu.RUnlock()
	if s != nil {
		return s.request(ctx, wecomCommand("ping", requestID("ping"), nil))
	}
	return errDisconnected
}

func (w *wecom) test(ctx context.Context) error {
	probe, err := w.connect(ctx)
	if err == nil {
		probe.socket.Close()
	}
	return err
}

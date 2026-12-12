package eventbus

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// Redis uses the RESP2 subset needed for AUTH, PUBLISH and SUBSCRIBE.
// It has no internal retry: a disconnected subscriber closes its stream,
// forcing the caller to reconnect and resynchronize. Passwords never appear
// in errors or on the event channel.
type Redis struct {
	Addr     string
	Password string
	Channel  string
}

func (r Redis) channel() string {
	if r.Channel == "" {
		return "skiff:workspace-events:v1"
	}
	return r.Channel
}

func command(w io.Writer, args ...string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "*%d\r\n", len(args))
	for _, arg := range args {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(arg), arg)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func readRESP(b *bufio.Reader, depth int) (any, error) {
	if depth > 2 {
		return nil, errors.New("unexpected Redis nesting")
	}
	line, err := b.ReadSlice('\n')
	if err != nil {
		return nil, err
	}
	if len(line) < 3 || line[len(line)-2] != '\r' {
		return nil, errors.New("invalid Redis response")
	}
	arg := string(line[1 : len(line)-2])
	switch line[0] {
	case '+':
		return arg, nil
	case '-':
		return nil, errors.New("Redis command rejected")
	case ':':
		return strconv.ParseInt(arg, 10, 64)
	case '$', '*':
		n, err := strconv.Atoi(arg)
		if err != nil || n < 0 || n > (1<<20) {
			return nil, errors.New("invalid Redis response length")
		}
		if line[0] == '$' {
			data := make([]byte, n+2)
			if _, err := io.ReadFull(b, data); err != nil {
				return nil, err
			}
			if data[n] != '\r' || data[n+1] != '\n' {
				return nil, errors.New("invalid Redis bulk string")
			}
			return string(data[:n]), nil
		}
		if n > 8 {
			return nil, errors.New("unexpected Redis array")
		}
		out := make([]any, n)
		for i := range out {
			out[i], err = readRESP(b, depth+1)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	default:
		return nil, errors.New("unexpected Redis response")
	}
}

func (r Redis) connect(ctx context.Context) (net.Conn, *bufio.Reader, error) {
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", r.Addr)
	if err != nil {
		return nil, nil, err
	}
	deadline := time.Now().Add(3 * time.Second)
	if t, ok := ctx.Deadline(); ok && t.Before(deadline) {
		deadline = t
	}
	_ = conn.SetDeadline(deadline)
	b := bufio.NewReader(conn)
	if r.Password != "" {
		if err = command(conn, "AUTH", r.Password); err == nil {
			_, err = readRESP(b, 0)
		}
		if err != nil {
			conn.Close()
			return nil, nil, err
		}
	}
	return conn, b, nil
}

func (r Redis) Publish(ctx context.Context, event Event) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	conn, b, err := r.connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := command(conn, "PUBLISH", r.channel(), string(data)); err != nil {
		return err
	}
	_, err = readRESP(b, 0)
	return err
}

func (r Redis) Subscribe(ctx context.Context) (<-chan Event, error) {
	conn, b, err := r.connect(ctx)
	if err != nil {
		return nil, err
	}
	if err = command(conn, "SUBSCRIBE", r.channel()); err != nil {
		conn.Close()
		return nil, err
	}
	response, err := readRESP(b, 0)
	ack, ok := response.([]any)
	if err != nil || !ok || len(ack) != 3 || ack[0] != "subscribe" || ack[1] != r.channel() {
		conn.Close()
		return nil, errors.New("Redis subscription unavailable")
	}
	_ = conn.SetDeadline(time.Time{})
	out := make(chan Event, 256)
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		defer conn.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
				if command(conn, "PING") != nil {
					return
				}
			}
		}
	}()
	go func() {
		defer close(done)
		defer close(out)
		defer conn.Close()
		for {
			_ = conn.SetReadDeadline(time.Now().Add(40 * time.Second))
			value, err := readRESP(b, 0)
			if err != nil {
				return
			}
			frame, ok := value.([]any)
			if !ok || len(frame) != 3 || frame[0] != "message" || frame[1] != r.channel() {
				continue // SUBSCRIBE acknowledgement and PONG are not events.
			}
			data, ok := frame[2].(string)
			var e Event
			if !ok || json.Unmarshal([]byte(data), &e) != nil || e.ID == "" || e.UserID == "" || e.Type == "" {
				continue
			}
			select {
			case out <- e:
			case <-ctx.Done():
				return
			default:
				return
			}
		}
	}()
	return out, nil
}

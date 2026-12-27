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
	"sync"
	"time"
)

// Redis uses the RESP2 subset needed for AUTH, PUBLISH and SUBSCRIBE.
// A publisher owns its socket until acknowledgement. An uncertain write is
// never retried here: the outbox retains the event and its original ID.
// Each subscription has an independent connection and cancellation scope.
// Configure before first use and do not copy a running bus.
type Redis struct {
	Addr     string
	Password string
	Channel  string

	mu     sync.Mutex
	slots  chan struct{}
	idle   []*publisher
	closed bool
}

type publisher struct {
	net.Conn
	reader *bufio.Reader
}

func (r *Redis) channel() string {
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

func (r *Redis) connect(ctx context.Context) (net.Conn, *bufio.Reader, error) {
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", r.Addr)
	if err != nil {
		return nil, nil, err
	}
	deadline := time.Now().Add(3 * time.Second)
	if t, ok := ctx.Deadline(); ok && t.Before(deadline) {
		deadline = t
	}
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return nil, nil, err
	}
	b := bufio.NewReader(conn)
	if r.Password != "" {
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		if err = command(conn, "AUTH", r.Password); err == nil {
			var ack any
			ack, err = readRESP(b, 0)
			if err == nil && ack != "OK" {
				err = errors.New("invalid Redis authentication response")
			}
		}
		if !stop() {
			err = ctx.Err()
		}
		if err != nil {
			conn.Close()
			return nil, nil, err
		}
	}
	return conn, b, nil
}

// Close releases idle publishers. In-flight calls discard their socket on
// return. Subscribers are owned by their individual contexts.
func (r *Redis) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	var err error
	for _, p := range r.idle {
		err = errors.Join(err, p.Close())
	}
	r.idle = nil
	return err
}

func (r *Redis) Publish(caller context.Context, event Event) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(caller, 3*time.Second)
	defer cancel()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return net.ErrClosed
	}
	if r.slots == nil {
		r.slots = make(chan struct{}, 4)
	}
	r.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	}
	// A sibling can release a slot before the caller's cancellation reaches
	// our timeout context. Never start a queued publish in that interval.
	if err := caller.Err(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Hold the lock only while taking or returning an idle socket.
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return net.ErrClosed
	}
	var p *publisher
	if n := len(r.idle); n > 0 {
		p = r.idle[n-1]
		r.idle = r.idle[:n-1]
	}
	r.mu.Unlock()
	if p == nil {
		conn, reader, err := r.connect(ctx)
		if err != nil {
			return err
		}
		p = &publisher{conn, reader}
	}
	stop := context.AfterFunc(ctx, func() { p.Close() })
	deadline, _ := ctx.Deadline()
	if err = p.SetDeadline(deadline); err == nil {
		err = command(p, "PUBLISH", r.channel(), string(data))
	}
	if err == nil {
		var reply any
		reply, err = readRESP(p.reader, 0)
		if receivers, ok := reply.(int64); err == nil && (!ok || receivers < 0) {
			err = errors.New("invalid Redis publication acknowledgement")
		}
	}
	if !stop() {
		// Cancellation owns this socket and must never reach its next user.
		return ctx.Err()
	}
	if err != nil {
		p.Close()
		return err
	}
	r.mu.Lock()
	if r.closed {
		p.Close()
	} else {
		r.idle = append(r.idle, p)
	}
	r.mu.Unlock()
	return nil
}

func (r *Redis) Subscribe(ctx context.Context) (<-chan Event, error) {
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
	if err := conn.SetDeadline(time.Time{}); err != nil {
		conn.Close()
		return nil, err
	}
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
				if conn.SetWriteDeadline(time.Now().Add(3*time.Second)) != nil || command(conn, "PING") != nil {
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
			if conn.SetReadDeadline(time.Now().Add(40*time.Second)) != nil {
				return
			}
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

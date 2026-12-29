package main

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

// Only protocol lines go to the authenticated desktop, never logs or process output.
func (t *tokenSource) output() io.Writer {
	if t.control != nil {
		return t.control
	}
	return os.Stdout
}

type desktopInstance struct {
	PID         int    `json:"pid"`
	Version     string `json:"version"`
	BuildNumber int    `json:"build_number"`
	Hash        string `json:"hash"`
	Binding     string `json:"binding"`
	Profile     string `json:"profile"`
	Address     string `json:"address"`
	Started     int64  `json:"started"`
	Key         string `json:"key"`
}

type desktopControl struct {
	operations atomic.Pointer[deviceOperations]
	workers    atomic.Pointer[connection]
	draining   atomic.Bool
	cancel     context.CancelFunc
	listener   net.Listener
	lock       *os.File
	path       string
	mu         sync.Mutex
	client     net.Conn
}

func listenDesktop(t *tokenSource, cancel context.CancelFunc) (*desktopControl, error) {
	c := t.local
	data := c.desktopData()
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(data)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	lock, err := lockStateFile(root, ".runner.lock")
	if err != nil {
		return nil, err
	}
	ctrl := &desktopControl{cancel: cancel, lock: lock, path: filepath.Join(data, "runner-instance.json")}
	ctrl.listener, err = net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		lock.Close()
		return nil, err
	}
	key := make([]byte, 32)
	rand.Read(key)
	state := desktopInstance{
		PID: os.Getpid(), Version: c.ClientVersion, BuildNumber: c.BuildNumber, Hash: hash(binary),
		Binding: hash([]byte(c.Server + "\x00" + c.UserID + "\x00" + c.NodeID)),
		Profile: hash([]byte(filepath.ToSlash(data))), Address: ctrl.listener.Addr().String(),
		Started: time.Now().UnixMilli(), Key: hex.EncodeToString(key),
	}
	body, _ := json.Marshal(state)
	if err = writePrivateFile(data, ctrl.path, body); err != nil {
		ctrl.close()
		return nil, err
	}
	t.control = ctrl
	go ctrl.serve(t, state.Key, hash(body))
	return ctrl, nil
}

func (c *desktopControl) close() {
	c.listener.Close()
	os.Remove(c.path)
	c.lock.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client != nil {
		c.client.Close()
	}
}

// Both peers prove possession of the per-launch key. Bind both nonces and
// every byte of the instance record before accepting commands or a new token.
func (c *desktopControl) serve(t *tokenSource, key, identity string) {
	slots := make(chan struct{}, 8)
	for {
		conn, err := c.listener.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			conn.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(3 * time.Second))
			r := bufio.NewReader(conn)
			challenge, err := r.ReadSlice('\n')
			if err != nil || len(challenge) != 65 || !validHash.Match(challenge[:64]) {
				return
			}
			nonce := make([]byte, 32)
			rand.Read(nonce)
			salt := hex.EncodeToString(nonce)
			proof := func(role string) string {
				mac := hmac.New(sha256.New, []byte(key))
				io.WriteString(mac, role+identity+string(challenge[:64])+salt)
				return hex.EncodeToString(mac.Sum(nil))
			}
			expected := proof("desktop")
			fmt.Fprintln(conn, salt, proof("runner"))
			reply, err := r.ReadSlice('\n')
			if err != nil || !hmac.Equal(reply, []byte(expected+"\n")) {
				return
			}
			conn.SetDeadline(time.Time{})
			c.mu.Lock()
			if c.client != nil {
				c.client.Close()
			}
			c.client = conn
			c.mu.Unlock()
			c.command("health")
			t.read(r)
			c.mu.Lock()
			if c.client == conn {
				c.client = nil
			}
			c.mu.Unlock()
		}()
	}
}

func (c *desktopControl) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client == nil {
		return 0, net.ErrClosed
	}
	c.client.SetWriteDeadline(time.Now().Add(time.Second))
	n, err := c.client.Write(p)
	if err != nil {
		c.client.Close()
	}
	return n, err
}

type desktopHealth struct {
	Workers    []string `json:"active_worker_ids"`
	Turns      int      `json:"active_turns"`
	Transfers  int      `json:"active_transfers"`
	Draining   bool     `json:"draining"`
	Busy       bool     `json:"busy"`
	Generation string   `json:"generation,omitempty"`
}

func (c *desktopControl) health() desktopHealth {
	h := desktopHealth{Draining: c.draining.Load()}
	if d := c.operations.Load(); d != nil {
		h = d.health(h.Draining)
		if d.config.SelfUpdate {
			h.Generation = d.conn.generation
		}
	} else if w := c.workers.Load(); w != nil {
		h.Workers = w.ActiveWorkerIDs()
		h.Busy = !w.Idle(nil)
	}
	return h
}

func (c *desktopControl) command(action string) {
	switch action {
	case "stop":
		c.cancel()
	case "health":
		b, _ := json.Marshal(c.health())
		fmt.Fprintln(c, "SKIFF_HEALTH", string(b))
	case "drain":
		if c.draining.Swap(true) {
			return
		}
		if d := c.operations.Load(); d != nil {
			c.drain(d)
		} else if !c.health().Busy {
			c.cancel()
		}
	}
}

// Keep the drain request across reconnects, but bind each update fence to
// one generation. Offline work and pending results still count as busy.
func (c *desktopControl) drain(d *deviceOperations) {
	h := d.health(true)
	go func() {
		for d.ctx.Err() == nil {
			interval := 100 * time.Millisecond
			if d.config.SelfUpdate {
				if d.conn.Send(protocol.Message{Type: "update_status", Status: "draining", RequestID: d.conn.generation}) != nil {
					d.conn.Close()
					return
				}
				interval = time.Second
			} else if !h.Busy {
				c.cancel()
				return
			}
			select {
			case <-d.ctx.Done():
				return
			case <-time.After(interval):
			}
			h = d.health(true)
		}
	}()
}

func (c *desktopControl) confirmIdle(id string) {
	if h := c.health(); h.Draining && !h.Busy && h.Generation != "" && h.Generation == id {
		c.cancel()
	}
}

func (d *deviceOperations) dispatch(q *workerQueue, j protocol.Job) {
	d.admission.Lock()
	defer d.admission.Unlock()
	if d.draining {
		d.conn.RejectDispatch(j.ID)
		return
	}
	q.submitDispatch(j, "")
}

func deviceRevoked(err error) bool {
	var e *websocket.CloseError
	return errors.As(err, &e) && e.Code == websocket.ClosePolicyViolation && (e.Text == "DEVICE_REVOKED" || e.Text == "cancelled" || e.Text == "evicted_by_swap" || e.Text == "evicted_after_drain")
}

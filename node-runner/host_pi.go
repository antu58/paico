package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// One immutable managed slot per runner. Never cache account or model readiness.
type piProbe struct {
	sync.Mutex
	path, version string
	file          os.FileInfo
}

func sameFile(a, b os.FileInfo) bool {
	return a == nil && b == nil || a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
func (b *toolbox) probePi(ctx context.Context, e engine) (string, bool, error) {
	p := &b.piProbe
	p.Lock()
	defer p.Unlock()
	file, err := os.Lstat(e.Executable)
	if err != nil || !file.Mode().IsRegular() || !filepath.IsAbs(e.Executable) {
		return "", false, checkFailure("self_test_missing")
	}
	if p.path == e.Executable && sameFile(file, p.file) {
		return p.version, true, nil
	}
	if p.file != nil {
		b.pi.invalidate("", "")
		p.file = nil
	}
	version, err := checkManagedVersion(ctx, e)
	if err != nil || !e.supportsChat(ctx, version) {
		return version, false, err
	}
	current, _ := os.Lstat(e.Executable)
	if !sameFile(file, current) {
		return "", false, checkFailure("self_test_mismatch")
	}
	p.path, p.version, p.file = e.Executable, version, file
	return version, true, nil
}

type piPool struct {
	sync.Mutex
	clients map[*chatProcess]bool
}
type chatProcess struct {
	in                           io.WriteCloser
	frames                       chan []byte
	cancel                       context.CancelFunc
	done                         chan struct{}
	bot, session, user, key, dir string
	profile                      [3]os.FileInfo
	idle                         *time.Timer
	last                         time.Time
	retired                      bool
}

func (p *piPool) invalidate(bot, session string) {
	p.Lock()
	var stopped []*chatProcess
	for c := range p.clients {
		if bot != "" && bot != c.bot || session != "" && session != c.session {
			continue
		}
		// Preferences invalidate reuse. The turn's context owns cancellation
		// on interrupt, deletion, revocation and disconnect.
		if c.idle == nil {
			c.retired = true
			continue
		}
		p.drop(c, false)
		stopped = append(stopped, c)
	}
	p.Unlock()
	for _, c := range stopped {
		<-c.done
	}
}
func (p *piPool) drop(c *chatProcess, graceful bool) {
	delete(p.clients, c)
	if c.idle != nil {
		c.idle.Stop()
	}
	if graceful {
		c.in.Close()
		time.AfterFunc(time.Second, c.cancel)
	} else {
		c.cancel()
	}
}

func (p *piPool) take(cfg config, e engine, d protocol.TurnStartPayload) (*chatProcess, error) {
	if cfg.UserID == "" || d.BotID == "" || d.SessionID == "" {
		return cfg.startChat(e, false)
	}
	if d.Engine != "pi-agent" {
		p.invalidate(d.BotID, d.SessionID)
		return cfg.startChat(e, false)
	}
	// Bind the verified host scope, not model-supplied identity. Start a
	// fresh in-memory RPC session; only the process and static profile stay hot.
	selection := d.TurnEngine
	selection.MessageID = ""
	raw, _ := json.Marshal([]any{cfg.Server, cfg.NodeID, e.Executable, selection, d.Origin, d.MemoryMode, d.AllowedTools})
	key := hash(raw)
	var profile [3]os.FileInfo
	for i, name := range []string{"auth.json", "models.json", "settings.json"} {
		f, err := os.Lstat(filepath.Join(e.home, ".pi", "agent", name))
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		profile[i] = f
	}
	p.Lock()
	defer p.Unlock()
	var oldest *chatProcess
	for c := range p.clients {
		select {
		case <-c.done:
			delete(p.clients, c)
			continue
		default:
		}
		if c.user != cfg.UserID || !slices.EqualFunc(profile[:], c.profile[:], sameFile) {
			p.drop(c, false)
			continue
		}
		if c.bot == d.BotID && c.session == d.SessionID {
			if c.idle == nil {
				if c.key != key {
					c.retired = true
				}
				continue
			}
			if c.key != key {
				p.drop(c, false)
				continue
			}
			if !c.idle.Stop() {
				p.drop(c, true)
				continue
			}
			c.idle = nil
			return c, nil
		}
		if c.idle != nil && (oldest == nil || c.last.Before(oldest.last)) {
			oldest = c
		}
	}
	if len(p.clients) >= 2 {
		if oldest == nil { // Active turns are never evicted.
			return cfg.startChat(e, false)
		}
		p.drop(oldest, true)
	}
	c, err := cfg.startChat(e, true)
	if err != nil {
		return nil, err
	}
	c.bot, c.session, c.user, c.key, c.profile = d.BotID, d.SessionID, cfg.UserID, key, profile
	if p.clients == nil {
		p.clients = make(map[*chatProcess]bool)
	}
	p.clients[c] = true
	return c, nil
}
func (p *piPool) put(c *chatProcess, success bool) {
	p.Lock()
	if !success || c.retired || !p.clients[c] {
		p.drop(c, false)
		p.Unlock()
		<-c.done
		return
	}
	ttl, err := time.ParseDuration(os.Getenv("PAICO_PI_IDLE_TTL"))
	if err != nil || ttl <= 0 {
		ttl = 12 * time.Minute
	}
	c.last = time.Now()
	last := c.last
	c.idle = time.AfterFunc(ttl, func() {
		p.Lock()
		defer p.Unlock()
		if p.clients[c] && c.idle != nil && c.last == last {
			p.drop(c, true)
		}
	})
	p.Unlock()
}

func (c config) startChat(e engine, pooled bool) (*chatProcess, error) {
	dir, err := os.MkdirTemp(c.StateDir, ".pai-")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, c.HostNode, c.HostModule)
	if pooled {
		cmd.Args = append(cmd.Args, "--pi-rpc")
	}
	cmd.Env, cmd.Dir = managedEnv(e), dir
	configureProcess(cmd)
	in, err := cmd.StdinPipe()
	var out io.ReadCloser
	if err == nil {
		out, err = cmd.StdoutPipe()
	}
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		if in != nil {
			in.Close()
		}
		os.RemoveAll(dir)
		return nil, err
	}
	proc := &chatProcess{dir: dir, in: in, cancel: cancel, frames: make(chan []byte), done: make(chan struct{})}
	go func() {
		defer close(proc.done)
		defer os.RemoveAll(dir)
		defer cmd.Wait()
		defer cancel()
		defer close(proc.frames)
		scan := bufio.NewScanner(out)
		scan.Buffer(nil, protocol.MaxHostFrameBytes)
		for scan.Scan() {
			select {
			case proc.frames <- slices.Clone(scan.Bytes()):
			case <-ctx.Done():
				return
			}
		}
	}()
	return proc, nil
}

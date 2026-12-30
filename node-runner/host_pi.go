package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

type piPool struct {
	sync.Mutex
	clients map[*chatProcess]bool
}
type chatProcess struct {
	in                           io.WriteCloser
	frames                       chan []byte
	readErr                      error // Published by closing frames.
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
	if protocol.IsolatedQuestion(d.Origin) || cfg.UserID == "" || d.BotID == "" || d.SessionID == "" {
		return cfg.startChat(e, d, false)
	}
	if d.Engine != "pi-agent" {
		p.invalidate(d.BotID, d.SessionID)
		return cfg.startChat(e, d, false)
	}
	// Bind the verified host scope, not model-supplied identity. Start a
	// fresh in-memory RPC session; only the process and static profile stay hot.
	selection := d.TurnEngine
	selection.MessageID = ""
	raw, _ := json.Marshal([]any{cfg.Server, cfg.NodeID, d.CacheID, e.Executable, selection, d.Origin, d.MemoryMode, d.AllowedTools})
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
			return cfg.startChat(e, d, false)
		}
		p.drop(oldest, true)
	}
	c, err := cfg.startChat(e, d, true)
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

func (c config) sessionEnv(env []string, bot, session, cache string) ([]string, *os.Root, error) {
	if cache == "" {
		return env, nil, nil
	}
	temp, err := c.sessionStore().Directory(bot, session, cache, true, "tmp")
	if err != nil {
		return nil, nil, err
	}
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		env = withEnv(env, key, temp.Name())
	}
	return env, temp, nil
}

func (c config) startChat(e engine, d protocol.TurnStartPayload, pooled bool) (*chatProcess, error) {
	env, temp, err := c.sessionEnv(managedEnv(e), d.BotID, d.SessionID, d.CacheID)
	if err != nil {
		return nil, err
	}
	var dir string
	var release func()
	if temp != nil && runtime.GOOS != "windows" {
		// Never share a process's fixed image filenames, even within one
		// session. Keep generated files until an explicit cleanup.
		name := ".pai-" + rand.Text()
		if err := temp.Mkdir(name, 0700); err != nil {
			temp.Close()
			return nil, err
		}
		dir = filepath.Join(temp.Name(), name)
		release = func() {
			// Keep user-generated files, never the adapter's isolated login profile.
			temp.RemoveAll(filepath.Join(name, "profile"))
			temp.Remove(name)
			temp.Close()
		}
	} else {
		// Windows limits CreateProcessW's working directory. Codex also
		// resolves junctions before opening SQLite, so use a real short path.
		dir, err = os.MkdirTemp(c.StateDir, ".pai-")
		if err != nil {
			if temp != nil {
				temp.Close()
			}
			return nil, err
		}
		release = func() {
			if temp == nil {
				os.RemoveAll(dir)
				return
			}
			defer temp.Close()
			// Keep generated files in the original session, never its login.
			if os.RemoveAll(filepath.Join(dir, "profile")) != nil {
				log.Print("chat cleanup: private profile removal failed")
				return
			}
			if os.Remove(dir) == nil {
				return
			}
			if err := os.Rename(dir, filepath.Join(temp.Name(), filepath.Base(dir))); os.IsNotExist(err) {
				// The cache generation was cleared while this process was idle.
				os.RemoveAll(dir)
			} else if err != nil {
				log.Print("chat cleanup: session cache transfer failed")
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, c.HostNode, c.HostModule)
	if pooled {
		cmd.Args = append(cmd.Args, "--pi-rpc")
	}
	cmd.Env, cmd.Dir = env, dir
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
		release()
		return nil, err
	}
	proc := &chatProcess{dir: dir, in: in, cancel: cancel, frames: make(chan []byte), done: make(chan struct{})}
	go func() {
		defer close(proc.done)
		defer release()
		defer cmd.Wait()
		defer cancel()
		defer close(proc.frames)
		scan := bufio.NewScanner(out)
		// A control byte can become six JSON bytes on the private pipe.
		// The kernel checks the actual Host v1 envelope separately.
		scan.Buffer(nil, 6*protocol.MaxAnswerBytes+protocol.MaxHostFrameBytes)
		for scan.Scan() {
			select {
			case proc.frames <- slices.Clone(scan.Bytes()):
			case <-ctx.Done():
				return
			}
		}
		proc.readErr = scan.Err()
	}()
	return proc, nil
}

func (c config) openPiWeb(ctx context.Context) *host.WebTools {
	return host.OpenWebTools(ctx, c.HostNode, filepath.Join(filepath.Dir(c.HostModule), "web", "managed.mjs"), processProxyEnv(), false)
}

// Launch-time attachment also covers an existing slot and rollback. Never
// install into settings.json or discover extensions from the working tree.
func (c config) piWeb(args, env []string) ([]string, []string) {
	if c.web == nil {
		if len(args) == 0 {
			args = append(piFlags, "--no-tools")
		}
		return args, env
	}
	if len(args) == 0 {
		args = append(piFlags, "--tools", "web_search,fetch_content")
	} else if i := slices.Index(args, "--tools"); i >= 0 {
		args[i+1] += ",web_search,fetch_content"
	}
	return append(args, "--extension", filepath.Join(filepath.Dir(c.HostModule), "web", "device.mjs")), withEnv(env, "PAICO_WEB_NODE", c.HostNode)
}

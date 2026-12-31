package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

type chatPool struct {
	sync.Mutex
	clients map[*chatProcess]bool
}
type chatProcess struct {
	in                                   io.WriteCloser
	frames                               chan []byte
	readErr                              error // Published by closing frames.
	cancel                               context.CancelFunc
	done                                 chan struct{}
	bot, session, user, engine, key, dir string
	files                                map[string]os.FileInfo
	watch                                *time.Timer
	last, expires                        time.Time // Both zero during a turn.
	retired                              bool
}

// A preference change retires the old selection; the turn context still
// owns an in-flight reply. Revocation and disconnect also cancel that context.
func (p *chatPool) invalidate(bot, session string) {
	p.Lock()
	defer p.Unlock()
	for c := range p.clients {
		if bot != "" && bot != c.bot || session != "" && session != c.session {
			continue
		}
		if c.last.IsZero() {
			c.retired = true
		} else {
			p.drop(c)
		}
	}
}

func (p *chatPool) stopEngine(name string) {
	p.Lock()
	defer p.Unlock()
	for c := range p.clients {
		if c.engine == name {
			p.drop(c)
		}
	}
}

// Snapshot and terminate the whole tree while the parent still owns it.
// Closing stdin first can orphan detached grandchildren before the walk.
func (p *chatPool) drop(c *chatProcess) {
	delete(p.clients, c)
	if c.watch != nil {
		c.watch.Stop()
	}
	c.cancel()
	<-c.done
}

func (c *chatProcess) unchanged() bool {
	for path, old := range c.files {
		current, err := os.Stat(path)
		if err != nil && !os.IsNotExist(err) || !sameFile(current, old) {
			return false
		}
	}
	return true
}

func (cfg config) chatFiles(e engine) (map[string]os.FileInfo, error) {
	paths := []string{cfg.HostNode, cfg.HostModule, e.Executable, filepath.Join(cfg.toolbox.root, e.managed, "current")}
	var home string
	var names []string
	switch e.managed {
	case "pi-agent":
		home, names = filepath.Join(e.home, ".pi", "agent"), []string{"auth.json", "models.json", "settings.json"}
	case "codex":
		home, names = codexHome(), []string{"auth.json", "config.toml"}
	case "agy":
		home, names = managedHome(), append(slices.Clone(agyFiles), ".gemini/settings.json", ".gemini/antigravity-cli/settings.json")
	}
	for _, name := range names {
		paths = append(paths, filepath.Join(home, name))
	}
	files := make(map[string]os.FileInfo, len(paths))
	for _, path := range paths {
		f, err := os.Stat(path)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		files[path] = f
	}
	return files, nil
}

func (p *chatPool) take(cfg config, e engine, d protocol.TurnStartPayload, version string, channel *codexChannel) (*chatProcess, error) {
	if protocol.IsolatedQuestion(d.Origin) || cfg.UserID == "" || d.BotID == "" || d.SessionID == "" {
		return cfg.startChat(e, d, false)
	}
	warm := d.Engine == "pi-agent" || d.Engine == "agy" && !older(version, "1.6.7") ||
		d.Engine == "codex" && d.Origin == "owner_workbench" && !older(version, "0.180.0")
	if !warm {
		p.invalidate(d.BotID, d.SessionID)
		return cfg.startChat(e, d, false)
	}
	selection := d.TurnEngine
	selection.MessageID = ""
	raw, _ := json.Marshal([]any{cfg.Server, cfg.NodeID, cfg.StateDir, cfg.HostNode, cfg.HostModule,
		d.CacheID, e.Executable, selection, d.Origin, d.MemoryMode, d.AllowedTools, channel, managedEnv(e)})
	key := hash(raw)
	p.Lock()
	defer p.Unlock()
	var oldest *chatProcess
	for c := range p.clients {
		select {
		case <-c.done:
			p.drop(c)
			continue
		default:
		}
		if c.user != cfg.UserID || !c.unchanged() || !c.last.IsZero() && !time.Now().Before(c.expires) {
			p.drop(c)
			continue
		}
		if c.bot == d.BotID && c.session == d.SessionID {
			if c.last.IsZero() {
				if c.key != key {
					c.retired = true
				}
				continue
			}
			if c.key != key {
				p.drop(c)
				continue
			}
			c.last, c.expires = time.Time{}, time.Time{}
			return c, nil
		}
		if !c.last.IsZero() && (oldest == nil || c.last.Before(oldest.last)) {
			oldest = c
		}
	}
	if len(p.clients) >= 2 {
		if oldest == nil {
			return cfg.startChat(e, d, false)
		}
		p.drop(oldest)
	}
	files, err := cfg.chatFiles(e)
	if err != nil {
		return nil, err
	}
	c, err := cfg.startChat(e, d, true)
	if err != nil {
		return nil, err
	}
	c.bot, c.session, c.user, c.engine, c.key, c.files = d.BotID, d.SessionID, cfg.UserID, d.Engine, key, files
	if p.clients == nil {
		p.clients = make(map[*chatProcess]bool)
	}
	p.clients[c] = true
	// Detect out-of-band profile and slot changes even during a stalled
	// inference. Normal toolbox operations stop affected clients directly.
	c.watch = time.AfterFunc(time.Second, func() {
		p.Lock()
		defer p.Unlock()
		if !p.clients[c] {
			return
		}
		next := time.Second
		if !c.last.IsZero() {
			next = min(next, time.Until(c.expires))
		}
		if next <= 0 || !c.unchanged() {
			p.drop(c)
			return
		}
		c.watch.Reset(next)
	})
	return c, nil
}

func (p *chatPool) put(c *chatProcess, success bool) {
	p.Lock()
	defer p.Unlock()
	if !success || c.retired || !p.clients[c] || !c.unchanged() {
		p.drop(c)
		return
	}
	ttl, err := time.ParseDuration(progressFirst(os.Getenv("PAICO_CHAT_IDLE_TTL"), os.Getenv("PAICO_PI_IDLE_TTL")))
	if err != nil || ttl <= 0 {
		ttl = 12 * time.Minute
	}
	c.last = time.Now()
	c.expires = c.last.Add(ttl)
	if ttl < time.Second {
		c.watch.Reset(ttl)
	}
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
	if d.Engine == "agy" && (pooled || slices.ContainsFunc(d.Resources, func(raw json.RawMessage) bool {
		var r struct {
			MIME string `json:"mime_type"`
		}
		return json.Unmarshal(raw, &r) == nil && strings.HasPrefix(r.MIME, "image/")
	})) {
		// Agy advertises its workspace to read_file. Keep snapshot paths
		// independent of the host state, session and original upload names.
		if temp != nil {
			temp.Close()
		}
		dir, err = os.MkdirTemp("", "pai-images-")
		if err != nil {
			return nil, err
		}
		release = func() { os.RemoveAll(dir) }
	} else if runtime.GOOS == "windows" {
		if temp != nil {
			temp.Close()
		}
		var lock *os.File
		dir, lock, err = c.shortChat(d)
		if err != nil {
			return nil, err
		}
		release = func() {
			state, err := os.OpenRoot(c.StateDir)
			if err != nil {
				lock.Close()
				return
			}
			defer state.Close()
			c.releaseShortChat(state, filepath.Base(dir), lock)
		}
	} else if temp != nil {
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
		dir, err = os.MkdirTemp(c.StateDir, ".pai-")
		if err != nil {
			return nil, err
		}
		release = func() { os.RemoveAll(dir) }
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, c.HostNode, c.HostModule)
	if pooled {
		cmd.Args = append(cmd.Args, "--chat-rpc")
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
	if len(args) == 0 {
		args = piFlags
	}
	if c.web == nil {
		return args, env
	}
	if i := slices.Index(args, "--tools"); i >= 0 {
		args[i+1] += ",web_search,fetch_content"
	}
	return append(args, "--extension", filepath.Join(filepath.Dir(c.HostModule), "web", "device.mjs")), withEnv(env, "PAICO_WEB_NODE", c.HostNode)
}

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	containerEnv   = "SKIFF_CLOUD_USER_CONTAINER_"
	containerBin   = "/data/cloud-agents/bin"
	containerWork  = "/workspace"
	containerHome  = "/run/skiff/home"
	containerLabel = "com.paico.cloud.worker-root="
)

// A Compose named volume and a host bind are two different Docker namespaces.
// Never pass paths from the supervisor's own mount namespace to a sibling.
type mountRoot struct {
	host, volume string
}

func (r mountRoot) mount(sub, dest string, readOnly bool) string {
	var spec string
	if r.volume != "" {
		spec = "type=volume,src=" + r.volume + ",volume-nocopy,volume-subpath=" + sub
	} else {
		spec = "type=bind,src=" + filepath.Join(r.host, sub) + ",bind-recursive=disabled"
	}
	if readOnly {
		spec += ",readonly"
	}
	return spec + ",dst=" + dest
}

type userContainers struct {
	root, docker, image, cpus, memory, pids, scope string
	network                                        string // full ID, created while holding the worker volume lock
	workers, agents, tools                         mountRoot
	piWorker                                       bool
	idle                                           time.Duration
	lock                                           *os.File
	// Owned by the shared host inventory loop; reuse across WS reconnects.
	users map[string]*userContainer
}

func containerSetting(name, fallback string) string {
	if s := os.Getenv(containerEnv + name); s != "" {
		return s
	}
	return fallback
}

func containerSettings(root string) (*userContainers, error) {
	mode := os.Getenv(containerEnv + "MODE")
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || filepath.Dir(root) == root {
		return nil, errors.New("invalid Worker root")
	}
	if mode == "local" {
		return nil, nil
	}
	if mode != "" && mode != "docker" {
		return nil, errors.New("unknown cloud user container mode")
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		if _, e := os.Stat("/var/run/docker.sock"); mode == "" && os.IsNotExist(e) && os.Getenv("DOCKER_HOST") == "" {
			return nil, nil
		}
		return nil, errors.New("Docker CLI required for cloud user containers")
	}
	m := &userContainers{
		root: root, docker: docker, users: make(map[string]*userContainer),
		image: containerSetting("IMAGE", "skiff-user-cloud:local"),
		cpus:  containerSetting("CPUS", "2"), memory: containerSetting("MEMORY", "2g"), pids: containerSetting("PIDS", "256"),
		workers: mountRoot{host: containerSetting("HOST_ROOT", root), volume: os.Getenv(containerEnv + "WORKER_VOLUME")},
		tools:   mountRoot{host: os.Getenv("SKIFF_USER_TOOL_HOMES_DIR"), volume: os.Getenv(containerEnv + "TOOLS_VOLUME")},
		agents:  mountRoot{host: containerSetting("HOST_AGENTS", "/data/cloud-agents"), volume: os.Getenv(containerEnv + "AGENTS_VOLUME")},
	}
	if m.tools.host == "" {
		m.tools.host = "/data/user-tool-homes"
	}
	if os.Getenv(containerEnv+"HOST_ROOT") != "" {
		m.workers.volume = ""
	}
	seconds, err := strconv.ParseInt(containerSetting("IDLE_SECONDS", "900"), 10, 32)
	cpu, cpuErr := strconv.ParseFloat(m.cpus, 64)
	pids, pidErr := strconv.ParseInt(m.pids, 10, 32)
	if err != nil || seconds <= 0 || cpuErr != nil || !(cpu >= 0.01 && cpu < 1e6) ||
		pidErr != nil || pids <= 0 || !regexp.MustCompile(`^[1-9][0-9]*[kKmMgGbB]?$`).MatchString(m.memory) || strings.HasPrefix(m.image, "-") {
		return nil, errors.New("invalid cloud user container settings")
	}
	m.idle = time.Duration(seconds) * time.Second
	for _, r := range []mountRoot{m.workers, m.agents, m.tools} {
		if !filepath.IsAbs(r.host) || filepath.Clean(r.host) == "/" || strings.ContainsAny(r.host, ",\"\r\n") ||
			r.volume != "" && !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]+$`).MatchString(r.volume) {
			return nil, errors.New("invalid cloud user container mount")
		}
	}
	m.scope = hash([]byte(filepath.Clean(m.workers.host) + "\x00" + m.workers.volume))[:24]
	return m, nil
}

// Docker can update limits on a running container. Compare inspect's base
// units with the same CPU, memory and PID settings used at creation.
func (m *userContainers) matchesLimits(nanoCPUs, memory, pids int64) bool {
	cpu, cpuErr := strconv.ParseFloat(m.cpus, 64)
	count, pidErr := strconv.ParseInt(m.pids, 10, 32)
	if cpuErr != nil || pidErr != nil || nanoCPUs <= 0 || float64(nanoCPUs)/1e9 != cpu || pids <= 0 || pids != count {
		return false
	}
	size := strings.ToLower(m.memory)
	number := strings.TrimRight(size, "kmgb")
	unit := map[string]int64{"": 1, "b": 1, "k": 1 << 10, "m": 1 << 20, "g": 1 << 30}[size[len(number):]]
	return memory > 0 && unit > 0 && memory%unit == 0 && strconv.FormatInt(memory/unit, 10) == number
}

func (m *userContainers) control(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, m.docker, args...).Output()
	if err != nil {
		// Daemon diagnostics can contain bind paths. They are not agent output.
		return "", fmt.Errorf("cloud container %s failed", args[0])
	}
	return strings.TrimSpace(string(out)), nil
}

// One supervisor owns a worker volume. On restart discard stale executors
// (including their old image/limits) before touching any transient profiles.
func (m *userContainers) recover(ctx context.Context) (err error) {
	lock, err := os.OpenFile(filepath.Join(m.root, ".container-owner"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			lock.Close()
		}
	}()
	if tryCacheLock(lock) != nil {
		return errors.New("cloud worker root already in use")
	}
	m.lock = lock
	// Pin the inspected image ID so a retag cannot change worker capabilities.
	if info, err := m.control(ctx, "image", "inspect", "--format", `{{.Id}} {{index .Config.Labels "com.paico.pi-worker"}}`, m.image); err == nil {
		if image, ok := strings.CutSuffix(info, " 1"); ok {
			m.image, m.piWorker = image, true
		}
	}
	ids, err := m.control(ctx, "ps", "-aq", "--no-trunc", "--filter", "label="+containerLabel+m.scope)
	if err != nil {
		return err
	}
	for _, id := range strings.Fields(ids) {
		if !validHash.MatchString(id) {
			return errors.New("invalid managed container ID")
		}
		if _, err := m.control(ctx, "rm", "-f", id); err != nil {
			return err
		}
	}
	if err := removeSandboxTree(filepath.Join(m.root, ".sandboxes")); err != nil {
		return err
	}
	// Never join Docker's shared default bridge or the supervisor's network.
	// Use one dedicated bridge per locked volume, with peer traffic disabled.
	// Provider HTTPS/proxy egress is still required for the CLI itself.
	stale, err := m.control(ctx, "network", "ls", "-q", "--no-trunc", "--filter", "label="+containerLabel+m.scope)
	if err != nil {
		return err
	}
	for _, id := range strings.Fields(stale) {
		if !validHash.MatchString(id) {
			return errors.New("invalid managed network ID")
		}
		if _, err = m.control(ctx, "network", "rm", id); err != nil {
			return err
		}
	}
	id, err := m.control(context.WithoutCancel(ctx), "network", "create", "--driver=bridge", "--opt=com.docker.network.bridge.enable_icc=false", "--label", containerLabel+m.scope, "skiff-workers-"+m.scope)
	if err != nil || !validHash.MatchString(id) {
		return errors.New("cloud container network creation failed")
	}
	m.network = id
	return nil
}

func (m *userContainers) forUser(user string) *userContainer {
	if m == nil || !validID.MatchString(user) {
		return nil
	}
	if m.users[user] == nil {
		m.users[user] = &userContainer{manager: m, user: user, dir: filepath.Join(m.root, ".sandboxes", user)}
	}
	return m.users[user]
}

func (m *userContainers) close() {
	var wg sync.WaitGroup
	for _, box := range m.users {
		wg.Go(func() {
			box.mu.Lock()
			defer box.mu.Unlock()
			box.disarm()
			if box.id != "" {
				if _, err := m.control(context.Background(), "rm", "-f", box.id); err != nil {
					log.Print(err)
					return
				}
			}
			if err := removeSandboxTree(box.dir); err != nil {
				log.Print("cloud sandbox cleanup failed")
			}
		})
	}
	wg.Wait()
	if m.network != "" {
		if _, err := m.control(context.Background(), "network", "rm", m.network); err != nil {
			log.Print(err)
		}
	}
	if m.lock != nil {
		m.lock.Close()
	}
}

// The mount points have stable inodes, but their contents are private to one
// turn. One lock per user spans stage, exec, publication and credential erasure.
// Neither another user nor the WebSocket reader ever waits on this lock.
type userContainer struct {
	manager   *userContainers
	user, dir string
	mu        sync.Mutex
	id        string
	timer     *time.Timer
	uncertain bool // don't touch any mounted files until all writers are gone
	toolMount bool // bind this user only, never the shared tool volume root
	published bool // keep a committed view visible while the container is warm
}

func (b *userContainer) disarm() {
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
}

func (b *userContainer) arm() {
	var timer *time.Timer
	timer = time.AfterFunc(b.manager.idle, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.timer != timer { // Stop can lose a race to an already queued callback.
			return
		}
		b.timer = nil
		if _, err := b.manager.control(context.Background(), "stop", "-t", "1", b.id); err != nil {
			log.Print(err)
			b.arm()
			return
		}
		b.uncertain = false
		// Only the admitted account tree must stay on disk during idle sleep.
		if err := b.clear(false); err != nil {
			log.Print("cloud idle cleanup failed")
		}
	})
	b.timer = timer
}

func (b *userContainer) name() string {
	return "skiff-user-cloud-" + hash([]byte(b.manager.scope + ":" + b.user))[:20]
}

func (b *userContainer) createArgs() []string {
	m := b.manager
	args := []string{"create", "--pull=never", "--name", b.name(),
		"--label", containerLabel + m.scope, "--network=" + m.network, "--init", "--read-only", "--ipc=none", "--user=1000:1000",
		"--cap-drop=ALL", "--security-opt=no-new-privileges:true", "--cpus=" + m.cpus, "--memory=" + m.memory, "--pids-limit=" + m.pids,
		"--workdir=" + containerWork, "--env=HOME=" + containerHome, "--env=XDG_CONFIG_HOME=" + containerHome + "/.config", "--env=TMPDIR=/tmp", "--env=PATH=" + containerBin + ":/usr/local/bin:/usr/bin:/bin"}
	for _, spec := range b.mounts() {
		args = append(args, "--mount", spec)
	}
	return append(args, "--entrypoint=/bin/sleep", m.image, "infinity")
}

func (b *userContainer) mounts() []string {
	m := b.manager
	sandbox := ".sandboxes/" + b.user + "/"
	tools := m.workers.mount("user-tool-homes/"+b.user, "/data/user-tool-home", true)
	if b.toolMount {
		tools = m.tools.mount(b.user, "/data/user-tool-home", true)
	}
	return []string{
		m.workers.mount(sandbox+"workspace", containerWork, false),
		m.workers.mount(sandbox+"runtime", "/run/skiff", false),
		m.workers.mount(sandbox+"tmp", "/tmp", false),
		m.workers.mount(sandbox+"skills", "/run/skills", true),
		tools, m.agents.mount("bin", containerBin, true),
	}
}

func (b *userContainer) start(ctx context.Context) error {
	m := b.manager
	if b.id != "" {
		// Only a known full ID can be reused. An externally removed container
		// is recreated, but a foreign container occupying its name is not.
		state, err := m.control(ctx, "ps", "-a", "--filter", "id="+b.id, "--format", "{{.State}}")
		if err != nil || state == "running" {
			return err
		}
		if state == "" {
			b.id = ""
		}
	}
	if b.id == "" {
		// Do not lose a newly created ID to a cancellation between create
		// and start. All subsequent operations target IDs, not recycled names.
		id, err := m.control(context.WithoutCancel(ctx), b.createArgs()...)
		if err != nil || !validHash.MatchString(id) {
			return errors.New("cloud container creation failed")
		}
		b.id = id
	}
	_, err := m.control(ctx, "start", b.id)
	return err
}

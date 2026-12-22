package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	containerBin  = "/data/cloud-agents/bin"
	containerWork = "/workspace"
	containerHome = "/run/skiff/home"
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
	root, docker, cpus, memory, pids, scope string
	network                                 string // full ID of the verified network
	workers, agents, tools                  mountRoot
	piWorker                                bool
	idle                                    time.Duration
	lock                                    *os.File
}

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

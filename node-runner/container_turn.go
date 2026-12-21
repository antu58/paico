package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

// Never follow a symlink set by the CLI. Read-only skill snapshots and
// directories chmod'ed by an agent need write access restored for disposal.
func removeSandboxTree(dir string) error {
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			return os.Chmod(path, 0700)
		}
		return err
	})
	return os.RemoveAll(dir)
}

func (b *userContainer) clear(keepWorkspace bool) error {
	for _, name := range []string{"runtime", "skills", "tmp", "workspace"} {
		if keepWorkspace && name == "workspace" {
			continue
		}
		dir := filepath.Join(b.dir, name)
		if info, err := os.Lstat(dir); err == nil && info.IsDir() {
			// The CLI can remove read permission on the mount root itself.
			if err := os.Chmod(dir, 0700); err != nil {
				return err
			}
		} else if err := ensureRouterDirectory(dir); err != nil {
			return err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := removeSandboxTree(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *userContainer) begin(c config) (err error) {
	b.mu.Lock()
	b.disarm()
	defer func() {
		if err != nil {
			if b.id != "" {
				b.arm()
			}
			b.mu.Unlock()
		}
	}()
	if !b.owns(c) {
		return errors.New("invalid container owner")
	}
	if b.uncertain {
		if _, err := b.manager.control(context.Background(), "stop", "-t", "1", b.id); err != nil {
			return err
		}
		b.uncertain = false
	}
	b.published = false
	for _, dir := range []string{filepath.Dir(b.dir), b.dir, filepath.Join(b.manager.root, "user-tool-homes"), filepath.Join(b.manager.root, "user-tool-homes", b.user)} {
		if err := ensureRouterDirectory(dir); err != nil {
			return err
		}
	}
	return b.clear(false)
}

func (b *userContainer) end() {
	defer b.mu.Unlock()
	if !b.uncertain {
		if err := b.clear(b.published); err != nil {
			log.Print("cloud turn cleanup failed")
		}
	}
	if b.id != "" {
		b.arm()
	}
}

func (b *userContainer) runtimePath(name string) string {
	return filepath.Join(b.dir, "runtime", name)
}

// Move only the selected, already copied HOME and writable memory into
// view. Never mount state/, the credential store, or the account root. Move
// them back out of view before validation and any atomic directory exchange.
func (b *userContainer) transfer(c config, collect bool) error {
	for _, name := range []string{"home", "MEMORY.md", "memory"} {
		parent := filepath.Join(c.turnDir, "router-bot")
		if name == "home" {
			parent = c.StateDir
		}
		src, dst := filepath.Join(parent, name), b.runtimePath(name)
		if collect {
			src, dst = dst, src
		}
		info, err := os.Lstat(src)
		if err != nil || name == "MEMORY.md" && !info.Mode().IsRegular() || name != "MEMORY.md" && !info.IsDir() {
			return errors.New("invalid cloud runtime directory")
		}
		if err := os.Rename(src, dst); err != nil {
			return err
		}
	}
	return nil
}

// Each exec gets a new process group. The account queue grants exactly one
// writer at a time. Kill that group, then reap any detached grandchildren
// before allowing the host to measure files. PID 1 is Docker's init and its
// first child is our sleep process. No writable PID file is trusted.
const drainProcesses = `
read -r idle _ < /proc/1/task/1/children
[[ $idle =~ ^[0-9]+$ ]] || exit 1
for pass in {1..10}; do
  found=0
  for entry in /proc/[0-9]*; do
    pid=${entry##*/}
    case $pid in 1|"$idle"|"$$") continue;; esac
    found=1
    kill -KILL -- "-$pid" "$pid" 2>/dev/null || :
  done
  [[ $found = 0 ]] && exit 0
  /bin/sleep .02
done
exit 1`

func (b *userContainer) drain() error {
	_, err := b.manager.control(context.Background(), "exec", b.id, "/bin/bash", "-c", drainProcesses)
	if err != nil {
		// A saturated PID cgroup can prevent a second exec. Fail closed,
		// stopping only this account's container, never another tenant.
		_, err = b.manager.control(context.Background(), "stop", "-t", "1", b.id)
	}
	return err
}

// Only the trusted runtime writes this volume. The stable <user> parent
// remains mounted across atomic publication and removal of github/.
// Never open or copy a credential file in the supervisor.
func (b *userContainer) githubReady() (bool, error) {
	root := b.manager.tools.host
	github := filepath.Join(root, b.user, "github")
	for _, entry := range []struct {
		path string
		dir  bool
	}{
		{root, true}, {filepath.Join(root, b.user), true}, {github, true}, {filepath.Join(github, "gh"), true},
		{filepath.Join(github, "account"), false}, {filepath.Join(github, ".gitconfig"), false}, {filepath.Join(github, "gh", "hosts.yml"), false},
	} {
		info, err := os.Lstat(entry.path)
		if os.IsNotExist(err) {
			return false, nil
		}
		if err != nil || (!entry.dir && !info.Mode().IsRegular()) || (entry.dir && !info.IsDir()) {
			return false, errors.New("invalid private tool home")
		}
	}
	return true, nil
}

func (b *userContainer) owns(c config) bool {
	return b != nil && c.shared != nil && c.shared.box == b && c.NodeID == "cloud" && validID.MatchString(b.user) && b.user == c.UserID &&
		b.manager != nil && b.manager.lock != nil && validHash.MatchString(b.manager.network) &&
		c.shared.root == filepath.Join(b.manager.root, b.user) && b.dir == filepath.Join(b.manager.root, ".sandboxes", b.user)
}

func usesOuterSandbox(engine string) bool {
	return engine == "codex" || engine == "agy" || engine == "pi"
}

// Docker IDs and mounts are immutable. Check the running instance again
// (including warm resumes), without ever inspecting its environment.
func (b *userContainer) verifiedOuterSandbox(ctx context.Context, c config, j protocol.Job, exe string) bool {
	if !usesOuterSandbox(j.Engine) || !b.owns(c) || !validHash.MatchString(b.id) || b.toolMount ||
		j.NodeID != c.NodeID || j.UserID != b.user || c.workerID != j.ID || !validID.MatchString(j.ID) ||
		!inside(containerBin, exe) && !inside("/usr/bin", exe) && !inside("/usr/local/bin", exe) {
		return false
	}
	const inspect = `{{.Id}} {{.Name}} {{.State.Running}} {{.Config.User}} {{.Config.WorkingDir}} {{len .Mounts}} {{index .Config.Labels "com.paico.cloud.worker-root"}} {{len .NetworkSettings.Networks}} {{range .NetworkSettings.Networks}}{{.NetworkID}}{{end}} {{json .HostConfig}}`
	info, err := b.manager.control(ctx, "inspect", "--type=container", "--format", inspect, b.id)
	specs := b.mounts()
	header := strings.Join([]string{b.id, "/" + b.name(), "true", "1000:1000", containerWork, strconv.Itoa(len(specs)), b.manager.scope, "1", b.manager.network, ""}, " ")
	host, ok := strings.CutPrefix(info, header)
	if err != nil || !ok {
		return false
	}
	var h struct {
		Privileged, ReadonlyRootfs                   bool
		IpcMode, PidMode                             string
		CapAdd, CapDrop, SecurityOpt, Binds, Devices []string
		NanoCpus, Memory, PidsLimit                  int64
		Mounts                                       []struct {
			Type, Source, Target string
			ReadOnly             bool
			VolumeOptions        struct {
				Subpath string
				NoCopy  bool
			}
			BindOptions struct{ NonRecursive bool }
		}
	}
	if json.Unmarshal([]byte(host), &h) != nil || h.Privileged || !h.ReadonlyRootfs || h.IpcMode != "none" || h.PidMode != "" ||
		len(h.CapAdd)+len(h.Binds)+len(h.Devices) != 0 || !slices.Equal(h.CapDrop, []string{"ALL"}) ||
		len(h.SecurityOpt) != 1 || (h.SecurityOpt[0] != "no-new-privileges:true" && h.SecurityOpt[0] != "no-new-privileges") ||
		!b.manager.matchesLimits(h.NanoCpus, h.Memory, h.PidsLimit) {
		return false
	}
	// Compare the full set of bind sources or named-volume subpaths against
	// the same account-specific specs used at creation.
	expected := map[string]bool{}
	for _, spec := range specs {
		expected[spec] = true
	}
	for _, mount := range h.Mounts {
		var root mountRoot
		switch mount.Type {
		case "bind":
			if !mount.BindOptions.NonRecursive {
				return false
			}
			root.host = mount.Source
		case "volume":
			if !mount.VolumeOptions.NoCopy {
				return false
			}
			root.volume = mount.Source
		default:
			return false
		}
		key := root.mount(mount.VolumeOptions.Subpath, mount.Target, mount.ReadOnly)
		if !expected[key] {
			return false
		}
		delete(expected, key)
	}
	return len(expected) == 0
}

func (b *userContainer) command(ctx context.Context, c config, j protocol.Job, exe string, args, files, env []string, credentials ...protocol.Credential) (*exec.Cmd, error) {
	if err := b.transfer(c, false); err != nil {
		return nil, err
	}
	if rel, err := filepath.Rel(filepath.Join(b.manager.agents.host, "bin"), exe); err == nil && filepath.IsLocal(rel) {
		exe = containerBin + "/" + filepath.ToSlash(rel)
	}
	opts := []string{"exec"}
	if j.Engine == "pi" {
		opts = append(opts, "-i", "--env", "PI_OFFLINE=1")
	}
	for _, c := range credentials {
		opts = append(opts, "--env", c.EnvVarName)
	}
	if len(files) > 0 {
		skills := filepath.Join(c.turnDir, "skill-cache")
		if err := os.Rename(skills, filepath.Join(b.dir, "skills", "current")); err != nil {
			return nil, err
		}
		for i, file := range files {
			rel, err := filepath.Rel(skills, file)
			if err != nil || !filepath.IsLocal(rel) {
				return nil, errors.New("invalid cloud skill binding")
			}
			opts = append(opts, "--env", cloudSkillBinding(i)+"=/run/skills/current/"+filepath.ToSlash(rel))
		}
	}
	for _, item := range env {
		key, value, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		if validProxyEnv(key, value) {
			opts = append(opts, "--env", item)
		} else if key == "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE" {
			opts = append(opts, "--env", "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE="+containerHome+"/.zcode/v2/selection.json")
		}
	}
	// Do not expose additional tool login material to unsandboxed children.
	outer := usesOuterSandbox(j.Engine)
	var ready bool
	if !outer {
		var err error
		ready, err = b.githubReady()
		if err != nil {
			return nil, err
		}
	}
	if ready != b.toolMount {
		// A warm container created before the first login has an empty
		// placeholder. Replace its mounts without touching another tenant.
		if b.id != "" {
			if _, err := b.manager.control(ctx, "rm", "-f", b.id); err != nil {
				return nil, err
			}
			b.id = ""
		}
		b.toolMount = ready
	}
	if ready {
		opts = append(opts, "--env", "GH_CONFIG_DIR=/data/user-tool-home/github/gh", "--env", "GIT_CONFIG_GLOBAL=/data/user-tool-home/github/.gitconfig", "--env", "GH_NO_UPDATE_NOTIFIER=1")
	}
	if err := b.start(ctx); err != nil {
		return nil, err
	}
	opts = append(opts, b.id, "/usr/bin/setsid", "--wait", "--", exe)
	if outer {
		if len(args) == 0 || !b.verifiedOuterSandbox(ctx, c, j, exe) {
			return nil, errors.New("cloud worker isolation check failed")
		}
		// This is the sole transition to the outer sandbox. No host command
		// or fallback receives these arguments, even when Docker exec fails.
		switch j.Engine {
		case "codex":
			args = codexArguments(j, args[len(args)-1], "-c", `sandbox_mode="danger-full-access"`, "-c", `approval_policy="never"`)
		case "agy":
			// Auto mode can still require interactive approval. Prefix the
			// Docker-only flag so the original argv and final prompt stay intact.
			if !strings.HasPrefix(args[len(args)-1], "--print=") {
				return nil, errors.New("invalid cloud Agy print arguments")
			}
			opts = append(opts, "--dangerously-skip-permissions")
		}
	}
	cmd := exec.CommandContext(ctx, b.manager.docker, append(opts, args...)...)
	// Killing the local Docker client alone does not terminate an exec.
	cmd.Cancel = b.drain
	return cmd, nil
}

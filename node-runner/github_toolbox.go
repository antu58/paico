package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/antu58/paico/packages/githubtool"
	"github.com/antu58/paico/packages/protocol"
)

func (d *agentDiscovery) GitHubCLI() githubtool.CLI {
	path := "gh"
	if d.box != nil {
		if e, ok := d.box.resolve("github"); ok {
			path = e.Executable
		}
	}
	return githubtool.CLI{Path: path, Manageable: d.box != nil && supportedPlatform(), Configure: func(cmd *exec.Cmd) {
		configureProcess(cmd)
		cmd.Env = processProxyEnv()
	}}
}

func (d *agentDiscovery) scanTools(ctx context.Context, localOnly bool) []protocol.DeviceTool {
	return d.tools.Scan(ctx, d, localOnly)
}

// Adopt existing installations. Removing one must never delete a system
// binary or let its next PATH discovery silently re-enable the integration.
func (d *agentDiscovery) DiscoverGitHub(ctx context.Context, localOnly bool) protocol.DeviceTool {
	if d.box != nil {
		if _, err := os.Lstat(filepath.Join(d.box.root, "github.disabled")); !os.IsNotExist(err) {
			return protocol.DeviceTool{ID: "github", Manageable: supportedPlatform()}
		}
	}
	return d.GitHubCLI().Scan(ctx, localOnly)
}

func (d *agentDiscovery) SetGitHub(ctx context.Context, enable bool) error {
	b := d.box
	if !b.safePath("github") {
		return errPackage
	}
	if err := os.MkdirAll(b.root, 0700); err != nil {
		return err
	}
	marker := filepath.Join(b.root, "github.disabled")
	if !enable {
		if err := b.uninstall("github"); err != nil {
			return err
		}
		f, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if os.IsExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		return f.Close()
	}
	if _, err := exec.LookPath(d.GitHubCLI().Path); err != nil {
		if err := b.install(ctx, "github", "install", func(int64, int64) {}); err != nil {
			return err
		}
	}
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

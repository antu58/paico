package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/antu58/paico/packages/protocol"
)

func (d *agentDiscovery) canManageGithub() bool { return d.box != nil && supportedPlatform() }

func (d *agentDiscovery) githubPath() string {
	if d.box != nil {
		if e, ok := d.box.resolve("github"); ok {
			return e.Executable
		}
	}
	return "gh"
}

// Adopt existing installations. Removing one must never delete a system
// binary or let its next PATH discovery silently re-enable the integration.
func (d *agentDiscovery) discoverGithub(ctx context.Context, localOnly bool) protocol.DeviceTool {
	if d.box != nil {
		if _, err := os.Lstat(filepath.Join(d.box.root, "github.disabled")); !os.IsNotExist(err) {
			return protocol.DeviceTool{ID: "github", Manageable: d.canManageGithub()}
		}
	}
	return d.scanGithub(ctx, localOnly)
}

func (d *agentDiscovery) setGithub(ctx context.Context, enable bool) error {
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
	if _, err := exec.LookPath(d.githubPath()); err != nil {
		if err := b.install(ctx, "github", "install", func(int64, int64) {}); err != nil {
			return err
		}
	}
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

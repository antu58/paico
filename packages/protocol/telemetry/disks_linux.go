package telemetry

import (
	"fmt"
	"os"

	"github.com/antu58/paico/packages/protocol"
	"golang.org/x/sys/unix"
)

func localDisks() []protocol.Disk {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	defer f.Close()
	return linuxMounts(f, func(path string) linuxUsage {
		var s unix.Statfs_t
		if unix.Statfs(path, &s) != nil || s.Bsize <= 0 {
			return linuxUsage{}
		}
		u := linuxUsage{blocks: s.Blocks, available: s.Bavail, unit: uint64(s.Bsize)}
		if s.Fsid != (unix.Fsid{}) {
			u.fsid = fmt.Sprint(s.Fsid)
		}
		return u
	})
}

package telemetry

import (
	"fmt"
	"slices"
	"strings"

	"github.com/antu58/paico/packages/protocol"
	"golang.org/x/sys/unix"
)

func localDisks() []protocol.Disk {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return nil
	}
	mounts := make([]unix.Statfs_t, n+8)
	n, err = unix.Getfsstat(mounts, unix.MNT_NOWAIT)
	if err != nil {
		return nil
	}
	mounts = mounts[:min(n, len(mounts))]
	slices.SortFunc(mounts, func(a, b unix.Statfs_t) int {
		return strings.Compare(unix.ByteSliceToString(a.Mntonname[:]), unix.ByteSliceToString(b.Mntonname[:]))
	})
	var v volumes
	for _, m := range mounts {
		path := unix.ByteSliceToString(m.Mntonname[:])
		if m.Flags&unix.MNT_LOCAL == 0 || path != "/" && m.Flags&unix.MNT_DONTBROWSE != 0 {
			continue
		}
		fs := unix.ByteSliceToString(m.Fstypename[:])
		key, name := macVolume(unix.ByteSliceToString(m.Mntfromname[:]), path, fs)
		if key == "" || v.seen[key] {
			continue
		}
		// NOWAIT avoids waking remote mounts. Refresh just the local volumes.
		var s unix.Statfs_t
		if unix.Statfs(path, &s) == nil && s.Fsid == m.Fsid {
			// BSD disk numbers change on reattachment.
			v.add(key, fmt.Sprintf("%s:%s:%d", fs, path, s.Blocks), name, s.Blocks, s.Bavail, uint64(s.Bsize))
		}
	}
	return v.disks
}

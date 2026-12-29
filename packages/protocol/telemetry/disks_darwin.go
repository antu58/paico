package telemetry

import (
	"context"
	"encoding/xml"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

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
	return macMounts(mounts[:min(n, len(mounts))], unix.Statfs, func() []byte {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		info, _ := exec.CommandContext(ctx, "/usr/bin/hdiutil", "info", "-plist").Output()
		return info
	})
}

func macMounts(mounts []unix.Statfs_t, stat func(string, *unix.Statfs_t) error, images func() []byte) []protocol.Disk {
	// A writable image looks just like a physical disk to statfs. Look up
	// system-entities once, only if a visible external volume needs checking.
	devices := sync.OnceValue(func() []string {
		var info struct {
			Entities []string `xml:"dict>array>dict>array>dict>string"`
		}
		_ = xml.Unmarshal(images(), &info)
		return info.Entities
	})
	slices.SortFunc(mounts, func(a, b unix.Statfs_t) int {
		return strings.Compare(unix.ByteSliceToString(a.Mntonname[:]), unix.ByteSliceToString(b.Mntonname[:]))
	})
	var v volumes
	for _, m := range mounts {
		if m.Flags&(unix.MNT_LOCAL|unix.MNT_RDONLY) != unix.MNT_LOCAL {
			continue
		}
		path := unix.ByteSliceToString(m.Mntonname[:])
		fs := unix.ByteSliceToString(m.Fstypename[:])
		device := unix.ByteSliceToString(m.Mntfromname[:])
		volume := path
		// The sealed root is read-only. Its hidden writable Data volume
		// represents the same APFS container and keeps the old System ID.
		if path == "/System/Volumes/Data" && fs == "apfs" {
			volume = "/"
		}
		key, name := macVolume(device, volume, fs)
		if key == "" || v.seen[key] || volume != "/" && (m.Flags&unix.MNT_DONTBROWSE != 0 || slices.Contains(devices(), device)) {
			continue
		}
		// NOWAIT avoids waking remote mounts. Refresh just the local volumes.
		var s unix.Statfs_t
		if stat(path, &s) == nil && s.Fsid == m.Fsid && s.Flags&unix.MNT_RDONLY == 0 {
			// BSD disk numbers change on reattachment.
			v.add(key, fmt.Sprintf("%s:%s:%d", fs, volume, s.Blocks), name, s.Blocks, s.Bavail, uint64(s.Bsize))
		}
	}
	return v.disks
}

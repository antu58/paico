package telemetry

import (
	"crypto/sha256"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

type volumes struct {
	seen  map[string]bool
	disks []protocol.Disk
}

// The mount key is local only. Never send mount points, device paths or GUIDs.
func (v *volumes) add(key, identity, name string, blocks, available, unit uint64) {
	if key == "" || v.seen[key] || len(v.disks) >= protocol.MaxDisks || blocks == 0 ||
		unit == 0 || blocks > math.MaxInt64/unit || available > blocks {
		return
	}
	if v.seen == nil {
		v.seen = make(map[string]bool)
	}
	v.seen[key] = true
	name = strings.TrimSpace(name)
	if !protocol.DiskNameOK(name) {
		name = fmt.Sprintf("Disk %d", len(v.disks)+1)
	}
	hash := sha256.Sum256([]byte(identity))
	total, free := int64(blocks*unit), int64(available*unit)
	v.disks = append(v.disks, protocol.Disk{ID: fmt.Sprintf("vol-%x", hash[:12]), Name: name,
		TotalBytes: total, UsedBytes: ptr(total - free), FreeBytes: &free})
}

func localFilesystem(fs, source string) bool {
	switch fs {
	case "zfs":
		return true
	case "tmpfs", "devtmpfs", "proc", "sysfs", "overlay", "squashfs", "iso9660", "udf", "ramfs", "autofs", "erofs":
		return false
	}
	return strings.HasPrefix(source, "/dev/") && !strings.HasPrefix(source, "/dev/loop") && !strings.HasPrefix(source, "/dev/ram")
}

var apfsContainer = regexp.MustCompile(`^(/dev/disk[0-9]+)s[0-9]+(s[0-9]+)?$`)

// A sealed system snapshot and the Data volume share free space. Only
// consider the boot volume and user-visible local volumes, never auxiliaries.
func macVolume(device, mount, fs string) (key, name string) {
	if !strings.HasPrefix(device, "/dev/disk") {
		return "", ""
	}
	if mount == "/" {
		name = "System"
	} else {
		var ok bool
		name, ok = strings.CutPrefix(mount, "/Volumes/")
		if !ok || name == "" || strings.Contains(name, "/") {
			return "", ""
		}
	}
	if fs == "apfs" {
		if m := apfsContainer.FindStringSubmatch(device); m != nil {
			return m[1], name
		}
	}
	return device, name
}

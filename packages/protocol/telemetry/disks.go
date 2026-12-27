package telemetry

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"io"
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
	for _, prefix := range []string{"UUID=", "PARTUUID=", "LABEL=", "PARTLABEL="} {
		if strings.HasPrefix(source, prefix) && len(source) > len(prefix) {
			return true
		}
	}
	return strings.HasPrefix(source, "/dev/") && !strings.HasPrefix(source, "/dev/loop") && !strings.HasPrefix(source, "/dev/ram") && !strings.HasPrefix(source, "/dev/zram")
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

type linuxUsage struct {
	blocks, available, unit uint64
	fsid                    string
}

// Read records without Scanner's 64 KiB cutoff (e.g. long overlay options).
func linuxMounts(r io.Reader, stat func(string) linuxUsage) []protocol.Disk {
	var v volumes
	reader := bufio.NewReader(r)
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	identities := map[string]bool{}
	for len(v.disks) < protocol.MaxDisks {
		line, err := reader.ReadString('\n')
		if err != nil && len(line) == 0 {
			break
		}
		left, right, ok := strings.Cut(line, " - ")
		m, fs := strings.Fields(left), strings.Fields(right)
		if !ok || len(m) < 6 || len(fs) < 2 || !localFilesystem(fs[0], fs[1]) || strings.HasPrefix(m[2], "7:") {
			continue
		}
		key := m[2]
		switch fs[0] {
		case "btrfs":
			key = fs[1]
		case "zfs":
			key, _, _ = strings.Cut(fs[1], "/")
		}
		if v.seen[key] {
			continue
		}
		u := stat(unescape.Replace(m[4]))
		// Preserve existing IDs unless distinct mounts share an fsid. The server
		// deduplicates by ID, so cloned filesystems must not hide each other.
		identity := fs[0] + u.fsid
		if u.fsid == "" || identities[identity] {
			identity = key
		}
		name := ""
		if m[4] == "/" {
			name = "System"
		}
		v.add(key, identity, name, u.blocks, u.available, u.unit)
		if v.seen[key] {
			identities[identity] = true
		}
	}
	return v.disks
}

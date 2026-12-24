package telemetry

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/antu58/paico/packages/protocol"
	"golang.org/x/sys/unix"
)

func localDisks() []protocol.Disk {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	defer f.Close()
	var v volumes
	sc := bufio.NewScanner(f)
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for sc.Scan() {
		left, right, ok := strings.Cut(sc.Text(), " - ")
		m, fs := strings.Fields(left), strings.Fields(right)
		if !ok || len(m) < 6 || len(fs) < 2 || !localFilesystem(fs[0], fs[1]) || v.seen[m[2]] {
			continue
		}
		var s unix.Statfs_t
		if unix.Statfs(unescape.Replace(m[4]), &s) != nil || s.Bsize <= 0 {
			continue
		}
		key := m[2] // major:minor collapses bind mounts
		switch fs[0] {
		case "btrfs":
			key = fs[1] // subvolumes can have different device numbers
		case "zfs":
			key, _, _ = strings.Cut(fs[1], "/") // datasets share their pool
		}
		identity := fmt.Sprint(fs[0], s.Fsid)
		if s.Fsid == (unix.Fsid{}) {
			identity = key
		}
		name := ""
		if m[4] == "/" {
			name = "System"
		}
		v.add(key, identity, name, s.Blocks, s.Bavail, uint64(s.Bsize))
	}
	return v.disks
}

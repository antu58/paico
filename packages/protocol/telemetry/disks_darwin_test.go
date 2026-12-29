package telemetry

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestMacWritableVolumes(t *testing.T) {
	var mounts []unix.Statfs_t
	byPath := map[string]unix.Statfs_t{}
	mount := func(device, path, fs string, flags uint32) {
		m := unix.Statfs_t{Flags: unix.MNT_LOCAL | flags, Blocks: 100, Bsize: 4096}
		copy(m.Mntfromname[:], device)
		copy(m.Mntonname[:], path)
		copy(m.Fstypename[:], fs)
		mounts = append(mounts, m)
		byPath[path] = m
	}
	stat := func(path string, s *unix.Statfs_t) error {
		*s = byPath[path]
		return nil
	}
	calls := 0
	images := func() []byte {
		calls++
		return []byte(`<plist><dict><key>images</key><array><dict>
			<key>system-entities</key><array><dict><key>dev-entry</key>
			<string>/dev/disk4s10</string></dict></array></dict></array></dict></plist>`)
	}
	mount("/dev/disk3s1s1", "/", "apfs", unix.MNT_RDONLY)
	mount("/dev/disk3s5", "/System/Volumes/Data", "apfs", unix.MNT_DONTBROWSE)
	mount("/dev/disk5s1", "/Volumes/PaiCo", "hfs", unix.MNT_RDONLY)
	if disks := macMounts(mounts, stat, images); len(disks) != 1 || disks[0].Name != "System" || calls != 0 {
		t.Fatalf("sealed root, writable Data, read-only installer: %v, probes=%d", disks, calls)
	}
	mount("/dev/disk4s10", "/Volumes/Writable", "hfs", 0)
	mount("/dev/disk4s1", "/Volumes/External.dmg", "exfat", 0)
	mount("/dev/disk6s1", "/Volumes/ReadOnly", "exfat", unix.MNT_RDONLY)
	mount("/dev/disk7s1", "/Volumes/Hidden", "apfs", unix.MNT_DONTBROWSE)
	disks := macMounts(mounts, stat, images)
	if len(disks) != 2 || disks[1].Name != "External.dmg" || *disks[1].FreeBytes != 0 || calls != 1 {
		t.Fatalf("full physical disk must survive, writable image must not: %v, probes=%d", disks, calls)
	}
	mount("/dev/disk1s1", "/", "apfs", 0)
	if root := macMounts(mounts[len(mounts)-1:], stat, images); len(root) != 1 || root[0].ID != disks[0].ID || calls != 1 {
		t.Fatal("system identity changed or image probe ran on system-only host")
	}
}

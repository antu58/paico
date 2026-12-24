package telemetry

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestDiskGroups(t *testing.T) {
	var v volumes
	for _, m := range []struct{ device, path, fs string }{
		{"/dev/disk3s1s1", "/", "apfs"},
		{"/dev/disk3s5", "/System/Volumes/Data", "apfs"},
		{"/dev/disk3s2", "/System/Volumes/Preboot", "apfs"},
		{"/dev/disk3s4", "/System/Volumes/VM", "apfs"},
		{"/dev/disk3s6", "/Volumes/Shared", "apfs"},
		{"/dev/disk4s1", "/Volumes/FanXiang", "apfs"},
		{"/dev/disk4s2", "/Volumes/Other", "apfs"},
		{"/dev/disk5s1", "/Volumes/Backup", "exfat"},
		{"/dev/disk5s2", "/Volumes/Media", "exfat"},
		{"/dev/disk6s1", "/Users/test/private", "apfs"},
		{"//remote", "/Volumes/LAN", "smbfs"},
	} {
		key, name := macVolume(m.device, m.path, m.fs)
		v.add(key, name, name, 1024, 128, 4096)
	}
	if len(v.disks) != 4 || v.disks[0].Name != "System" || v.disks[1].Name != "FanXiang" {
		t.Fatal("shared APFS projected twice or independent disk lost")
	}
	for _, fs := range []string{"tmpfs", "devtmpfs", "proc", "sysfs", "overlay", "squashfs", "autofs", "iso9660"} {
		if localFilesystem(fs, "/dev/fake") {
			t.Fatal(fs)
		}
	}
	if !localFilesystem("ext4", "/dev/sdb1") || !localFilesystem("xfs", "/dev/mapper/data") || localFilesystem("nfs", "remote:/share") {
		t.Fatal("invalid local filesystem filter")
	}
}

func TestDiskIdentityAndBounds(t *testing.T) {
	var v volumes
	const raw = "11111111-2222-3333-4444-555555555555"
	v.add("drive-1", raw, "C:", 100, 0, 1)
	v.add("drive-1", raw, "D:", 100, 0, 1)
	v.add("drive-2", "/dev/other", raw, 100, 100, 1)
	v.add("drive-3", "/dev/third", "/Users/test/Private", 100, 90, 1)
	v.add("invalid", "invalid", "", 0, 0, 1)
	v.add("invalid", "invalid", "", 8, 9, 1)
	v.add("invalid", "invalid", "", math.MaxInt64, 1, 2)
	rawJSON, _ := json.Marshal(v.disks)
	if len(v.disks) != 3 || strings.ContainsAny(string(rawJSON), "/\\") || strings.Contains(string(rawJSON), raw) {
		t.Fatal("duplicate, bad capacity or sensitive identifier")
	}
	for _, d := range v.disks {
		if !d.Valid() {
			t.Fatal("known zero rejected")
		}
	}
	var next volumes
	next.add("drive-new", raw, "E:", 100, 30, 1)
	if next.disks[0].ID != v.disks[0].ID {
		t.Fatal("replacement mount changed disk identity")
	}
}

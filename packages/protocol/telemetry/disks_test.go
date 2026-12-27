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

func TestLinuxSources(t *testing.T) {
	for _, source := range []string{"UUID=fixture", "LABEL=Data", "/dev/mapper/data", "/dev/nvme0n1p2"} {
		if !localFilesystem("ext4", source) {
			t.Error(source)
		}
	}
	for _, source := range []string{"/dev/zram0", "/dev/loop2", "/dev/ram1"} {
		if localFilesystem("ext4", source) {
			t.Error(source)
		}
	}
}

func TestLinuxMounts(t *testing.T) {
	sample := "1 0 8:1 / / rw - ext4 /dev/sda1 rw\n2 1 0:4 / /layer rw - overlay overlay " + strings.Repeat("x", 70000) + "\n" + `3 1 253:0 / /broken rw - xfs /dev/mapper/data rw
4 1 253:0 / /srv/data\040disk rw shared:1 - xfs /dev/dm-0 rw
5 1 253:0 /dir /bind rw - xfs /dev/mapper/data rw
6 1 8:2 / /mnt/disk2 rw - ext4 /dev/sdb1 rw
7 1 0:1 / /ram rw - tmpfs tmpfs rw
8 1 7:0 / /snap rw - squashfs /dev/loop0 ro
9 1 0:50 /a /a rw - btrfs /dev/sdc1 rw
10 1 0:51 /b /b rw - btrfs /dev/sdc1 rw
11 1 8:4 / /usb rw - exfat /dev/sdd1 rw`
	disks := linuxMounts(strings.NewReader(sample), func(path string) linuxUsage {
		switch path {
		case "/broken":
			return linuxUsage{}
		case "/", "/srv/data disk", "/mnt/disk2", "/a", "/usb":
		default:
			t.Fatalf("unexpected stat %q", path)
		}
		return linuxUsage{100, 30, 4096, "same"}
	})
	ids := map[string]bool{}
	if len(disks) != 5 || disks[0].Name != "System" {
		t.Fatalf("volumes: %d", len(disks))
	}
	for _, d := range disks {
		if !d.Valid() || ids[d.ID] || *d.UsedBytes != 70*4096 {
			t.Fatal("invalid or duplicate disk")
		}
		ids[d.ID] = true
	}
}

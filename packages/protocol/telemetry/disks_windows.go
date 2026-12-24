package telemetry

import (
	"github.com/antu58/paico/packages/protocol"
	"golang.org/x/sys/windows"
)

func localDisks() []protocol.Disk {
	var v volumes
	drives, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	for i := 0; i < 26; i++ {
		if drives&(1<<i) == 0 {
			continue
		}
		name := string(rune('A'+i)) + ":"
		root, _ := windows.UTF16PtrFromString(name + "\\")
		switch windows.GetDriveType(root) {
		case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE:
		default:
			continue
		}
		var guid [64]uint16
		var total, free uint64
		if windows.GetVolumeNameForVolumeMountPoint(root, &guid[0], uint32(len(guid))) != nil ||
			windows.GetDiskFreeSpaceEx(root, &free, &total, nil) != nil {
			continue
		}
		key := windows.UTF16ToString(guid[:])
		v.add(key, key, name, total, free, 1)
	}
	return v.disks
}

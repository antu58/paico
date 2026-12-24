package protocol

import (
	"regexp"
	"strings"
	"unicode"
)

// Pointers distinguish measured zeroes from missing usage values.
type Disk struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	TotalBytes int64  `json:"total_bytes"`
	UsedBytes  *int64 `json:"used_bytes"`
	FreeBytes  *int64 `json:"free_bytes"`
}

// StorageUsage is a tenant quota snapshot, never a physical disk.
type StorageUsage struct {
	QuotaBytes int64  `json:"quota_bytes"`
	UsedBytes  *int64 `json:"used_bytes"`
	PaiBytes   *int64 `json:"pai_bytes"`
}

func (s *StorageUsage) Valid() bool {
	return s != nil && s.QuotaBytes > 0 && s.UsedBytes != nil && s.PaiBytes != nil &&
		*s.PaiBytes >= 0 && *s.PaiBytes <= *s.UsedBytes
}

const MaxDisks = 128

var diskID = regexp.MustCompile(`^vol-[0-9a-f]{24}$`)
var hardwareID = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[0-9a-f]{16,}`)

func DiskNameOK(s string) bool {
	return len(s) > 0 && len(s) <= 128 && strings.TrimSpace(s) == s &&
		!strings.ContainsAny(s, "/\\") && !hardwareID.MatchString(s) &&
		strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func (d Disk) Valid() bool {
	return diskID.MatchString(d.ID) && DiskNameOK(d.Name) && d.TotalBytes > 0 &&
		d.UsedBytes != nil && d.FreeBytes != nil && *d.UsedBytes >= 0 &&
		*d.FreeBytes >= 0 && d.TotalBytes-*d.UsedBytes == *d.FreeBytes
}

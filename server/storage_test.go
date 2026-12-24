package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestStorageProjection(t *testing.T) {
	used, pai, zero := int64(60), int64(45), int64(0)
	d := protocol.Disk{ID: "vol-0123456789abcdef12345678", Name: "External", TotalBytes: 60, UsedBytes: &used, FreeBytes: &zero}
	m := &protocol.NodeMetrics{Disks: []protocol.Disk{d, d}, DiskUsedBytes: telemetryPtr(uint64(10)), DiskTotalBytes: telemetryPtr(uint64(12)),
		Storage: &protocol.StorageUsage{QuotaBytes: 50, UsedBytes: &used, PaiBytes: &pai}}
	for _, typ := range []string{"desktop", "server", "cloud", "android", "ios"} {
		for _, owned := range []bool{true, false} {
			row := map[string]json.RawMessage{"device_type": mustJSON(typ), "owned": mustJSON(owned), "online": mustJSON(false), "metrics": mustJSON(m)}
			cleanNodeRow(row)
			data := string(row["metrics"])
			if strings.Count(data, "External") > 1 || strings.Contains(data, "External") != (owned && (typ == "desktop" || typ == "server")) ||
				strings.Contains(data, "pai_bytes") != (owned && typ == "cloud") || typ == "cloud" && strings.Contains(data, "disk_") {
				t.Fatal("incorrect offline projection", typ, owned)
			}
		}
	}
	for _, bad := range []func(*protocol.Disk){
		func(d *protocol.Disk) { d.ID = "1234-raw-volume" },
		func(d *protocol.Disk) { d.Name = "/Users/test" },
		func(d *protocol.Disk) { d.Name = "11111111-2222-3333-4444-555555555555" },
		func(d *protocol.Disk) { d.Name = "multi\nline" },
		func(d *protocol.Disk) { d.FreeBytes = nil },
		func(d *protocol.Disk) { d.TotalBytes++ },
		func(d *protocol.Disk) { d.UsedBytes = telemetryPtr(int64(-1)) },
	} {
		broken := d
		bad(&broken)
		if cleanMetrics(&protocol.NodeMetrics{Disks: []protocol.Disk{broken}}, "server") != nil {
			t.Fatal("invalid or partial sample exposed")
		}
	}
	for _, value := range []*int64{nil, telemetryPtr(int64(-1)), telemetryPtr(int64(61))} {
		m.Storage.PaiBytes = value
		if cleanMetrics(m, "cloud") != nil {
			t.Fatal("malformed cloud usage exposed")
		}
	}
}

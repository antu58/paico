// Package softavatars exposes the shared avatar identity contract to Go.
// The JSON file is also consumed by native and Web clients.
package softavatars

import (
	_ "embed"
	"encoding/json"
)

//go:embed legacy-mapping.json
var mappingJSON []byte

type mapping struct {
	SchemaVersion     int               `json:"schemaVersion"`
	DefaultID         string            `json:"defaultId"`
	IDs               []string          `json:"ids"`
	LegacyToCanonical map[string]string `json:"legacyToCanonical"`
}

var catalog = loadMapping()

func loadMapping() mapping {
	var m mapping
	if err := json.Unmarshal(mappingJSON, &m); err != nil {
		panic(err)
	}
	if m.SchemaVersion != 1 || len(m.IDs) != 24 || len(m.LegacyToCanonical) != 20 || m.DefaultID != m.IDs[0] {
		panic("invalid Soft Agents avatar catalog")
	}
	return m
}

func DefaultID() string { return catalog.DefaultID }

func IDs() []string { return append([]string(nil), catalog.IDs...) }

func LegacyMapping() map[string]string {
	out := make(map[string]string, len(catalog.LegacyToCanonical))
	for old, canonical := range catalog.LegacyToCanonical {
		out[old] = canonical
	}
	return out
}

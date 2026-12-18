// Package flatavatars exposes the selectable static Pai avatars in picker order.
package flatavatars

import (
	_ "embed"
	"encoding/json"
)

//go:embed manifest.json
var manifest []byte

func OrdinaryIDs() []string {
	var catalog struct{ Avatars []struct{ ID string } }
	if err := json.Unmarshal(manifest, &catalog); err != nil {
		panic(err)
	}
	ids := make([]string, len(catalog.Avatars))
	for i, a := range catalog.Avatars {
		ids[i] = "mascot:" + a.ID
	}
	return ids
}

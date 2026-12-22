package main

import (
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func Test660QuotaFence(t *testing.T) {
	a := &app{}
	user := id()
	rev := cloudRevision(user, codexAccount, id(), 1)
	slot := a.quotaSlot(user, rev)
	now := time.Now()
	past := now.Add(-time.Second)
	q := &protocol.AgentQuota{Label: "private", Summary: "private", UpdatedAt: &now, Windows: []protocol.QuotaWindow{{Name: "5小时窗口", UsedPercent: telemetryPtr(100.)}, {Name: "7天窗口", UsedPercent: telemetryPtr(30.), ResetsAt: &past}}}
	a.saveAccountQuota(user, rev, slot, q, false)
	if slot.value == nil || len(slot.value.Windows) != 1 || slot.value.Label != "" || slot.value.Summary != "" {
		t.Fatal("invalid projection")
	}
	for _, other := range []string{cloudRevision(id(), codexAccount, id(), 1), cloudRevision(user, googleID, id(), 1), cloudRevision(user, codexAccount, id(), 2)} {
		account := modelAccount{ID: codexAccount, Status: "ready", Revision: other}
		a.projectAccountQuota(user, "", &account)
		if account.Quota != nil {
			t.Fatal("another owner, provider or binding inherited quota")
		}
	}
	late := now.Add(-time.Minute)
	a.saveAccountQuota(user, rev, slot, &protocol.AgentQuota{UpdatedAt: &late, Windows: []protocol.QuotaWindow{{Name: "7天窗口", UsedPercent: telemetryPtr(13.)}}}, false)
	if *slot.value.Windows[0].UsedPercent != 100 {
		t.Fatal("out-of-order snapshot won")
	}
	a.projectAccountQuota(user, "", &modelAccount{ID: codexAccount, Revision: rev, Status: "reauth"})
	a.saveAccountQuota(user, rev, slot, q, false)
	if _, ok := a.accountQuotas.Load(rev); ok {
		t.Fatal("stale result resurrected quota")
	}
}

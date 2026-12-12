package main

import (
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

func TestManagedQuotaCatalogBoundaries(t *testing.T) {
	now := time.Now().UTC()
	sampled := now.Add(-time.Minute)
	expires := now.Add(4 * time.Minute)
	reset := now.Add(4 * time.Hour)
	past := now.Add(-time.Second)
	zero, over := 0.0, 100.1
	token := managedQuotaGroup{Provider: "bailian", Plan: "token-plan", Status: "available", UpdatedAt: &sampled, ExpiresAt: &expires, Windows: []managedQuotaWindow{
		{Name: "5小时窗口", UsedPercent: &zero, WindowMinutes: 300, ResetsAt: &reset},
		{Name: "5小时窗口", UsedPercent: &zero},
		{Name: "7天窗口", UsedPercent: &over},
		{Name: "月度窗口"},
		{Name: "24小时窗口", UsedPercent: &zero, WindowMinutes: 1440, ResetsAt: &past},
		{Name: "hidden@account", UsedPercent: &zero},
	}, Balance: &managedQuotaBalance{Amount: "100", Currency: "CNY"}}
	catalog := newCatalog(protocol.FuelCatalog{LLMModelList: protocol.LLMModelList{Data: []protocol.LLMModel{
		{ID: "bailian/one", OwnedBy: "bailian"}, {ID: "bailian/two", OwnedBy: "bailian"},
		{ID: "elsewhere/x", OwnedBy: "elsewhere"},
	}}})
	groups := managedQuotaForCatalog(catalog, cloudAgentSnapshot{reachable: true, managedQuota: &token}, now)
	if len(groups) != 2 || groups[0].Plan != "token-plan" || groups[0].Status != "available" || groups[0].Balance != nil ||
		len(groups[0].Windows) != 2 || *groups[0].Windows[0].UsedPercent != 0 || groups[1].Status != "unsupported" {
		t.Fatal(groups)
	}
	if got := cleanManagedQuota(token, expires); got.Status != "stale" || len(got.Windows) != 2 {
		t.Fatal(got)
	}
	if got := cleanManagedQuota(token, now.Add(time.Hour)); got.Status != "no_data" || len(got.Windows) != 0 {
		t.Fatal(got)
	}
	token.Status = "permission_denied"
	if got := cleanManagedQuota(token, now); got.Status != "permission_denied" || got.UpdatedAt != nil || len(got.Windows) != 0 {
		t.Fatal(got)
	}
	token.Status, token.Plan = "available", "api"
	if got := cleanManagedQuota(token, now); got.Balance == nil || got.Balance.Amount != "100" || len(got.Windows) != 0 {
		t.Fatal(got)
	}
	token.Balance.Currency = "not a currency"
	if got := cleanManagedQuota(token, now); got.Status != "no_data" || got.Balance != nil {
		t.Fatal(got)
	}
}

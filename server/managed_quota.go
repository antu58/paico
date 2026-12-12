package main

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

const managedQuotaRetention = time.Hour

var (
	managedProviderID      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	managedQuotaWindowName = regexp.MustCompile(`^(月度|[1-9][0-9]{0,2}(分钟|小时|天|月))窗口$`)
	managedQuotaAmount     = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,14})(\.[0-9]{1,8})?$`)
	managedQuotaCurrency   = regexp.MustCompile(`^[A-Z]{3}$`)
)

type managedQuotaWindow struct {
	Name          string     `json:"name"`
	UsedPercent   *float64   `json:"used_percent"`
	WindowMinutes int        `json:"window_minutes,omitempty"`
	ResetsAt      *time.Time `json:"resets_at,omitempty"`
}

type managedQuotaBalance struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

// Only this typed display projection of a provider's reply reaches operations.
// It is never attached to user credentials, model grants or device telemetry.
type managedQuotaGroup struct {
	Provider  string               `json:"provider,omitempty"`
	Plan      string               `json:"plan,omitempty"`
	Status    string               `json:"status"`
	UpdatedAt *time.Time           `json:"updated_at,omitempty"`
	ExpiresAt *time.Time           `json:"expires_at,omitempty"`
	Windows   []managedQuotaWindow `json:"windows,omitempty"`
	Balance   *managedQuotaBalance `json:"balance,omitempty"`
}

func cleanManagedQuota(g managedQuotaGroup, now time.Time) managedQuotaGroup {
	result := managedQuotaGroup{Provider: g.Provider, Plan: g.Plan, Status: g.Status}
	if g.Plan != "" && !slices.Contains([]string{"token-plan", "coding-plan", "api"}, g.Plan) {
		result.Plan, result.Status = "", "unavailable"
		return result
	}
	switch g.Status {
	case "unsupported", "not_configured", "permission_denied", "no_data", "unavailable":
		return result
	case "available", "stale":
	default:
		result.Status = "unavailable"
		return result
	}
	if g.Plan == "" || g.UpdatedAt == nil || g.ExpiresAt == nil || g.UpdatedAt.After(now.Add(time.Minute)) ||
		!g.ExpiresAt.After(*g.UpdatedAt) || g.ExpiresAt.Sub(*g.UpdatedAt) > managedQuotaRetention ||
		now.Sub(*g.UpdatedAt) >= managedQuotaRetention {
		result.Status = "no_data"
		return result
	}
	result.UpdatedAt, result.ExpiresAt = g.UpdatedAt, g.ExpiresAt
	measured := false
	freshWindow := false
	seen := map[string]bool{}
	if g.Plan != "api" {
		for _, w := range g.Windows {
			if len(result.Windows) >= 16 {
				break
			}
			if !managedQuotaWindowName.MatchString(w.Name) || seen[w.Name] ||
				(w.UsedPercent == nil && w.ResetsAt == nil) || (w.UsedPercent != nil && !percentile(w.UsedPercent)) ||
				w.WindowMinutes < 0 || w.WindowMinutes > 1_000_000 {
				continue
			}
			if w.ResetsAt != nil && (w.ResetsAt.Year() < 2001 || w.ResetsAt.Year() >= 2100) {
				continue
			}
			seen[w.Name] = true
			result.Windows = append(result.Windows, w)
			if w.UsedPercent != nil {
				measured = true
				freshWindow = freshWindow || w.ResetsAt == nil || w.ResetsAt.After(now)
			}
		}
	} else if b := g.Balance; b != nil && managedQuotaAmount.MatchString(b.Amount) && managedQuotaCurrency.MatchString(b.Currency) {
		result.Balance = b
	}
	if !measured && result.Balance == nil {
		result.Status = "no_data"
		result.UpdatedAt, result.ExpiresAt = nil, nil
		result.Windows = nil
	} else if !g.ExpiresAt.After(now) || (!freshWindow && result.Balance == nil) {
		result.Status = "stale"
	}
	return result
}

func managedQuotaForCatalog(catalog *modelCatalog, s cloudAgentSnapshot, now time.Time) []managedQuotaGroup {
	if catalog == nil || len(catalog.models) == 0 {
		return []managedQuotaGroup{{Status: "not_configured"}}
	}
	providers := map[string]bool{}
	for _, model := range catalog.list.Data {
		provider := model.OwnedBy
		if provider == "" {
			provider, _, _ = strings.Cut(model.ID, "/")
		}
		if managedProviderID.MatchString(provider) {
			providers[provider] = true
		}
	}
	keys := make([]string, 0, len(providers))
	for provider := range providers {
		keys = append(keys, provider)
	}
	slices.Sort(keys)
	out := []managedQuotaGroup{}
	for _, provider := range keys {
		if provider != "bailian" {
			out = append(out, managedQuotaGroup{Provider: provider, Status: "unsupported"})
			continue
		}
		g := s.managedQuota
		if g == nil {
			status := "not_configured"
			if !s.reachable {
				status = "unavailable"
			}
			out = append(out, managedQuotaGroup{Provider: provider, Status: status})
			continue
		}
		out = append(out, cleanManagedQuota(*g, now))
	}
	if len(out) == 0 {
		return []managedQuotaGroup{{Status: "unsupported"}}
	}
	return out
}

package main

import (
	"net/http"

	"github.com/antu58/paico/packages/gatewayauth"
)

var singleHeader = gatewayauth.SingleHeader

func (a *app) adminAuth(write bool, h http.HandlerFunc) http.HandlerFunc {
	return gatewayauth.Admin(a.gatewayIP, a.issuer, env("IDENTITY_INTERNAL_URL", env("FILE_IDENTITY_URL", "http://identity-provider:18081")), fail, write, h)
}

func (a *app) adminRoutes() []route {
	const base = "/api/v1/admin"
	return []route{
		{"GET", base + "/cloud-storage", "adminListCloudStorage", a.adminCloudStorage},
		{"PATCH", base + "/cloud-storage/default", "adminSetDefaultCloudStorage", a.adminCloudStorage},
		{"PATCH", base + "/cloud-storage/users/{user_id}", "adminSetUserCloudStorage", a.adminCloudStorage},
		{"GET", base + "/cloud-providers", "adminCloudProviders", a.adminCloudProviders},
		{"POST", base + "/cloud-providers", "adminCreateProvider", a.adminCloudProviders},
		{"POST", base + "/cloud-providers/discover", "adminDiscoverModels", a.adminCloudProviders},
		{"PATCH", base + "/cloud-providers/defaults", "adminProviderDefaults", a.adminCloudProviders},
		{"PATCH", base + "/cloud-providers/{engine}", "adminUpdateProvider", a.adminCloudProviders},
		{"DELETE", base + "/cloud-providers/{engine}", "adminDeleteProvider", a.adminCloudProviders},
		{"POST", base + "/cloud-providers/{engine}/test", "adminTestProvider", a.adminCloudProviders},
		{"POST", base + "/cloud-providers/{engine}/login/start", "adminStartLogin", a.adminCloudProviders},
		{"GET", base + "/cloud-providers/login/{session_id}", "adminGetLogin", a.adminCloudProviders},
		{"POST", base + "/cloud-providers/login/{session_id}/callback", "adminSubmitLogin", a.adminCloudProviders},
		{"POST", base + "/cloud-providers/login/{session_id}/cancel", "adminCancelLogin", a.adminCloudProviders},
		{"GET", base + "/cloud-agents", "adminListCloudAgents", a.adminCloudAgents},
		{"POST", base + "/cloud-agents/rescan", "adminRescanCloudAgents", a.adminCloudAgents},
		{"PATCH", base + "/cloud-agents/{engine}", "adminUpdateCloudAgent", a.adminCloudAgents},
		{"GET", base + "/recommended-skills", "adminListRecommendedSkills", a.recommendedAdmin},
		{"GET", base + "/recommended-skills/{id}", "adminGetRecommendedSkill", a.recommendedAdmin},
		{"POST", base + "/recommended-skills", "adminCreateRecommendedSkill", a.recommendedAdmin},
		{"POST", base + "/recommended-skills/import", "adminImportRecommendedSkill", a.recommendedAdmin},
		{"PATCH", base + "/recommended-skills/{id}", "adminUpdateRecommendedSkill", a.recommendedAdmin},
		{"DELETE", base + "/recommended-skills/{id}", "adminDeleteRecommendedSkill", a.recommendedAdmin},
	}
}

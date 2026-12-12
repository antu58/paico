package main

import (
	"net/http"

	"github.com/antu58/skiff/packages/gatewayauth"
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
		{"PATCH", base + "/cloud-chat-defaults", "adminUpdateCloudChatDefaults", a.adminCloudChatDefaults},
		{"GET", base + "/cloud-agents", "adminListCloudAgents", a.adminCloudAgents},
		{"POST", base + "/cloud-agents/rescan", "adminRescanCloudAgents", a.adminCloudAgents},
		{"PATCH", base + "/cloud-agents/{engine}", "adminUpdateCloudAgent", a.adminCloudAgents},
		{"DELETE", base + "/cloud-agents/{engine}", "adminDeleteCloudAgent", a.adminCloudAgents},
		{"GET", base + "/recommended-skills", "adminListRecommendedSkills", a.recommendedAdmin},
		{"GET", base + "/recommended-skills/{id}", "adminGetRecommendedSkill", a.recommendedAdmin},
		{"POST", base + "/recommended-skills", "adminCreateRecommendedSkill", a.recommendedAdmin},
		{"POST", base + "/recommended-skills/import", "adminImportRecommendedSkill", a.recommendedAdmin},
		{"PATCH", base + "/recommended-skills/{id}", "adminUpdateRecommendedSkill", a.recommendedAdmin},
		{"DELETE", base + "/recommended-skills/{id}", "adminDeleteRecommendedSkill", a.recommendedAdmin},
	}
}

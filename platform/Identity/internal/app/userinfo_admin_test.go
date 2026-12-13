package app

import "testing"

func TestUserInfoClaimsExposeIdentityAdministratorWithAdminReadScope(t *testing.T) {
	t.Parallel()
	admin := User{Subject: "usr_admin", Name: "管理员", IsAdmin: true}
	claims := userInfoClaims(admin, []string{"openid", "profile", "admin:read"}, nil)
	if value, ok := claims["is_admin"].(bool); !ok || !value {
		t.Fatalf("is_admin = %#v, want true", claims["is_admin"])
	}
}

func TestUserInfoClaimsDoNotExposeAdministratorWithoutAdminReadScope(t *testing.T) {
	t.Parallel()
	admin := User{Subject: "usr_admin", Name: "管理员", IsAdmin: true}
	claims := userInfoClaims(admin, []string{"openid", "profile"}, nil)
	if _, exists := claims["is_admin"]; exists {
		t.Fatalf("is_admin unexpectedly exposed without admin:read: %#v", claims["is_admin"])
	}
}

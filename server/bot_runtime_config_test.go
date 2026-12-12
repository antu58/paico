package main

import "testing"

func TestBotRuntimeConfig(t *testing.T) {
	for _, key := range []string{"BOT_RUNTIME_URL", "BOT_RUNTIME_SECRET"} {
		t.Setenv(key, "")
	}
	check := func(wantURL, wantSecret string) {
		t.Helper()
		url, secret := botRuntimeConfig()
		if url != wantURL || secret != wantSecret {
			t.Fatal("unexpected Bot runtime configuration")
		}
	}
	check("http://skiff-bot-runtime:8090", "")
	t.Setenv("BOT_RUNTIME_URL", "http://new-runtime:8090")
	t.Setenv("BOT_RUNTIME_SECRET", "new")
	check("http://new-runtime:8090", "new")
}

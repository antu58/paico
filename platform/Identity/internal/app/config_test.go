package app

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestConfigFromEnvDisablesSelfLoginByDefault(t *testing.T) {
	t.Setenv("IDENTITY_SELF_LOGIN_ENABLED", "")

	config := ConfigFromEnv()
	if config.SelfLoginEnabled {
		t.Fatal("self login should be disabled when IDENTITY_SELF_LOGIN_ENABLED is unset")
	}
}

func TestConfigFromEnvSelfLoginEnabledFlag(t *testing.T) {
	t.Setenv("IDENTITY_SELF_LOGIN_ENABLED", "true")

	config := ConfigFromEnv()
	if !config.SelfLoginEnabled {
		t.Fatal("self login should be enabled when IDENTITY_SELF_LOGIN_ENABLED=true")
	}
}

func TestConfigFromEnvDisablesAutoRegistrationByDefault(t *testing.T) {
	t.Setenv("IDENTITY_AUTO_REGISTRATION_ENABLED", "")

	config := ConfigFromEnv()
	if config.AutoRegistrationEnabled {
		t.Fatal("auto registration should be disabled when IDENTITY_AUTO_REGISTRATION_ENABLED is unset")
	}
}

func TestConfigFromEnvAutoRegistrationEnabledFlag(t *testing.T) {
	t.Setenv("IDENTITY_AUTO_REGISTRATION_ENABLED", "true")

	config := ConfigFromEnv()
	if !config.AutoRegistrationEnabled {
		t.Fatal("auto registration should be enabled when IDENTITY_AUTO_REGISTRATION_ENABLED=true")
	}
}

func TestConfigFromEnvProjectNamePrefersCanonicalVariable(t *testing.T) {
	t.Setenv("IDENTITY_PROJECT_NAME", "PaiCo")

	config := ConfigFromEnv().withDefaults()
	if config.ProjectName != "PaiCo" {
		t.Fatalf("project name = %q, want PaiCo", config.ProjectName)
	}
}

func TestConfigProjectNameUsesDefault(t *testing.T) {
	config := Config{}.withDefaults()
	if config.ProjectName != "Identity" {
		t.Fatalf("project name = %q, want Identity", config.ProjectName)
	}
}

func TestConfigFromEnvSSOSessionTTL(t *testing.T) {
	t.Setenv("IDENTITY_SSO_SESSION_TTL_SECONDS", "7200")

	config := ConfigFromEnv().withDefaults()
	if config.SSOSessionTTL != 2*time.Hour {
		t.Fatalf("SSO session TTL = %v, want 2h", config.SSOSessionTTL)
	}
}

func TestConfigSSOSessionTTLUsesDefault(t *testing.T) {
	config := Config{}.withDefaults()
	if config.SSOSessionTTL != 12*time.Hour {
		t.Fatalf("SSO session TTL = %v, want 12h", config.SSOSessionTTL)
	}
}

func TestValidateEncryptionSecretsRequiresStrongDistinctValues(t *testing.T) {
	if err := validateEncryptionSecrets("short", "PaiCo-dev-provider-secret-encryption-secret-change-me"); err == nil {
		t.Fatal("expected short signing key encryption secret to fail")
	}
	if err := validateEncryptionSecrets("PaiCo-dev-signing-key-encryption-secret-change-me", "PaiCo-dev-signing-key-encryption-secret-change-me"); err == nil {
		t.Fatal("expected reused encryption secrets to fail")
	}
	if err := validateEncryptionSecrets("PaiCo-dev-signing-key-encryption-secret-change-me", "PaiCo-dev-provider-secret-encryption-secret-change-me"); err != nil {
		t.Fatalf("valid encryption secrets failed: %v", err)
	}
}

func TestProductionConfigRejectsLocalDefaults(t *testing.T) {
	config := Config{
		Environment: "production",
		DatabaseURL: "postgres://PaiCo:secret@localhost:5432/orith_identity?sslmode=disable",
	}.withDefaults()

	err := config.validateForStartup()
	if err == nil {
		t.Fatal("expected production config with local defaults to fail")
	}
	message := err.Error()
	for _, want := range []string{
		"IDENTITY_ISSUER",
		"IDENTITY_LOGIN_FRONTEND_URL",
		"IDENTITY_ACCOUNT_FRONTEND_URL",
		"POSTGRES_HOST",
		"REDIS_ADDR",
		"IDENTITY_KEY_ID",
	} {
		if !strings.Contains(message, want) {
			t.Fatalf("production config error %q missing %q", message, want)
		}
	}
}

func TestPostgresDatabaseURLFromEnvRequiresAllFields(t *testing.T) {
	for _, key := range []string{
		"POSTGRES_HOST",
		"POSTGRES_PORT",
		"POSTGRES_DB",
		"POSTGRES_USER",
		"POSTGRES_PASSWORD",
		"POSTGRES_SSLMODE",
	} {
		t.Setenv(key, "")
	}

	_, err := PostgresDatabaseURLFromEnv()
	if err == nil {
		t.Fatal("expected missing postgres env to fail")
	}
	message := err.Error()
	for _, want := range []string{
		"POSTGRES_HOST",
		"POSTGRES_PORT",
		"POSTGRES_DB",
		"POSTGRES_USER",
		"POSTGRES_PASSWORD",
		"POSTGRES_SSLMODE",
	} {
		if !strings.Contains(message, want) {
			t.Fatalf("postgres env error %q missing %q", message, want)
		}
	}
}

func TestPostgresDatabaseURLFromEnvBuildsEscapedURL(t *testing.T) {
	setPostgresEnv(t, "postgres.example.internal", "5432", "orith_identity", "identity_user", "pA@ss_7+Ok", "require")

	databaseURL, err := PostgresDatabaseURLFromEnv()
	if err != nil {
		t.Fatalf("PostgresDatabaseURLFromEnv() error = %v", err)
	}
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatalf("parse database URL: %v", err)
	}
	if got := parsed.User.Username(); got != "identity_user" {
		t.Fatalf("username = %q, want identity_user", got)
	}
	password, ok := parsed.User.Password()
	if !ok || password != "pA@ss_7+Ok" {
		t.Fatalf("password = %q, ok = %t", password, ok)
	}
	if parsed.Host != "postgres.example.internal:5432" {
		t.Fatalf("host = %q, want postgres.example.internal:5432", parsed.Host)
	}
	if parsed.Path != "/orith_identity" {
		t.Fatalf("path = %q, want /orith_identity", parsed.Path)
	}
	if parsed.Query().Get("sslmode") != "require" {
		t.Fatalf("sslmode = %q, want require", parsed.Query().Get("sslmode"))
	}
}

func TestProductionConfigAcceptsExternalHTTPSValues(t *testing.T) {
	setPostgresEnv(t, "postgres.example.internal", "5432", "orith_identity", "identity_user", "strong-password", "verify-full")
	databaseURL, err := PostgresDatabaseURLFromEnv()
	if err != nil {
		t.Fatalf("PostgresDatabaseURLFromEnv() error = %v", err)
	}

	config := Config{
		Environment:        "prod",
		Issuer:             "https://identity.example.com",
		LoginFrontendURL:   "https://login.example.com",
		AccountFrontendURL: "https://account.example.com",
		DatabaseURL:        databaseURL,
		RedisAddr:          "redis.example.internal:6379",
		RedisTLSEnabled:    true,
		KeyID:              "identity-prod-key-1",
	}.withDefaults()

	if err := config.validateForStartup(); err != nil {
		t.Fatalf("valid production config failed: %v", err)
	}
}

func TestProductionConfigAcceptsPrivatePostgresWithoutSSL(t *testing.T) {
	setPostgresEnv(t, "postgres.example.internal", "5432", "orith_identity", "identity_user", "strong-password", "disable")
	databaseURL, err := PostgresDatabaseURLFromEnv()
	if err != nil {
		t.Fatalf("PostgresDatabaseURLFromEnv() error = %v", err)
	}

	config := Config{
		Environment:        "prod",
		Issuer:             "https://identity.example.com",
		LoginFrontendURL:   "https://login.example.com",
		AccountFrontendURL: "https://account.example.com",
		DatabaseURL:        databaseURL,
		RedisAddr:          "redis.example.internal:6379",
		RedisTLSEnabled:    true,
		KeyID:              "identity-prod-key-1",
	}.withDefaults()

	if err := config.validateForStartup(); err != nil {
		t.Fatalf("private production postgres config failed: %v", err)
	}
}

func TestProductionConfigAcceptsPrivateRedisWithoutTLS(t *testing.T) {
	setPostgresEnv(t, "postgres.example.internal", "5432", "orith_identity", "identity_user", "strong-password", "verify-full")
	databaseURL, err := PostgresDatabaseURLFromEnv()
	if err != nil {
		t.Fatalf("PostgresDatabaseURLFromEnv() error = %v", err)
	}

	config := Config{
		Environment:        "production",
		Issuer:             "https://identity.example.com",
		LoginFrontendURL:   "https://login.example.com",
		AccountFrontendURL: "https://account.example.com",
		DatabaseURL:        databaseURL,
		RedisAddr:          "redis.example.internal:6379",
		RedisTLSEnabled:    false,
		KeyID:              "identity-prod-key-1",
	}.withDefaults()

	if err := config.validateForStartup(); err != nil {
		t.Fatalf("private production redis config failed: %v", err)
	}
}

func setPostgresEnv(t *testing.T, host, port, db, user, password, sslMode string) {
	t.Helper()
	t.Setenv("POSTGRES_HOST", host)
	t.Setenv("POSTGRES_PORT", port)
	t.Setenv("POSTGRES_DB", db)
	t.Setenv("POSTGRES_USER", user)
	t.Setenv("POSTGRES_PASSWORD", password)
	t.Setenv("POSTGRES_SSLMODE", sslMode)
}

func TestProductionConfigRejectsInsecureVerificationChannels(t *testing.T) {
	base := Config{
		Environment:        "production",
		Issuer:             "https://identity.example.com",
		LoginFrontendURL:   "https://login.example.com",
		AccountFrontendURL: "https://account.example.com",
		DatabaseURL:        "postgres://PaiCo:secret@postgres.example.internal/orith_identity?sslmode=verify-full",
		RedisAddr:          "redis.example.internal:6379",
		RedisTLSEnabled:    true,
	}.withDefaults()

	smtpConfig := base
	smtpConfig.EmailProvider = "smtp"
	smtpConfig.SMTPHost = "smtp.example.com"
	smtpConfig.SMTPPort = "25"
	smtpConfig.SMTPUsername = "identity"
	smtpConfig.SMTPPassword = "secret"
	smtpConfig.SMTPFrom = "Identity <no-reply@example.com>"
	if err := smtpConfig.validateForStartup(); err == nil || !strings.Contains(err.Error(), "SMTP_PORT") {
		t.Fatalf("smtp config error = %v, want SMTP_PORT failure", err)
	}

	smsConfig := base
	smsConfig.SMSAccessKeyID = "access-key"
	smsConfig.SMSAccessKeySecret = "secret"
	smsConfig.SMSSignName = "Identity"
	smsConfig.SMSTemplateCode = "SMS_123"
	smsConfig.SMSEndpoint = "http://sms.example.com"
	if err := smsConfig.validateForStartup(); err == nil || !strings.Contains(err.Error(), "SMS_ENDPOINT") {
		t.Fatalf("sms config error = %v, want SMS_ENDPOINT failure", err)
	}
}

func TestDevelopmentSMTPAllowsUnauthenticatedLocalSink(t *testing.T) {
	config := Config{
		Environment:   "development",
		EmailProvider: "smtp",
		SMTPHost:      "mailpit",
		SMTPPort:      "1025",
		SMTPFrom:      "Identity <no-reply@identity.localhost>",
	}.withDefaults()
	if !config.smtpConfigured() {
		t.Fatal("development SMTP sink without credentials should be configured")
	}

	config.Environment = "production"
	if config.smtpConfigured() {
		t.Fatal("production SMTP must require credentials")
	}
}

func TestConfigDatabasePoolDefaultsAndOverrides(t *testing.T) {
	t.Setenv("IDENTITY_DB_MAX_OPEN_CONNS", "")
	t.Setenv("IDENTITY_DB_MAX_IDLE_CONNS", "")

	defaults := ConfigFromEnv().withDefaults()
	if defaults.DatabaseMaxOpenConns != 30 {
		t.Fatalf("default DatabaseMaxOpenConns = %d, want 30", defaults.DatabaseMaxOpenConns)
	}
	if defaults.DatabaseMaxIdleConns != 10 {
		t.Fatalf("default DatabaseMaxIdleConns = %d, want 10", defaults.DatabaseMaxIdleConns)
	}

	t.Setenv("IDENTITY_DB_MAX_OPEN_CONNS", "64")
	t.Setenv("IDENTITY_DB_MAX_IDLE_CONNS", "16")
	custom := ConfigFromEnv().withDefaults()
	if custom.DatabaseMaxOpenConns != 64 || custom.DatabaseMaxIdleConns != 16 {
		t.Fatalf("custom pool = open:%d idle:%d, want 64/16", custom.DatabaseMaxOpenConns, custom.DatabaseMaxIdleConns)
	}

	clamped := Config{DatabaseMaxOpenConns: 4, DatabaseMaxIdleConns: 20}.withDefaults()
	if clamped.DatabaseMaxOpenConns != 4 || clamped.DatabaseMaxIdleConns != 4 {
		t.Fatalf("clamped pool = open:%d idle:%d, want 4/4", clamped.DatabaseMaxOpenConns, clamped.DatabaseMaxIdleConns)
	}

	fallback := Config{DatabaseMaxOpenConns: -1, DatabaseMaxIdleConns: 0}.withDefaults()
	if fallback.DatabaseMaxOpenConns != 30 || fallback.DatabaseMaxIdleConns != 10 {
		t.Fatalf("fallback pool = open:%d idle:%d, want 30/10", fallback.DatabaseMaxOpenConns, fallback.DatabaseMaxIdleConns)
	}
}

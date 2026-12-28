package app

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Environment                      string
	Addr                             string
	InternalAddr                     string
	Issuer                           string
	DefaultLoginFrontendURL          string
	LoginFrontendURL                 string
	AccountFrontendURL               string
	AdditionalAccountFrontendURLs    []string
	AccountFrontendClientID          string
	ProjectName                      string
	BootstrapAdminIdentifier         string
	BootstrapAdminName               string
	BootstrapPublicClientsFile       string
	BootstrapConfidentialClientsFile string
	DatabaseURL                      string
	DatabaseMaxOpenConns             int
	DatabaseMaxIdleConns             int
	RedisAddr                        string
	RedisPassword                    string
	RedisDB                          int
	RedisTLSEnabled                  bool
	RedisTLSServerName               string
	RedisTLSCAFile                   string
	RedisKeyPrefix                   string
	TrustedProxyCIDRs                []string
	KeyID                            string
	SigningKeyEncryptionKey          string
	ProviderSecretEncryptionKey      string
	DefaultScopes                    []string
	SelfLoginEnabled                 bool
	AutoRegistrationEnabled          bool
	ExternalProvidersDisabled        bool
	AppReviewUserID                  string
	AppReviewClientID                string
	AppReviewCode                    string
	AccessTokenTTL                   time.Duration
	IDTokenTTL                       time.Duration
	RefreshTokenTTL                  time.Duration
	RefreshTokenAbsoluteTTL          time.Duration
	SSOSessionTTL                    time.Duration
	RecentAuthenticationTTL          time.Duration
	SigningKeyTTL                    time.Duration
	SigningKeyRetiringTTL            time.Duration
	SigningKeyRotationInterval       time.Duration
	AuthCodeTTL                      time.Duration
	VerificationCodeTTL              time.Duration
	VerificationCodeCooldown         time.Duration
	ExternalHTTPTimeout              time.Duration
	UpstreamJWKSTTL                  time.Duration
	RateLimitWindow                  time.Duration
	VerificationCodeRateLimit        int
	LoginRateLimit                   int
	TokenRateLimit                   int
	AdminRateLimit                   int
	SMSAccessKeyID                   string
	SMSAccessKeySecret               string
	SMSSignName                      string
	SMSTemplateCode                  string
	SMSEndpoint                      string
	SMSRegionID                      string
	EmailProvider                    string
	SMTPHost                         string
	SMTPPort                         string
	SMTPUsername                     string
	SMTPPassword                     string
	SMTPFrom                         string
	EventBusURL                      string
	EventBusInboxPrefix              string
	UserEventsSubject                string
}

func ConfigFromEnv() Config {
	databaseURL, _ := PostgresDatabaseURLFromEnv()
	return Config{
		Environment:                      env("IDENTITY_ENV", ""),
		Addr:                             env("IDENTITY_ADDR", ":18081"),
		InternalAddr:                     env("IDENTITY_INTERNAL_ADDR", ""),
		Issuer:                           strings.TrimRight(env("IDENTITY_ISSUER", "http://localhost:18081"), "/"),
		DefaultLoginFrontendURL:          env("IDENTITY_DEFAULT_LOGIN_FRONTEND_URL", ""),
		LoginFrontendURL:                 strings.TrimRight(env("IDENTITY_LOGIN_FRONTEND_URL", ""), "/"),
		AccountFrontendURL:               strings.TrimRight(env("IDENTITY_ACCOUNT_FRONTEND_URL", ""), "/"),
		AdditionalAccountFrontendURLs:    strings.FieldsFunc(env("IDENTITY_ADDITIONAL_ACCOUNT_FRONTEND_URLS", ""), func(r rune) bool { return r == ',' }),
		AccountFrontendClientID:          env("IDENTITY_ACCOUNT_FRONTEND_CLIENT_ID", "identity-account-frontend"),
		ProjectName:                      env("IDENTITY_PROJECT_NAME", "Identity"),
		BootstrapAdminIdentifier:         env("IDENTITY_BOOTSTRAP_ADMIN_IDENTIFIER", ""),
		BootstrapAdminName:               env("IDENTITY_BOOTSTRAP_ADMIN_NAME", ""),
		BootstrapPublicClientsFile:       env("IDENTITY_BOOTSTRAP_PUBLIC_CLIENTS_FILE", ""),
		BootstrapConfidentialClientsFile: env("IDENTITY_BOOTSTRAP_CONFIDENTIAL_CLIENTS_FILE", ""),
		DatabaseURL:                      databaseURL,
		DatabaseMaxOpenConns:             envInt("IDENTITY_DB_MAX_OPEN_CONNS", defaultDatabaseMaxOpenConns),
		DatabaseMaxIdleConns:             envInt("IDENTITY_DB_MAX_IDLE_CONNS", defaultDatabaseMaxIdleConns),
		RedisAddr:                        env("REDIS_ADDR", "localhost:6379"),
		RedisPassword:                    env("REDIS_PASSWORD", ""),
		RedisDB:                          envInt("REDIS_DB", 0),
		RedisTLSEnabled:                  envBool("REDIS_TLS_ENABLED", false),
		RedisTLSServerName:               env("REDIS_TLS_SERVER_NAME", ""),
		RedisTLSCAFile:                   env("REDIS_TLS_CA_FILE", ""),
		RedisKeyPrefix:                   env("IDENTITY_REDIS_KEY_PREFIX", "identity"),
		TrustedProxyCIDRs:                envList("IDENTITY_TRUSTED_PROXY_CIDRS", ""),
		KeyID:                            env("IDENTITY_KEY_ID", ""),
		SigningKeyEncryptionKey:          env("IDENTITY_SIGNING_KEY_ENCRYPTION_KEY", ""),
		ProviderSecretEncryptionKey:      env("IDENTITY_PROVIDER_SECRET_ENCRYPTION_KEY", ""),
		DefaultScopes:                    []string{"openid", "profile", "email", "phone"},
		SelfLoginEnabled:                 envBool("IDENTITY_SELF_LOGIN_ENABLED", false),
		AutoRegistrationEnabled:          envBool("IDENTITY_AUTO_REGISTRATION_ENABLED", false),
		ExternalProvidersDisabled:        envBool("IDENTITY_EXTERNAL_PROVIDERS_DISABLED", false),
		AppReviewUserID:                  env("IDENTITY_APP_REVIEW_USER_ID", ""),
		AppReviewClientID:                env("IDENTITY_APP_REVIEW_CLIENT_ID", ""),
		AppReviewCode:                    env("IDENTITY_APP_REVIEW_CODE", ""),
		AccessTokenTTL:                   envDurationSeconds("IDENTITY_ACCESS_TOKEN_TTL_SECONDS", 15*time.Minute),
		IDTokenTTL:                       envDurationSeconds("IDENTITY_ID_TOKEN_TTL_SECONDS", 5*time.Minute),
		RefreshTokenTTL:                  envDurationSeconds("IDENTITY_REFRESH_TOKEN_IDLE_TTL_SECONDS", 30*24*time.Hour),
		RefreshTokenAbsoluteTTL:          envDurationSeconds("IDENTITY_REFRESH_TOKEN_ABSOLUTE_TTL_SECONDS", 30*24*time.Hour),
		SSOSessionTTL:                    envDurationSeconds("IDENTITY_SSO_SESSION_TTL_SECONDS", 12*time.Hour),
		RecentAuthenticationTTL:          envDurationSeconds("IDENTITY_RECENT_AUTHENTICATION_TTL_SECONDS", 5*time.Minute),
		SigningKeyTTL:                    30 * 24 * time.Hour,
		SigningKeyRetiringTTL:            31 * 24 * time.Hour,
		SigningKeyRotationInterval:       time.Hour,
		AuthCodeTTL:                      2 * time.Minute,
		VerificationCodeTTL:              10 * time.Minute,
		VerificationCodeCooldown:         time.Minute,
		ExternalHTTPTimeout:              10 * time.Second,
		UpstreamJWKSTTL:                  5 * time.Minute,
		RateLimitWindow:                  10 * time.Minute,
		VerificationCodeRateLimit:        5,
		LoginRateLimit:                   10,
		TokenRateLimit:                   120,
		AdminRateLimit:                   120,
		SMSAccessKeyID:                   env("SMS_ACCESS_KEY_ID", ""),
		SMSAccessKeySecret:               env("SMS_ACCESS_KEY_SECRET", ""),
		SMSSignName:                      env("SMS_SIGN_NAME", ""),
		SMSTemplateCode:                  env("SMS_TEMPLATE_CODE", ""),
		SMSEndpoint:                      env("SMS_ENDPOINT", "dysmsapi.aliyuncs.com"),
		SMSRegionID:                      env("SMS_REGION_ID", "cn-hangzhou"),
		EmailProvider:                    env("EMAIL_PROVIDER", "smtp"),
		SMTPHost:                         env("SMTP_HOST", ""),
		SMTPPort:                         env("SMTP_PORT", "465"),
		SMTPUsername:                     env("SMTP_USERNAME", ""),
		SMTPPassword:                     env("SMTP_PASSWORD", ""),
		SMTPFrom:                         env("SMTP_FROM", ""),
		EventBusURL:                      env("IDENTITY_EVENT_BUS_URL", ""),
		EventBusInboxPrefix:              env("IDENTITY_EVENT_BUS_INBOX_PREFIX", ""),
		UserEventsSubject:                env("IDENTITY_USER_EVENTS_SUBJECT", ""),
	}
}

func (c Config) withDefaults() Config {
	c.Environment = strings.ToLower(strings.TrimSpace(c.Environment))
	c.AppReviewUserID = strings.TrimSpace(c.AppReviewUserID)
	c.AppReviewClientID = strings.TrimSpace(c.AppReviewClientID)
	c.AppReviewCode = strings.TrimSpace(c.AppReviewCode)
	if c.Addr == "" {
		c.Addr = ":18081"
	}
	if c.Issuer == "" {
		c.Issuer = "http://localhost:18081"
	}
	c.Issuer = strings.TrimRight(c.Issuer, "/")
	c.LoginFrontendURL = strings.TrimRight(c.LoginFrontendURL, "/")
	c.AccountFrontendURL = strings.TrimRight(c.AccountFrontendURL, "/")
	for i, value := range c.AdditionalAccountFrontendURLs {
		c.AdditionalAccountFrontendURLs[i] = strings.TrimRight(strings.TrimSpace(value), "/")
	}
	c.AccountFrontendClientID = strings.TrimSpace(c.AccountFrontendClientID)
	if c.AccountFrontendClientID == "" {
		c.AccountFrontendClientID = "identity-account-frontend"
	}
	c.ProjectName = normalizeProjectName(c.ProjectName)
	if c.ProjectName == "" {
		c.ProjectName = "Identity"
	}
	if c.DatabaseMaxOpenConns <= 0 {
		c.DatabaseMaxOpenConns = defaultDatabaseMaxOpenConns
	}
	if c.DatabaseMaxIdleConns <= 0 {
		c.DatabaseMaxIdleConns = defaultDatabaseMaxIdleConns
	}
	if c.DatabaseMaxIdleConns > c.DatabaseMaxOpenConns {
		c.DatabaseMaxIdleConns = c.DatabaseMaxOpenConns
	}
	if c.RedisAddr == "" {
		c.RedisAddr = "localhost:6379"
	}
	if c.RedisKeyPrefix == "" {
		c.RedisKeyPrefix = "identity"
	}
	c.TrustedProxyCIDRs = dedupeTrimmed(c.TrustedProxyCIDRs)
	if c.KeyID == "" {
		c.KeyID = "identity-dev-key-1"
	}
	if len(c.DefaultScopes) == 0 {
		c.DefaultScopes = []string{"openid", "profile", "email", "phone"}
	}
	if c.AccessTokenTTL == 0 {
		c.AccessTokenTTL = 15 * time.Minute
	}
	if c.IDTokenTTL == 0 {
		c.IDTokenTTL = 5 * time.Minute
	}
	if c.RefreshTokenTTL == 0 {
		c.RefreshTokenTTL = 30 * 24 * time.Hour
	}
	if c.RefreshTokenAbsoluteTTL == 0 {
		c.RefreshTokenAbsoluteTTL = 30 * 24 * time.Hour
	}
	if c.SSOSessionTTL <= 0 {
		c.SSOSessionTTL = 12 * time.Hour
	}
	if c.RecentAuthenticationTTL <= 0 {
		c.RecentAuthenticationTTL = 5 * time.Minute
	}
	if c.SigningKeyTTL == 0 {
		c.SigningKeyTTL = 30 * 24 * time.Hour
	}
	if c.SigningKeyRetiringTTL == 0 {
		c.SigningKeyRetiringTTL = 31 * 24 * time.Hour
	}
	if c.SigningKeyRotationInterval == 0 {
		c.SigningKeyRotationInterval = time.Hour
	}
	if c.AuthCodeTTL == 0 {
		c.AuthCodeTTL = 2 * time.Minute
	}
	if c.VerificationCodeTTL == 0 {
		c.VerificationCodeTTL = 10 * time.Minute
	}
	if c.VerificationCodeCooldown == 0 {
		c.VerificationCodeCooldown = time.Minute
	}
	if c.ExternalHTTPTimeout == 0 {
		c.ExternalHTTPTimeout = 10 * time.Second
	}
	if c.UpstreamJWKSTTL == 0 {
		c.UpstreamJWKSTTL = 5 * time.Minute
	}
	if c.RateLimitWindow == 0 {
		c.RateLimitWindow = 10 * time.Minute
	}
	if c.VerificationCodeRateLimit == 0 {
		c.VerificationCodeRateLimit = 5
	}
	if c.LoginRateLimit == 0 {
		c.LoginRateLimit = 10
	}
	if c.TokenRateLimit == 0 {
		c.TokenRateLimit = 120
	}
	if c.AdminRateLimit == 0 {
		c.AdminRateLimit = 120
	}
	if c.SMSEndpoint == "" {
		c.SMSEndpoint = "dysmsapi.aliyuncs.com"
	}
	if c.SMSRegionID == "" {
		c.SMSRegionID = "cn-hangzhou"
	}
	c.EmailProvider = strings.ToLower(strings.TrimSpace(c.EmailProvider))
	if c.EmailProvider == "" {
		c.EmailProvider = "smtp"
	}
	if c.SMTPPort == "" {
		c.SMTPPort = "465"
	}
	c.EventBusURL = strings.TrimSpace(c.EventBusURL)
	c.EventBusInboxPrefix = strings.TrimSpace(c.EventBusInboxPrefix)
	c.UserEventsSubject = strings.TrimSpace(c.UserEventsSubject)
	return c
}

func (c Config) validateForStartup() error {
	if strings.TrimSpace(c.DatabaseURL) == "" {
		if _, err := PostgresDatabaseURLFromEnv(); err != nil {
			return err
		}
		return errors.New("postgres database configuration is required")
	}
	if c.AccessTokenTTL <= 0 || c.IDTokenTTL <= 0 || c.RefreshTokenTTL <= 0 || c.RefreshTokenAbsoluteTTL <= 0 ||
		c.SSOSessionTTL <= 0 || c.RecentAuthenticationTTL <= 0 {
		return errors.New("token and session TTL values must be positive")
	}
	if c.RefreshTokenAbsoluteTTL < c.RefreshTokenTTL {
		return errors.New("IDENTITY_REFRESH_TOKEN_ABSOLUTE_TTL_SECONDS must be greater than or equal to IDENTITY_REFRESH_TOKEN_IDLE_TTL_SECONDS")
	}
	if err := c.validateAppReviewLogin(); err != nil {
		return err
	}
	if !c.isProduction() {
		return nil
	}

	var issues []string
	if err := validateProductionHTTPSURL("IDENTITY_ISSUER", c.Issuer, true); err != nil {
		issues = append(issues, err.Error())
	}
	if c.DefaultLoginFrontendURL != "" {
		if err := validateProductionHTTPSURL("IDENTITY_DEFAULT_LOGIN_FRONTEND_URL", c.DefaultLoginFrontendURL, false); err != nil {
			issues = append(issues, err.Error())
		}
	}
	if err := validateProductionHTTPSURL("IDENTITY_LOGIN_FRONTEND_URL", c.LoginFrontendURL, false); err != nil {
		issues = append(issues, err.Error())
	}
	if err := validateProductionHTTPSURL("IDENTITY_ACCOUNT_FRONTEND_URL", c.AccountFrontendURL, false); err != nil {
		issues = append(issues, err.Error())
	}
	for _, value := range c.AdditionalAccountFrontendURLs {
		if err := validateProductionHTTPSURL("IDENTITY_ADDITIONAL_ACCOUNT_FRONTEND_URLS", value, false); err != nil {
			issues = append(issues, err.Error())
		}
	}
	if err := validateProductionDatabaseURL(c.DatabaseURL); err != nil {
		issues = append(issues, err.Error())
	}
	if err := validateProductionRedisAddr(c.RedisAddr); err != nil {
		issues = append(issues, err.Error())
	}
	if strings.TrimSpace(c.KeyID) == "" || c.KeyID == "identity-dev-key-1" {
		issues = append(issues, "IDENTITY_KEY_ID must be set to a production signing key id")
	}
	if c.smtpConfigured() {
		if err := validateProductionSMTPConfig(c.SMTPPort); err != nil {
			issues = append(issues, err.Error())
		}
	}
	if c.smsConfigured() {
		if _, err := aliyunSMSEndpoint(c.SMSEndpoint, true); err != nil {
			issues = append(issues, err.Error())
		}
	}
	if len(issues) > 0 {
		return errors.New("production config invalid: " + strings.Join(issues, "; "))
	}
	return nil
}

func (c Config) isProduction() bool {
	switch strings.ToLower(strings.TrimSpace(c.Environment)) {
	case "prod", "production":
		return true
	default:
		return false
	}
}

func validateProductionHTTPSURL(field, raw string, issuer bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New(field + " is required in production")
	}
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.Hostname() == "" {
		return errors.New(field + " must be an absolute URL in production")
	}
	if parsed.Scheme != "https" {
		return errors.New(field + " must use https in production")
	}
	if parsed.User != nil {
		return errors.New(field + " must not include userinfo in production")
	}
	if parsed.Fragment != "" {
		return errors.New(field + " must not include fragment in production")
	}
	if issuer && parsed.RawQuery != "" {
		return errors.New(field + " must not include query in production")
	}
	if isLocalHost(parsed.Hostname()) {
		return errors.New(field + " must not use localhost or loopback in production")
	}
	return nil
}

func validateProductionDatabaseURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("Postgres database configuration is required in production")
	}
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Hostname() == "" {
		return errors.New("Postgres database URL must be absolute in production")
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return errors.New("Postgres database URL must use postgres or postgresql scheme in production")
	}
	if isLocalHost(parsed.Hostname()) {
		return errors.New("POSTGRES_HOST must not use localhost or loopback in production")
	}
	switch strings.ToLower(parsed.Query().Get("sslmode")) {
	case "disable", "require", "verify-ca", "verify-full":
	default:
		return errors.New("POSTGRES_SSLMODE must be disable, require, verify-ca, or verify-full in production")
	}
	return nil
}

func PostgresDatabaseURLFromEnv() (string, error) {
	host := env("POSTGRES_HOST", "")
	port := env("POSTGRES_PORT", "")
	db := env("POSTGRES_DB", "")
	user := env("POSTGRES_USER", "")
	password := env("POSTGRES_PASSWORD", "")
	sslMode := env("POSTGRES_SSLMODE", "")
	sslRootCert := env("POSTGRES_SSLROOTCERT", "")

	var missing []string
	for _, item := range []struct {
		key   string
		value string
	}{
		{"POSTGRES_HOST", host},
		{"POSTGRES_PORT", port},
		{"POSTGRES_DB", db},
		{"POSTGRES_USER", user},
		{"POSTGRES_PASSWORD", password},
		{"POSTGRES_SSLMODE", sslMode},
	} {
		if strings.TrimSpace(item.value) == "" {
			missing = append(missing, item.key)
		}
	}
	if len(missing) > 0 {
		return "", errors.New(strings.Join(missing, ", ") + " are required")
	}
	if _, err := strconv.Atoi(port); err != nil {
		return "", errors.New("POSTGRES_PORT must be a number")
	}
	databaseURL := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, password),
		Host:   net.JoinHostPort(host, port),
		Path:   "/" + db,
	}
	query := databaseURL.Query()
	query.Set("sslmode", sslMode)
	if sslRootCert != "" {
		query.Set("sslrootcert", sslRootCert)
	}
	databaseURL.RawQuery = query.Encode()
	return databaseURL.String(), nil
}

func validateProductionRedisAddr(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("REDIS_ADDR is required in production")
	}
	host := raw
	if splitHost, _, err := net.SplitHostPort(raw); err == nil {
		host = splitHost
	}
	host = strings.Trim(host, "[]")
	if host == "" || isLocalHost(host) {
		return errors.New("REDIS_ADDR must not use localhost or loopback in production")
	}
	return nil
}

func validateProductionSMTPConfig(port string) error {
	switch strings.TrimSpace(port) {
	case "465", "587":
		return nil
	default:
		return errors.New("SMTP_PORT must be 465 or 587 in production")
	}
}

func (c Config) smtpConfigured() bool {
	if c.EmailProvider != "smtp" || c.SMTPHost == "" || c.SMTPPort == "" || c.SMTPFrom == "" {
		return false
	}
	if c.isProduction() {
		return c.SMTPUsername != "" && c.SMTPPassword != ""
	}
	return (c.SMTPUsername == "" && c.SMTPPassword == "") ||
		(c.SMTPUsername != "" && c.SMTPPassword != "")
}

func (c Config) smsConfigured() bool {
	return c.SMSAccessKeyID != "" &&
		c.SMSAccessKeySecret != "" &&
		c.SMSSignName != "" &&
		c.SMSTemplateCode != ""
}

func (c Config) userEventsPublisherConfigured() bool {
	return strings.TrimSpace(c.EventBusURL) != "" && strings.TrimSpace(c.UserEventsSubject) != ""
}

func isLocalHost(host string) bool {
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return addr.IsLoopback() || addr.IsUnspecified()
}

func env(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

func envInt(key string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func envList(key, fallback string) []string {
	value := env(key, fallback)
	if value == "" {
		return nil
	}
	return dedupeTrimmed(strings.Split(value, ","))
}

func envBool(key string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func envDurationSeconds(key string, fallback time.Duration) time.Duration {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds < 0 {
		return fallback
	}
	return time.Duration(seconds) * time.Second
}

func normalizeProjectName(value string) string {
	value = strings.TrimSpace(value)
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, value)
}

// Account surfaces are trusted first-party screens of one OAuth client.
func (c Config) accountFrontendURLs() []string {
	urls := []string{withTrailingSlash(c.AccountFrontendURL)}
	for _, value := range c.AdditionalAccountFrontendURLs {
		if value != "" {
			urls = append(urls, withTrailingSlash(value))
		}
	}
	return urls
}

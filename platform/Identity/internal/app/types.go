package app

import "time"

type Client struct {
	ID                        string
	Secret                    string
	ProvisioningSecret        string
	Name                      string
	WorkloadID                string
	RedirectURIs              []string
	AllowedScopes             []string
	GrantTypes                []string
	AllowedResources          []string
	IntrospectionResources    []string
	AllowedLoginWays          []string
	DefaultIdentityProvider   string
	TokenEndpointAuthMethods  []string
	SessionIdleTimeoutSeconds int
	AccountCenterSelfService  bool
	Disabled                  bool
	CreatedAt                 time.Time
	UpdatedAt                 time.Time
}

type WorkloadIdentity struct {
	ID              string
	Subject         string
	Name            string
	Description     string
	Disabled        bool
	CreatedByUserID string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type OAuthClientCredential struct {
	ID                string
	ClientID          string
	Name              string
	SecretHash        string
	SecretPrefix      string
	ExpiresAt         *time.Time
	RevokedAt         *time.Time
	LastUsedAt        *time.Time
	LastUsedIP        string
	LastUsedUserAgent string
	CreatedByUserID   string
	CreatedAt         time.Time
}

type IdentityProvider struct {
	ID                    string
	Type                  string
	Name                  string
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
	JWKSURI               string
	UserInfoEndpoint      string
	UpstreamClientID      string
	UpstreamClientSecret  string
	Scopes                []string
	Config                map[string]string
	SecretConfig          map[string]string
	Enabled               bool
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

type User struct {
	ID            string
	Subject       string
	Name          string
	Email         string
	EmailVerified bool
	Phone         string
	PhoneVerified bool
	IsAdmin       bool
	Disabled      bool
	CreatedAt     time.Time
}

type ExternalIdentity struct {
	Issuer    string
	Subject   string
	UserID    string
	CreatedAt time.Time
}

type AdminAuditLog struct {
	ID           string
	ActorUserID  string
	Action       string
	ResourceType string
	ResourceID   string
	IPAddress    string
	UserAgent    string
	Before       map[string]any
	After        map[string]any
	CreatedAt    time.Time
}

type UpstreamAuthState struct {
	State                string
	ProviderID           string
	Flow                 string
	AuthRequest          authorizeRequest
	UpstreamNonce        string
	UpstreamCodeVerifier string
	ExpiresAt            time.Time
}

type LoginRequestState struct {
	Challenge   string
	AuthRequest authorizeRequest
	ExpiresAt   time.Time
}

type SSOSession struct {
	BrowserSessionID string
	UserID           string
	IdentityProvider string
	AMR              []string
	ACR              string
	AuthTime         time.Time
	CreatedAt        time.Time
	LastUsedAt       time.Time
	ExpiresAt        time.Time
	IPAddress        string
	UserAgent        string
}

type AuthCode struct {
	BrowserSessionID    string
	Code                string
	ClientID            string
	RedirectURI         string
	Scope               []string
	Audience            string
	Nonce               string
	CodeChallenge       string
	CodeChallengeMethod string
	IdentityProvider    string
	AMR                 []string
	ACR                 string
	Claims              OIDCClaimsRequest
	UserID              string
	AuthTime            time.Time
	ExpiresAt           time.Time
}

type AccessToken struct {
	BrowserSessionID string
	Token            string
	JTI              string
	ClientID         string
	UserID           string
	PrincipalType    string
	Subject          string
	SessionFamilyID  string
	CredentialType   string
	CredentialID     string
	AdminAutomation  bool
	Scope            []string
	Audience         string
	Claims           OIDCClaimsRequest
	IssuedAt         time.Time
	NotBefore        time.Time
	ExpiresAt        time.Time
}

type PersonalAccessToken struct {
	ID                string
	UserID            string
	Name              string
	TokenHash         string
	TokenPrefix       string
	AdminEnabled      bool
	ExpiresAt         *time.Time
	RevokedAt         *time.Time
	LastUsedAt        *time.Time
	LastUsedIP        string
	LastUsedUserAgent string
	CreatedByUserID   string
	CreatedAt         time.Time
}

type RefreshToken struct {
	// Zero keeps the original shared browser policy; positive values are a login-time snapshot.
	SessionIdleTimeoutSeconds int
	BrowserSessionID          string
	ID                        string
	FamilyID                  string
	TokenHash                 string
	UserID                    string
	ClientID                  string
	Scope                     []string
	Audience                  string
	ExpiresAt                 time.Time
	FamilyExpiresAt           time.Time
	UsedAt                    *time.Time
	RevokedAt                 *time.Time
	ReplacedBy                string
	CreatedAt                 time.Time
	LastUsedAt                *time.Time
	LastUsedIP                string
	UserAgent                 string
}

type VerificationCode struct {
	Identifier     string
	Purpose        string
	LoginChallenge string
	ClientID       string
	Code           string
	ExpiresAt      time.Time
}

type LoginEvent struct {
	ID               string
	UserID           string
	ClientID         string
	IdentityProvider string
	Identifier       string
	IPAddress        string
	UserAgent        string
	Success          bool
	FailureReason    string
	CreatedAt        time.Time
}

type UserSession struct {
	FamilyID   string
	UserID     string
	ClientID   string
	Scope      []string
	CreatedAt  time.Time
	LastUsedAt time.Time
	ExpiresAt  time.Time
	RevokedAt  *time.Time
	LastUsedIP string
	UserAgent  string
	Active     bool
}

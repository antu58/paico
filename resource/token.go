package resource

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/antu58/skiff/packages/gatewayauth"
	"github.com/antu58/skiff/packages/protocol"
	"github.com/antu58/skiff/resource/account"
)

type claims struct {
	UserID  string `json:"uid"`
	Subject string `json:"sub"`
	Expires int64  `json:"exp"`
	ID      string `json:"jti"`
	Purpose string `json:"purpose,omitempty"`
}

const tokenLifetime = 15 * time.Minute

func (a *Service) signature(body string) []byte {
	h := hmac.New(sha256.New, []byte(a.secret))
	h.Write([]byte("skiff-resource/v1." + body))
	return h.Sum(nil)
}
func (a *Service) sign(c claims) string {
	b, err := json.Marshal(c)
	must(err)
	body := base64.RawURLEncoding.EncodeToString(b)
	return body + "." + base64.RawURLEncoding.EncodeToString(a.signature(body))
}
func (a *Service) verify(token string, now time.Time) (claims, bool) {
	var c claims
	body, sig, ok := strings.Cut(token, ".")
	if !ok || len(token) > 16384 {
		return c, false
	}
	signature, err := base64.RawURLEncoding.Strict().DecodeString(sig)
	if err != nil || !hmac.Equal(signature, a.signature(body)) {
		return c, false
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(body)
	if err != nil || json.Unmarshal(payload, &c) != nil {
		return c, false
	}
	return c, validID.MatchString(c.UserID) && c.Subject != "" && validID.MatchString(c.ID) && c.Expires > now.Unix()
}
func (a *Service) internal(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		require(hmac.Equal([]byte(gatewayauth.SingleHeader(r, "Authorization")), []byte("Bearer "+a.secret)), 401, "resource service credential required")
		h(w, r)
	}
}
func (a *Service) issue(w http.ResponseWriter, r *http.Request) {
	i := readInputLimit(w, r, 16<<10)
	c := claims{UserID: safeID(i.str("user_id")), Subject: required(i.str("subject")), ID: id(), Expires: time.Now().Add(tokenLifetime).Unix(), Purpose: i.str("purpose")}
	require(c.Purpose == "" || c.Purpose == "bot_chat" || c.Purpose == "worker" || c.Purpose == "api", 400, "invalid fuel purpose")
	require(exists(r.Context(), a.db, "SELECT 1 FROM users WHERE id=$1 AND subject=$2", c.UserID, c.Subject), 403, "user access denied")
	policy, ok := a.admitModel(w, r, c.UserID)
	if !ok {
		return
	}
	jsonOut(w, 200, protocol.FuelGrant{Policy: policy, Token: a.sign(c), Catalog: a.catalog()})
}

func (a *Service) admitModel(w http.ResponseWriter, r *http.Request, user string) (account.Policy, bool) {
	p, denial, err := (account.LLMQuotaGuard{DB: a.db}).Admission(r.Context(), user)
	must(err)
	if denial == nil {
		return p, true
	}
	status := 429
	if denial.Code == "LLM_ACCESS_DISABLED" {
		status = 403
	}
	jsonOut(w, status, denial)
	return p, false
}

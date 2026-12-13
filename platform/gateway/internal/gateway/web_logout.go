package gateway

import (
	"errors"
	"io"
	"net/http"
)

func (wa *webAccess) endBrowserSession(r *http.Request, session webSession) error {
	endpoint := joinURLPath(wa.gateway.identity.baseURL, "/api/logout")
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Cookie", r.Header.Get("Cookie"))
	req.Header.Set("Origin", wa.cfg.PublicOrigin)
	req.Header.Set("Accept", "application/json")
	if wa.cfg.PublicOrigin != wa.cfg.Issuer {
		req.Header.Set("Authorization", "Bearer "+session.AccessToken)
	}
	resp, err := wa.gateway.identity.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxIdentityResponseBytes))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return errors.New("Identity browser logout failed")
	}
	return nil
}

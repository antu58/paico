package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestNewOTPOutlivesOriginalLoginPageDeadline(t *testing.T) {
	identity, server, smtp := newTestServer(t, Config{Issuer: "http://identity.test"}, testClient(testClientID, testClientSecret, testClientRedirectURI))
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	challenge := ssoLoginChallenge(t, client, server.URL, testClientID, testClientRedirectURI, "")
	state, err := identity.store.LoginRequest(challenge, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// An old login page is still valid when the user asks for a fresh code.
	state.ExpiresAt = time.Now().Add(1500 * time.Millisecond)
	if err := identity.store.SaveLoginRequest(state); err != nil {
		t.Fatal(err)
	}
	code := requestVerificationCode(t, server.URL, smtp, "lifetime@example.com", challenge)
	renewed, err := identity.store.LoginRequest(challenge, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !renewed.ExpiresAt.After(state.ExpiresAt) || !reflect.DeepEqual(renewed.AuthRequest, state.AuthRequest) {
		t.Fatal("OTP must extend only the deadline, preserving OAuth binding")
	}
	time.Sleep(time.Until(state.ExpiresAt) + 20*time.Millisecond)
	payload, _ := json.Marshal(map[string]string{"login_challenge": challenge, "identifier": "lifetime@example.com", "verification_code": code})
	req := httptest.NewRequest(http.MethodPost, "/login", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	result := httptest.NewRecorder()
	identity.handleLogin(result, req)
	if result.Code != http.StatusOK {
		t.Fatalf("fresh OTP rejected after original deadline: %d %s", result.Code, result.Body.String())
	}
	if _, err := identity.store.LoginRequest(challenge, time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatal("successful challenge must remain consumed")
	}
}

func TestOTPDoesNotReviveConsumedOrChangedLoginTransaction(t *testing.T) {
	identity, _, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	state := LoginRequestState{Challenge: randomToken(32), AuthRequest: authorizeRequest{ClientID: testClientID}, ExpiresAt: time.Now().Add(time.Minute)}
	if err := identity.store.SaveLoginRequest(state); err != nil {
		t.Fatal(err)
	}
	code := VerificationCode{Identifier: "race@example.com", Purpose: "login", LoginChallenge: state.Challenge, ClientID: testClientID, Code: "123456", ExpiresAt: time.Now().Add(2 * time.Minute)}
	if _, err := identity.store.ConsumeLoginRequest(state.Challenge, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := identity.store.SaveLoginVerificationCode(state, code); !errors.Is(err, ErrExpired) {
		t.Fatalf("consumed transaction revived: %v", err)
	}
	if identity.store.VerifyCode(code.Identifier, "login", state.Challenge, testClientID, code.Code, time.Now()) {
		t.Fatal("code was issued for consumed transaction")
	}
	newer := state
	newer.ExpiresAt = time.Now().Add(3 * time.Minute)
	if err := identity.store.SaveLoginRequest(newer); err != nil {
		t.Fatal(err)
	}
	if err := identity.store.SaveLoginVerificationCode(state, code); !errors.Is(err, ErrExpired) {
		t.Fatalf("concurrent transaction overwritten: %v", err)
	}
	retained, err := identity.store.LoginRequest(state.Challenge, time.Now())
	if err != nil || !retained.ExpiresAt.Equal(newer.ExpiresAt) {
		t.Fatal("newer state changed")
	}
}

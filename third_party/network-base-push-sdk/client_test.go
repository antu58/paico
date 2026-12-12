package pushsdk

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClient_AppKey_And_GetMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Push-App-Key") != "nbp_test_key" {
			t.Fatalf("unexpected X-Push-App-Key: %q", r.Header.Get("X-Push-App-Key"))
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/messages":
			if r.Header.Get("Idempotency-Key") != "idem-1" {
				t.Fatalf("missing Idempotency-Key header")
			}
			var body SendRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.AppID != "skiff" || body.Title != "新消息" {
				t.Fatalf("unexpected send body: %+v", body)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(MessageResponse{
				Message: Message{MessageID: "msg_101", AppID: "skiff"},
				Summary: DeliverySummary{Total: 1, Queued: 1},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/messages/msg_101":
			_ = json.NewEncoder(w).Encode(MessageResponse{
				Message: Message{MessageID: "msg_101", AppID: "skiff"},
				Summary: DeliverySummary{Total: 1, Sent: 1},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := NewClient(srv.URL, WithAppKey("nbp_test_key"), WithDefaultAppID("skiff"), WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	sent, err := client.Send(context.Background(), SendRequest{
		IdempotencyKey:            "idem-1",
		UserIDs:                   []string{"u-1"},
		Title:                     "新消息",
		Body:                      "你好",
		DeepLink:                  "skiff://chat/1",
		SuppressIfActivePlatforms: []string{"desktop", "web"},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if sent.Message.MessageID != "msg_101" || sent.Summary.Queued != 1 {
		t.Fatalf("unexpected send response: %+v", sent)
	}

	got, err := client.GetMessage(context.Background(), "msg_101")
	if err != nil {
		t.Fatalf("GetMessage: %v", err)
	}
	if got.Summary.Sent != 1 {
		t.Fatalf("unexpected get response: %+v", got)
	}
}

func TestClient_KubernetesTokenFile_HotReload_And_Errors(t *testing.T) {
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenPath, []byte("k8s-token-v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var seenAuth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") == "Kubernetes k8s-token-v1" {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"message":{"message_id":"msg_1","app_id":"skiff"},"summary":{"total":1,"queued":1}}`))
			return
		}
		if r.Header.Get("Authorization") == "Kubernetes k8s-token-v2" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"app_forbidden","message":"forbidden"}}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	client, err := NewClient(srv.URL, WithKubernetesTokenFile(tokenPath), WithDefaultAppID("skiff"), WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := client.Send(context.Background(), SendRequest{UserIDs: []string{"u-1"}, Title: "v1"}); err != nil {
		t.Fatalf("first send failed: %v", err)
	}

	// Simulate kubelet rotating the projected token with a new mtime.
	future := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(tokenPath, []byte("k8s-token-v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tokenPath, future, future); err != nil {
		t.Fatal(err)
	}

	_, err = client.Send(context.Background(), SendRequest{UserIDs: []string{"u-1"}, Title: "v2"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden || apiErr.Code != "app_forbidden" {
		t.Fatalf("expected 403 APIError after token rotation, got %v", err)
	}
	if len(seenAuth) != 2 || seenAuth[0] != "Kubernetes k8s-token-v1" || seenAuth[1] != "Kubernetes k8s-token-v2" {
		t.Fatalf("expected rotated k8s tokens, got %+v", seenAuth)
	}
}

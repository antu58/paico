package files

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPersonalUploadPermissionOwnershipAndNoDeletePrivilege(t *testing.T) {
	service := testService(t, Config{DefaultChunkSize: 4, MaxChunkSize: 8, MaxManagedBytes: 1024, DataPublicBaseURL: "http://data.test"})
	org := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Permissions []string `json:"permissions"`
			Principal   struct {
				Sub string `json:"sub"`
			} `json:"principal"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		allowed := len(body.Permissions) == 1 && body.Permissions[0] == "file.file.upload" && body.Principal.Sub != "denied"
		_ = json.NewEncoder(w).Encode(map[string]any{"allowed": allowed, "checks": []any{map[string]any{"permission": body.Permissions[0], "allowed": allowed}}})
	}))
	defer org.Close()
	cidrs, err := ParseCIDRs("192.0.2.0/24")
	if err != nil {
		t.Fatal(err)
	}
	api := (&HTTPServer{
		Service: service,
		Auth: NewAuthenticator(AuthConfig{
			GatewayService:      "file-service",
			TrustedGatewayCIDRs: cidrs,
			IdentityIssuer:      "https://upload.test",
			OrganizationURL:     org.URL,
			OrganizationToken:   strings.Repeat("t", 32),
		}),
	}).ControlHandler()
	call := func(method, path, operation, sub string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		for k, v := range map[string]string{
			"Content-Type":              "application/json",
			"Idempotency-Key":           "evidence",
			"X-Gateway-Service":         "file-service",
			"X-Gateway-Operation-ID":    operation,
			"X-Gateway-Authenticated":   "true",
			"X-Gateway-Principal-Type":  "user",
			"X-Gateway-Context-Version": "1",
			"X-User-Issuer":             "https://upload.test",
			"X-User-Subject":            sub,
			"X-User-Token-Expires-At":   time.Now().Add(5 * time.Minute).UTC().Format(time.RFC3339),
		} {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	content := []byte("png")
	body, _ := json.Marshal(CreateBatchRequest{Namespace: "fire-task-feedback", Files: []FileDeclaration{{ItemKey: "evidence", Role: "feedback", OriginalName: "scene.png", MimeType: "image/png", SizeBytes: 3, ExpectedChecksum: testChecksum(content)}}})
	if w := call("POST", "/v1/my-batches", "fileManagementCreatePersonalBatch", "denied", body); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := call("POST", "/v1/my-batches", "fileManagementCreatePersonalBatch", "crew", body)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var created BatchResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	entry := created.Files[0]
	if _, _, err := service.PutChunk(entry.Credential.Token, entry.Upload.ID, 0, testDigest(content), bytes.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.FinalizeUpload(entry.Credential.Token, entry.Upload.ID); err != nil {
		t.Fatal(err)
	}
	waitUpload(t, service, entry.Upload.ID, "COMPLETED")
	path := "/v1/my-batches/" + created.Batch.ID + "/complete"
	if w := call("POST", path, "fileManagementCompletePersonalBatch", "other", nil); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("POST", path, "fileManagementCompletePersonalBatch", "crew", nil); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("DELETE", "/v1/batches/"+created.Batch.ID, "fileManagementDeleteBatch", "crew", nil); w.Code != 403 {
		t.Fatal("upload grant allowed delete", w.Code)
	}
}

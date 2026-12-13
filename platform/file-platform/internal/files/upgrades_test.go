package files

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/platform/file-platform/migrations"
)

func uploadSingleFile(t *testing.T, service *Service, actor Principal, key, name, mimeType string, content []byte) (BatchResponse, FileWithUpload) {
	t.Helper()
	created, _, err := service.CreateBatch(actor, key, CreateBatchRequest{
		Namespace: "test-ns",
		Files: []FileDeclaration{{
			ItemKey:          "item",
			Role:             "ARTIFACT",
			OriginalName:     name,
			MimeType:         mimeType,
			SizeBytes:        int64(len(content)),
			ExpectedChecksum: testChecksum(content),
		}},
	})
	if err != nil {
		t.Fatalf("create batch %s: %v", key, err)
	}
	entry := created.Files[0]
	for idx := 0; idx < entry.Upload.ChunkCount; idx++ {
		start := idx * int(entry.Upload.ChunkSizeBytes)
		end := min(start+int(entry.Upload.ChunkSizeBytes), len(content))
		if _, _, err := service.PutChunk(entry.Credential.Token, entry.Upload.ID, idx, testDigest(content[start:end]), bytes.NewReader(content[start:end])); err != nil {
			t.Fatalf("put chunk %d: %v", idx, err)
		}
	}
	if _, _, err := service.FinalizeUpload(entry.Credential.Token, entry.Upload.ID); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	waitBatch(t, service, created.Batch.ID, BatchReady)
	if _, err := service.CompleteBatch(created.Batch.ID); err != nil {
		t.Fatalf("complete batch: %v", err)
	}
	return created, entry
}

func TestPermanentRetentionSurvivesSweepAndBlocksDeleteUntilReleased(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	service := testService(t, Config{
		Clock:             func() time.Time { return now },
		DefaultChunkSize:  16,
		MaxChunkSize:      64,
		RetentionTTL:      5 * time.Minute,
		UnboundDraftTTL:   24 * time.Hour,
		DataPublicBaseURL: "http://data.test",
	})
	actor := Principal{Type: "SERVICE", ID: "system:serviceaccount:prod:fire-ops", Issuer: "https://k8s.test"}

	boundBatch, boundEntry := uploadSingleFile(t, service, actor, "bound-file", "evidence.mp4", "video/mp4", []byte("permanent-video"))
	draftBatch, draftEntry := uploadSingleFile(t, service, actor, "draft-file", "draft.mp4", "video/mp4", []byte("temporary-draft"))
	_ = draftBatch

	org := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"allowed":   true,
			"principal": map[string]string{"issuer": "https://k8s.test", "sub": "system:serviceaccount:prod:fire-ops"},
			"checks":    []any{map[string]any{"permission": "file.file.retain", "allowed": true}},
		})
	}))
	defer org.Close()

	httpAPI := &HTTPServer{
		Service: service,
		Auth: NewAuthenticator(AuthConfig{
			OrganizationURL:   org.URL,
			OrganizationToken: strings.Repeat("k", 32),
		}),
	}

	// Bind permanent retention via POST /v1/files/{id}/retain
	retainBody := `{"permanent":true,"holder":"fire-incident:inc-42"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/files/"+boundEntry.File.ID+"/retain", strings.NewReader(retainBody))
	req.Header.Set("Authorization", "Kubernetes projected-fire-ops-token-123456")
	rec := httptest.NewRecorder()
	httpAPI.ControlHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST retain status=%d body=%s", rec.Code, rec.Body.String())
	}
	var ret Retention
	if err := json.Unmarshal(rec.Body.Bytes(), &ret); err != nil {
		t.Fatal(err)
	}
	if !ret.Permanent || ret.ExpiresAt != nil || ret.HolderLabel != "fire-incident:inc-42" {
		t.Fatalf("unexpected permanent retention: %+v", ret)
	}

	// Idempotent re-bind returns same ID without conflict.
	req2 := httptest.NewRequest(http.MethodPost, "/v1/files/"+boundEntry.File.ID+"/retain", strings.NewReader(retainBody))
	req2.Header.Set("Authorization", "Kubernetes projected-fire-ops-token-123456")
	rec2 := httptest.NewRecorder()
	httpAPI.ControlHandler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("idempotent re-bind failed: status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	var ret2 Retention
	if err := json.Unmarshal(rec2.Body.Bytes(), &ret2); err != nil {
		t.Fatal(err)
	}
	if ret2.ID != ret.ID || !ret2.Permanent || ret2.ExpiresAt != nil {
		t.Fatalf("idempotent re-bind mismatch: %+v vs %+v", ret2, ret)
	}

	// Same holder label on a second file must NOT collide.
	_, otherEntry := uploadSingleFile(t, service, actor, "bound-file-2", "evidence2.mp4", "video/mp4", []byte("second-video"))
	retOther, err := service.RetainFileWithOptions(actor, otherEntry.File.ID, RetainFileRequest{Permanent: true, Holder: "fire-incident:inc-42"})
	if err != nil || retOther.ID == ret.ID || !retOther.Permanent {
		t.Fatalf("same holder on different file failed: %+v err=%v", retOther, err)
	}

	// Legacy TTL retention via ttlSeconds still expires cleanly.
	ttlRet, err := service.RetainFileWithOptions(actor, draftEntry.File.ID, RetainFileRequest{TTLSeconds: 60, Holder: "short-task"})
	if err != nil || ttlRet.Permanent || ttlRet.ExpiresAt == nil || !ttlRet.ExpiresAt.Equal(now.Add(60*time.Second)) {
		t.Fatalf("unexpected ttl retention: %+v err=%v", ttlRet, err)
	}

	// Advance clock by 10 years and sweep!
	now = now.Add(10 * 365 * 24 * time.Hour)
	if err := service.SweepExpired(); err != nil {
		t.Fatalf("sweep expired: %v", err)
	}

	// Unbound draft (whose 60s TTL expired) MUST be swept by UnboundDraftTTL!
	if _, err := service.GetFile(draftEntry.File.ID); faultCode(err) != "file_not_found" {
		t.Fatalf("expected unbound draft to be garbage collected, got %v", err)
	}

	// Permanently bound file MUST survive 10 years and still block DeleteFile/DeleteBatch!
	if _, err := service.GetFile(boundEntry.File.ID); err != nil {
		t.Fatalf("permanently retained file was swept: %v", err)
	}
	if err := service.DeleteFile(actor, boundEntry.File.ID, "should fail"); faultCode(err) != "file_retained" {
		t.Fatalf("expected file_retained on DeleteFile, got %v", err)
	}
	if err := service.DeleteBatch(actor, boundBatch.Batch.ID, "should fail"); faultCode(err) != "file_retained" {
		t.Fatalf("expected file_retained on DeleteBatch, got %v", err)
	}

	// Release via POST /v1/files/{id}/release with matching holder.
	relReq := httptest.NewRequest(http.MethodPost, "/v1/files/"+boundEntry.File.ID+"/release", strings.NewReader(`{"holder":"fire-incident:inc-42"}`))
	relReq.Header.Set("Authorization", "Kubernetes projected-fire-ops-token-123456")
	relRec := httptest.NewRecorder()
	httpAPI.ControlHandler().ServeHTTP(relRec, relReq)
	if relRec.Code != http.StatusNoContent {
		t.Fatalf("POST release status=%d body=%s", relRec.Code, relRec.Body.String())
	}

	// Now deletion succeeds!
	if err := service.DeleteFile(actor, boundEntry.File.ID, "released cleanup"); err != nil {
		t.Fatalf("delete after release failed: %v", err)
	}
}

func TestDataPlaneXSSProtectionHeadersAndAttachmentEnforcement(t *testing.T) {
	service := testService(t, Config{DefaultChunkSize: 64, MaxChunkSize: 64, DataPublicBaseURL: "http://data.test"})
	actor := Principal{Type: "SERVICE", ID: "system:serviceaccount:prod:web"}
	httpAPI := &HTTPServer{Service: service, AllowedOrigins: map[string]bool{}}

	cases := []struct {
		name            string
		filename        string
		mimeType        string
		query           string
		wantDisposition string
	}{
		{"png inline", "photo.png", "image/png", "", "inline"},
		{"jpeg inline", "photo.jpg", "image/jpeg", "", "inline"},
		{"webp inline", "photo.webp", "image/webp", "", "inline"},
		{"gif inline", "anim.gif", "image/gif", "", "inline"},
		{"mp4 inline", "clip.mp4", "video/mp4", "", "inline"},
		{"webm inline", "clip.webm", "video/webm", "", "inline"},
		{"pdf inline", "doc.pdf", "application/pdf", "", "inline"},
		{"plain text inline", "notes.txt", "text/plain; charset=utf-8", "", "inline"},
		{"png forced download", "photo.png", "image/png", "?download=1", "attachment"},
		{"html forced attachment", "evil.html", "text/html", "", "attachment"},
		{"html with charset forced attachment", "evil2.html", "text/html; charset=utf-8", "", "attachment"},
		{"svg forced attachment", "xss.svg", "image/svg+xml", "", "attachment"},
		{"xhtml forced attachment", "xss.xhtml", "application/xhtml+xml", "", "attachment"},
		{"javascript forced attachment", "xss.js", "application/javascript", "", "attachment"},
		{"text javascript forced attachment", "xss2.js", "text/javascript", "", "attachment"},
		{"xml forced attachment", "data.xml", "application/xml", "", "attachment"},
		{"octet stream forced attachment", "bin.dat", "application/octet-stream", "", "attachment"},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, entry := uploadSingleFile(t, service, actor, fmt.Sprintf("xss-%d", i), tc.filename, tc.mimeType, []byte("<script>alert(1)</script>"))
			cred, err := service.CreateReadCredential(actor, entry.File.ID)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, "/v1/files/"+entry.File.ID+"/content"+tc.query, nil)
			req.Header.Set("Authorization", "Bearer "+cred.Token)
			rec := httptest.NewRecorder()
			httpAPI.DataHandler().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("X-Content-Type-Options=%q want nosniff", got)
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != "sandbox" {
				t.Fatalf("Content-Security-Policy=%q want sandbox", got)
			}
			disp := rec.Header().Get("Content-Disposition")
			if !strings.HasPrefix(disp, tc.wantDisposition) {
				t.Fatalf("Content-Disposition=%q want prefix %q", disp, tc.wantDisposition)
			}
		})
	}
}

func TestGatewayAuthHardeningRejectsWorkloadExpiryIssuerAndEmptyCIDR(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	cidrs, err := ParseCIDRs("192.0.2.0/24")
	if err != nil {
		t.Fatal(err)
	}

	baseReq := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/v1/files", nil)
		r.RemoteAddr = "192.0.2.10:54321"
		r.Header.Set("X-Gateway-Service", "file-service")
		r.Header.Set("X-Gateway-Operation-ID", "fileManagementListFiles")
		r.Header.Set("X-Gateway-Authenticated", "true")
		r.Header.Set("X-Gateway-Context-Version", "1")
		r.Header.Set("X-Gateway-Principal-Type", "user")
		r.Header.Set("X-Gateway-Issuer", "https://identity.test")
		r.Header.Set("X-User-Issuer", "https://identity.test")
		r.Header.Set("X-User-Subject", "admin-1")
		r.Header.Set("X-User-Token-Expires-At", now.Add(5*time.Minute).Format(time.RFC3339))
		return r
	}

	// 1. Empty TrustedGatewayCIDRs denies by default.
	denyByDefault := NewAuthenticator(AuthConfig{
		GatewayService: "file-service",
		IdentityIssuer: "https://identity.test",
		Clock:          func() time.Time { return now },
	})
	if _, err := denyByDefault.Authenticate(baseReq(), "fileManagementListFiles"); faultCode(err) != "untrusted_gateway" {
		t.Fatalf("empty CIDRs should deny by default, got %v", err)
	}

	// 2. Explicit AllowInsecureAnyGateway allows when CIDRs empty.
	devAllow := NewAuthenticator(AuthConfig{
		GatewayService:          "file-service",
		IdentityIssuer:          "https://identity.test",
		AllowInsecureAnyGateway: true,
		Clock:                   func() time.Time { return now },
	})
	if _, err := devAllow.Authenticate(baseReq(), "fileManagementListFiles"); err != nil {
		t.Fatalf("devAllow failed: %v", err)
	}

	auth := NewAuthenticator(AuthConfig{
		GatewayService:      "file-service",
		TrustedGatewayCIDRs: cidrs,
		IdentityIssuer:      "https://identity.test",
		Clock:               func() time.Time { return now },
	})

	// Valid user request succeeds.
	if p, err := auth.Authenticate(baseReq(), "fileManagementListFiles"); err != nil || p.Type != "USER" {
		t.Fatalf("valid gateway user failed: %+v err=%v", p, err)
	}

	// Rejects principal_type == "workload".
	rWorkload := baseReq()
	rWorkload.Header.Set("X-Gateway-Principal-Type", "workload")
	if _, err := auth.Authenticate(rWorkload, "fileManagementListFiles"); faultCode(err) != "invalid_principal_type" {
		t.Fatalf("workload principal type should be rejected, got %v", err)
	}

	// Rejects X-Workload-Subject header even if principal_type is user.
	rWorkloadHdr := baseReq()
	rWorkloadHdr.Header.Set("X-Workload-Subject", "workload:spoof")
	if _, err := auth.Authenticate(rWorkloadHdr, "fileManagementListFiles"); faultCode(err) != "unsupported_workload_header" {
		t.Fatalf("X-Workload-Subject header should be rejected, got %v", err)
	}

	// Rejects missing X-User-Token-Expires-At.
	rMissingExp := baseReq()
	rMissingExp.Header.Del("X-User-Token-Expires-At")
	if _, err := auth.Authenticate(rMissingExp, "fileManagementListFiles"); faultCode(err) != "expired_user_context" {
		t.Fatalf("missing X-User-Token-Expires-At should be rejected, got %v", err)
	}

	// Rejects expired X-User-Token-Expires-At.
	rExpired := baseReq()
	rExpired.Header.Set("X-User-Token-Expires-At", now.Add(-time.Second).Format(time.RFC3339))
	if _, err := auth.Authenticate(rExpired, "fileManagementListFiles"); faultCode(err) != "expired_user_context" {
		t.Fatalf("expired X-User-Token-Expires-At should be rejected, got %v", err)
	}

	// Rejects issuer != IdentityIssuer.
	rBadIssuer := baseReq()
	rBadIssuer.Header.Set("X-Gateway-Issuer", "https://rogue-issuer.test")
	rBadIssuer.Header.Set("X-User-Issuer", "https://rogue-issuer.test")
	if _, err := auth.Authenticate(rBadIssuer, "fileManagementListFiles"); faultCode(err) != "invalid_issuer" {
		t.Fatalf("mismatched issuer should be rejected, got %v", err)
	}

	// Rejects untrusted peer IP.
	rUntrusted := baseReq()
	rUntrusted.RemoteAddr = "203.0.113.5:1234"
	if _, err := auth.Authenticate(rUntrusted, "fileManagementListFiles"); faultCode(err) != "untrusted_gateway" {
		t.Fatalf("untrusted remote IP should be rejected, got %v", err)
	}
}

func TestOutboundKubernetesProjectedTokenAndRotation(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte("projected-file-service-token-v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var observedAuthHeader, observedStaticHeader, observedCallerHeader string
	org := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observedAuthHeader = r.Header.Get("Authorization")
		observedStaticHeader = r.Header.Get("X-Organization-Internal-Token")
		observedCallerHeader = r.Header.Get("X-Internal-Service")
		switch r.URL.Path {
		case "/internal/v1/service-authorization/check":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"allowed":   true,
				"principal": map[string]string{"issuer": "https://k8s.test", "sub": "system:serviceaccount:prod:uav"},
				"checks":    []any{map[string]any{"permission": "file.file.upload", "allowed": true}},
			})
		case "/internal/v1/authorization/check":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"allowed": true,
				"checks":  []any{map[string]any{"permission": "file.file.manage", "allowed": true}},
			})
		default:
			w.WriteHeader(404)
		}
	}))
	defer org.Close()

	cidrs, _ := ParseCIDRs("192.0.2.0/24")
	auth := NewAuthenticator(AuthConfig{
		OrganizationURL:          org.URL,
		OrganizationToken:        strings.Repeat("x", 32), // Must NOT be used when ServiceIdentityTokenFile is set!
		ServiceIdentityTokenFile: tokenPath,
		GatewayService:           "file-service",
		TrustedGatewayCIDRs:      cidrs,
		IdentityIssuer:           "https://identity.test",
	})

	// Inbound Kubernetes token triggers /internal/v1/service-authorization/check with outbound Kubernetes token.
	r := httptest.NewRequest(http.MethodPost, "/v1/batches", nil)
	r.Header.Set("Authorization", "Kubernetes uav-projected-token-abcdef")
	p, err := auth.Authenticate(r, "fileManagementCreateBatch")
	if err != nil || p.Type != "SERVICE" || p.ID != "system:serviceaccount:prod:uav" {
		t.Fatalf("k8s service auth failed: %+v err=%v", p, err)
	}
	if observedAuthHeader != "Kubernetes projected-file-service-token-v1" || observedStaticHeader != "" || observedCallerHeader != "" {
		t.Fatalf("unexpected outbound headers: auth=%q static=%q caller=%q", observedAuthHeader, observedStaticHeader, observedCallerHeader)
	}

	// Rotate token file on disk and verify next request uses v2 immediately (no caching).
	if err := os.WriteFile(tokenPath, []byte("projected-file-service-token-v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	rUser := httptest.NewRequest(http.MethodDelete, "/v1/files/abc", nil)
	rUser.RemoteAddr = "192.0.2.5:1111"
	rUser.Header.Set("X-Gateway-Service", "file-service")
	rUser.Header.Set("X-Gateway-Operation-ID", "fileManagementDeleteFile")
	rUser.Header.Set("X-Gateway-Authenticated", "true")
	rUser.Header.Set("X-Gateway-Context-Version", "1")
	rUser.Header.Set("X-Gateway-Principal-Type", "user")
	rUser.Header.Set("X-Gateway-Issuer", "https://identity.test")
	rUser.Header.Set("X-User-Subject", "admin-1")
	rUser.Header.Set("X-User-Token-Expires-At", time.Now().Add(time.Minute).UTC().Format(time.RFC3339))
	if _, err := auth.Authenticate(rUser, "fileManagementDeleteFile"); err != nil {
		t.Fatalf("user auth with rotated k8s outbound token failed: %v", err)
	}
	if observedAuthHeader != "Kubernetes projected-file-service-token-v2" || observedStaticHeader != "" {
		t.Fatalf("token rotation not observed: auth=%q static=%q", observedAuthHeader, observedStaticHeader)
	}

	// Missing token file must fail closed (503), NOT silently fall back to static token.
	_ = os.Remove(tokenPath)
	if _, err := auth.Authenticate(r, "fileManagementCreateBatch"); faultCode(err) != "authorization_unavailable" {
		t.Fatalf("missing projected token file must fail closed, got %v", err)
	}
}

func TestPackedLargeMD5UploadAndVerification(t *testing.T) {
	service, store := testServiceWithStore(t, Config{
		DefaultChunkSize:  8 << 20,
		MaxChunkSize:      20 << 20,
		DataPublicBaseURL: "http://data.test",
	})
	actor := Principal{Type: "SERVICE", ID: "system:serviceaccount:prod:uav"}
	// 16 MiB payload with MD5 declared checksum -> MUST enter packed path!
	data := bytes.Repeat([]byte("uav-md5-video-16"), 1<<20)
	if len(data) != 16<<20 {
		t.Fatalf("unexpected size %d", len(data))
	}
	req := CreateBatchRequest{
		Namespace:      "uav",
		ChunkSizeBytes: 8 << 20,
		Files: []FileDeclaration{{
			ItemKey:          "flight-video",
			Role:             "VIDEO",
			OriginalName:     "flight.mp4",
			MimeType:         "video/mp4",
			SizeBytes:        int64(len(data)),
			ExpectedChecksum: Checksum{Algorithm: ChecksumMD5, Value: testMD5(data)},
		}},
	}
	batch, _, err := service.CreateBatch(actor, "uav-large-md5", req)
	if err != nil {
		t.Fatal(err)
	}
	entry := batch.Files[0]
	if !store.state.PackedUploads[entry.Upload.ID] {
		t.Fatal("16 MiB MD5 file did not use packed upload path")
	}
	for i := 0; i < 2; i++ {
		part := data[i*(8<<20) : (i+1)*(8<<20)]
		if _, _, err := service.PutChunk(entry.Credential.Token, entry.Upload.ID, i, testDigest(part), bytes.NewReader(part)); err != nil {
			t.Fatalf("put chunk %d: %v", i, err)
		}
	}
	if _, started, err := service.FinalizeUpload(entry.Credential.Token, entry.Upload.ID); err != nil || !started {
		t.Fatalf("finalize: started=%v err=%v", started, err)
	}
	waitBatch(t, service, batch.Batch.ID, BatchReady)
	file, err := service.GetFile(entry.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	if file.Status != FileCompleted || file.SHA256 != testDigest(data) || file.ExpectedChecksum.Algorithm != ChecksumMD5 {
		t.Fatalf("unexpected verified large MD5 file: %+v", file)
	}
	// Verify object resides in large/objects/<fileID> and staging dir was removed.
	if _, err := os.Stat(store.packedObjectPath(entry.File.ID)); err != nil {
		t.Fatalf("packed object missing: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(store.packedPath(entry.Upload.ID))); !os.IsNotExist(err) {
		t.Fatalf("packed staging dir was not cleaned up: %v", err)
	}

	// Also verify mismatched 16 MiB MD5 fails verification cleanly!
	badReq := req
	badReq.Files = []FileDeclaration{req.Files[0]}
	badReq.Files[0].ExpectedChecksum = Checksum{Algorithm: ChecksumMD5, Value: testMD5([]byte("wrong"))}
	badBatch, _, err := service.CreateBatch(actor, "uav-large-md5-bad", badReq)
	if err != nil {
		t.Fatal(err)
	}
	badEntry := badBatch.Files[0]
	for i := 0; i < 2; i++ {
		part := data[i*(8<<20) : (i+1)*(8<<20)]
		if _, _, err := service.PutChunk(badEntry.Credential.Token, badEntry.Upload.ID, i, testDigest(part), bytes.NewReader(part)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := service.FinalizeUpload(badEntry.Credential.Token, badEntry.Upload.ID); err != nil {
		t.Fatal(err)
	}
	waitUpload(t, service, badEntry.Upload.ID, UploadFailed)
	if _, err := os.Stat(filepath.Dir(store.packedPath(badEntry.Upload.ID))); !os.IsNotExist(err) {
		t.Fatalf("failed packed MD5 staging dir not cleaned: %v", err)
	}
}

type blockingReader struct {
	started chan struct{}
	release chan struct{}
	data    *bytes.Reader
	once    sync.Once
}

func (r *blockingReader) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.started) })
	<-r.release
	return r.data.Read(p)
}

func TestFineGrainedLockAllowsConcurrentUploadsWithoutGlobalStall(t *testing.T) {
	service := testService(t, Config{DefaultChunkSize: 8, MaxChunkSize: 16, DataPublicBaseURL: "http://data.test"})
	actor := Principal{Type: "SERVICE", ID: "system:serviceaccount:prod:uav"}

	dataA := []byte("slow-upload-A")
	batchA, _, err := service.CreateBatch(actor, "slow-A", CreateBatchRequest{
		Namespace: "uav",
		Files:     []FileDeclaration{{ItemKey: "a", Role: "VIDEO", OriginalName: "a.mp4", MimeType: "video/mp4", SizeBytes: int64(len(dataA)), ExpectedChecksum: testChecksum(dataA)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	entryA := batchA.Files[0]

	slow := &blockingReader{
		started: make(chan struct{}),
		release: make(chan struct{}),
		data:    bytes.NewReader(dataA[:8]),
	}
	doneA := make(chan error, 1)
	go func() {
		_, _, err := service.PutChunk(entryA.Credential.Token, entryA.Upload.ID, 0, testDigest(dataA[:8]), slow)
		doneA <- err
	}()
	<-slow.started

	// While Upload A is blocked inside PutChunk reading r.Body, Upload B MUST
	// create batch, upload all chunks, finalize, and verify with zero stall!
	finishedB := make(chan struct{})
	go func() {
		defer close(finishedB)
		uploadSingleFile(t, service, actor, "fast-B", "b.mp4", "video/mp4", []byte("fast-upload-B"))
	}()

	select {
	case <-finishedB:
	case <-time.After(3 * time.Second):
		close(slow.release)
		t.Fatal("Upload B was blocked by slow Upload A (global lock regression)")
	}

	close(slow.release)
	if err := <-doneA; err != nil {
		t.Fatalf("slow upload A failed after release: %v", err)
	}
}

func TestPackedConcurrentLateChunkCannotCorruptPublishedObject(t *testing.T) {
	service, store := testServiceWithStore(t, Config{DefaultChunkSize: 8 << 20, MaxChunkSize: 20 << 20})
	actor := Principal{Type: "SERVICE", ID: "system:serviceaccount:prod:spatial"}
	data := bytes.Repeat([]byte("z"), 16<<20)
	req := largeRequest(int64(len(data)), testChecksum(data))
	req.ChunkSizeBytes = 8 << 20
	batch, _, err := service.CreateBatch(actor, "packed-race", req)
	if err != nil {
		t.Fatal(err)
	}
	entry := batch.Files[0]
	part0 := data[:8<<20]
	part1 := data[8<<20:]

	// Upload chunk 1 first.
	if _, _, err := service.PutChunk(entry.Credential.Token, entry.Upload.ID, 1, testDigest(part1), bytes.NewReader(part1)); err != nil {
		t.Fatal(err)
	}

	// Start a slow chunk 0 write; once it holds RLock, start FinalizeUpload concurrently.
	slow0 := &blockingReader{
		started: make(chan struct{}),
		release: make(chan struct{}),
		data:    bytes.NewReader(part0),
	}
	errCh := make(chan error, 1)
	go func() {
		_, _, err := service.PutChunk(entry.Credential.Token, entry.Upload.ID, 0, testDigest(part0), slow0)
		errCh <- err
	}()
	<-slow0.started

	finalizeDone := make(chan error, 1)
	go func() {
		_, _, err := service.FinalizeUpload(entry.Credential.Token, entry.Upload.ID)
		finalizeDone <- err
	}()

	// FinalizeUpload MUST wait for the in-flight chunk 0 writer (Lock waits on RLock).
	select {
	case err := <-finalizeDone:
		t.Fatalf("FinalizeUpload did not wait for in-flight PutChunk: err=%v", err)
	case <-time.After(50 * time.Millisecond):
	}

	// Release slow chunk 0 -> finishes & records receipt -> FinalizeUpload acquires Lock & succeeds!
	close(slow0.release)
	if err := <-errCh; err != nil {
		t.Fatalf("chunk 0 failed: %v", err)
	}
	if err := <-finalizeDone; err != nil {
		t.Fatalf("finalize failed after chunk 0 completed: %v", err)
	}
	waitBatch(t, service, batch.Batch.ID, BatchReady)

	// Any late PutChunk attempt after FinalizeUpload/verification MUST be rejected without touching the published file.
	corrupt := bytes.Repeat([]byte("X"), 8<<20)
	if _, _, err := service.PutChunk(entry.Credential.Token, entry.Upload.ID, 0, testDigest(corrupt), bytes.NewReader(corrupt)); faultCode(err) != "upload_not_open" {
		t.Fatalf("late chunk after finalize must return upload_not_open, got %v", err)
	}
	published, err := os.ReadFile(store.packedObjectPath(entry.File.ID))
	if err != nil || !bytes.Equal(published, data) {
		t.Fatalf("published packed object was corrupted: err=%v len=%d", err, len(published))
	}
}

func TestReadinessProbeChecksStorageAndStore(t *testing.T) {
	root := t.TempDir()
	store, err := OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(store, Config{MinimumFreeBytes: 0})
	api := &HTTPServer{Service: service}

	// Healthy readiness returns 200.
	rec := httptest.NewRecorder()
	api.ControlHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 ready, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Closed store makes /health/ready return 503.
	if err := service.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec2 := httptest.NewRecorder()
	api.ControlHandler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 after close, got %d body=%s", rec2.Code, rec2.Body.String())
	}
}

func TestMigrationSQLBaselineStructure(t *testing.T) {
	up := migrations.InitUpSQL
	down := migrations.InitDownSQL
	if strings.TrimSpace(up) == "" || strings.TrimSpace(down) == "" {
		t.Fatal("embedded migration SQL must not be empty")
	}
	for name, sqlText := range map[string]string{"up": up, "down": down} {
		upper := strings.ToUpper(sqlText)
		if !strings.Contains(upper, "BEGIN;") || !strings.Contains(upper, "COMMIT;") {
			t.Fatalf("%s migration must be wrapped in BEGIN/COMMIT", name)
		}
		if !strings.Contains(sqlText, "pg_advisory_xact_lock") {
			t.Fatalf("%s migration must acquire pg_advisory_xact_lock", name)
		}
		// Verify balanced parentheses.
		depth := 0
		for _, ch := range sqlText {
			switch ch {
			case '(':
				depth++
			case ')':
				depth--
				if depth < 0 {
					t.Fatalf("%s migration has unbalanced ')'", name)
				}
			}
		}
		if depth != 0 {
			t.Fatalf("%s migration has unbalanced '(' (depth=%d)", name, depth)
		}
	}

	requiredTables := []string{
		"schema_migrations",
		"batches",
		"files",
		"uploads",
		"packed_parts",
		"credentials",
		"retentions",
		"idempotency",
	}
	for _, table := range requiredTables {
		if !strings.Contains(up, "CREATE TABLE IF NOT EXISTS "+table) {
			t.Fatalf("up migration missing CREATE TABLE IF NOT EXISTS %s", table)
		}
		if !strings.Contains(down, "DROP TABLE IF EXISTS "+table) {
			t.Fatalf("down migration missing DROP TABLE IF EXISTS %s", table)
		}
	}
	if !strings.Contains(up, "permanent BOOLEAN NOT NULL DEFAULT FALSE") {
		t.Fatal("retentions table missing permanent column")
	}
	if !strings.Contains(up, "chk_retentions_expiry") {
		t.Fatal("retentions table missing permanent/expires_at check constraint")
	}
}

// TestPGStoreIntegration executes full lifecycle, permanent retention,
// pagination, search, concurrent chunk receipts, and migration down/up tests
// against a real PostgreSQL database when TEST_FILE_DATABASE_URL is provided.
func TestPGStoreIntegration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_FILE_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_FILE_DATABASE_URL not set; skipping live PostgreSQL integration test")
	}
	ctx := context.Background()
	if err := MigrateDown(ctx, dsn); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if err := MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	// Idempotent second MigrateUp must succeed cleanly.
	if err := MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("second migrate up failed: %v", err)
	}

	now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	store, err := OpenPGStore(ctx, t.TempDir(), dsn, true)
	if err != nil {
		t.Fatalf("open pg store: %v", err)
	}
	service := NewService(store, Config{
		Clock:             func() time.Time { return now },
		DefaultChunkSize:  4,
		MaxChunkSize:      16,
		MinimumFreeBytes:  0,
		RetentionTTL:      5 * time.Minute,
		UnboundDraftTTL:   24 * time.Hour,
		DataPublicBaseURL: "http://data.test",
	})
	defer service.Close(context.Background())

	if err := service.Ready(ctx); err != nil {
		t.Fatalf("pg service readiness failed: %v", err)
	}

	actor := Principal{Type: "SERVICE", ID: "system:serviceaccount:prod:uav", Issuer: "https://k8s.test"}
	batch, entry := uploadSingleFile(t, service, actor, "pg-file-1", "mission_01.mp4", "video/mp4", []byte("0123456789"))

	// Permanent retention survives 10-year sweep.
	ret, err := service.RetainFileWithOptions(actor, entry.File.ID, RetainFileRequest{Permanent: true, Holder: "uav:mission-1"})
	if err != nil || !ret.Permanent || ret.ExpiresAt != nil {
		t.Fatalf("pg permanent retain failed: %+v err=%v", ret, err)
	}
	_, draft := uploadSingleFile(t, service, actor, "pg-draft-1", "draft_01.mp4", "video/mp4", []byte("draft-bytes"))

	// ListBatchFiles with search, "%" escape, cursor, and invalid cursor.
	res, err := service.ListBatchFiles(FileFilters{Search: "mission_01", Limit: 10})
	if err != nil || res.TotalCount != 1 || len(res.Items) != 1 || res.Items[0].Batch.ID != batch.Batch.ID {
		t.Fatalf("pg search failed: %+v err=%v", res, err)
	}
	resPct, err := service.ListBatchFiles(FileFilters{Search: "%", Limit: 10})
	if err != nil || resPct.TotalCount != 0 {
		t.Fatalf("pg ILIKE percent escape failed: %+v err=%v", resPct, err)
	}
	if _, err := service.ListBatchFiles(FileFilters{Cursor: "nonexistent"}); faultCode(err) != "invalid_cursor" {
		t.Fatalf("pg invalid cursor expected, got %v", err)
	}
	page1, err := service.ListBatchFiles(FileFilters{Limit: 1, Page: 1})
	if err != nil || page1.TotalCount != 2 || len(page1.Items) != 1 || page1.NextCursor == "" {
		t.Fatalf("pg page 1 failed: %+v err=%v", page1, err)
	}
	page2, err := service.ListBatchFiles(FileFilters{Limit: 1, Cursor: page1.NextCursor})
	if err != nil || len(page2.Items) != 1 || page2.Items[0].Batch.ID == page1.Items[0].Batch.ID {
		t.Fatalf("pg cursor page 2 failed: %+v err=%v", page2, err)
	}
	listFiles, err := service.ListFiles(FileFilters{Namespace: "test-ns", Status: FileCompleted, Limit: 1})
	if err != nil || len(listFiles.Items) != 1 || listFiles.NextCursor == "" {
		t.Fatalf("pg listFiles page 1 failed: %+v err=%v", listFiles, err)
	}
	listFiles2, err := service.ListFiles(FileFilters{Namespace: "test-ns", Status: FileCompleted, Limit: 1, Cursor: listFiles.NextCursor})
	if err != nil || len(listFiles2.Items) != 1 || listFiles2.Items[0].ID == listFiles.Items[0].ID {
		t.Fatalf("pg listFiles page 2 failed: %+v err=%v", listFiles2, err)
	}

	// Read content via capability & signed download URL.
	cred, err := service.CreateReadCredential(actor, entry.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	dlURL, err := service.CreateDownloadURL(actor, entry.File.ID)
	if err != nil || !strings.HasSuffix(dlURL.URL, "/mission_01.mp4") {
		t.Fatalf("pg download url failed: %+v err=%v", dlURL, err)
	}
	f, meta, err := service.OpenContent(cred.Token, entry.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(f)
	f.Close()
	if string(body) != "0123456789" || meta.SHA256 != testDigest([]byte("0123456789")) {
		t.Fatalf("pg content mismatch: body=%q meta=%+v", body, meta)
	}

	// RenewUploadCredential + Conditional Delete on PG.
	condBatch, _, err := service.CreateBatch(actor, "pg-cond-del", CreateBatchRequest{
		Namespace: "test-ns",
		Files: []FileDeclaration{{
			ItemKey: "c", Role: "ARTIFACT", OriginalName: "c.txt", MimeType: "text/plain",
			SizeBytes: 3, ExpectedChecksum: testChecksum([]byte("abc")),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.RenewUploadCredential(actor, condBatch.Files[0].Upload.ID); err != nil {
		t.Fatalf("pg renew upload credential failed: %v", err)
	}
	if err := service.DeleteFileWithCondition(actor, condBatch.Files[0].File.ID, "cond cleanup", DeleteFileCondition{
		BatchID: condBatch.Batch.ID, UploadID: condBatch.Files[0].Upload.ID, Namespace: "test-ns",
	}); err != nil {
		t.Fatalf("pg conditional delete failed: %v", err)
	}

	// Sweep far in the future: draft is reclaimed, permanent file survives!
	now = now.Add(48 * time.Hour)
	if err := service.SweepExpired(); err != nil {
		t.Fatalf("pg sweep failed: %v", err)
	}
	if _, err := service.GetFile(draft.File.ID); faultCode(err) != "file_not_found" {
		t.Fatalf("pg unbound draft was not swept: %v", err)
	}
	if _, err := service.GetFile(entry.File.ID); err != nil {
		t.Fatalf("pg permanent file was swept: %v", err)
	}
	if err := service.DeleteBatch(actor, batch.Batch.ID, "blocked"); faultCode(err) != "file_retained" {
		t.Fatalf("pg permanent retention did not block delete: %v", err)
	}
	if err := service.ReleaseFileWithOptions(actor, entry.File.ID, ReleaseFileRequest{Holder: "uav:mission-1"}); err != nil {
		t.Fatalf("pg release failed: %v", err)
	}
	if err := service.DeleteBatch(actor, batch.Batch.ID, "cleanup"); err != nil {
		t.Fatalf("pg delete batch after release failed: %v", err)
	}
}

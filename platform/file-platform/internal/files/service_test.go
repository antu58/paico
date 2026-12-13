package files

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestBatchUploadIdempotencyRangeAndDelete(t *testing.T) {
	now := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
	service, _ := testServiceWithStore(t, Config{Clock: func() time.Time { return now }, DefaultChunkSize: 4, MaxChunkSize: 8, MaxManagedBytes: 1024, DataPublicBaseURL: "http://data.test"})
	actor := Principal{Type: "SERVICE", ID: "workload:test"}
	video := []byte("0123456789")
	annotation := []byte(`{"boxes":[]}`)
	request := CreateBatchRequest{
		Namespace:      "intelligence",
		OriginalSource: OriginalSource{DeviceType: "UAV", DeviceID: "aircraft-1"},
		ChunkSizeBytes: 4,
		Files: []FileDeclaration{
			{ItemKey: "video", Role: "VIDEO_CLIP", GroupKey: "event-1", OriginalName: "clip.mp4", MimeType: "video/mp4", SizeBytes: int64(len(video)), ExpectedChecksum: testChecksum(video)},
			{ItemKey: "boxes", Role: "ANNOTATION", GroupKey: "event-1", RelatedItemKey: "video", OriginalName: "boxes.json", MimeType: "application/json", SizeBytes: int64(len(annotation)), ExpectedChecksum: testChecksum(annotation)},
		},
	}
	created, isNew, err := service.CreateBatch(actor, "same-request", request)
	if err != nil || !isNew {
		t.Fatalf("create batch: new=%v err=%v", isNew, err)
	}
	if created.Batch.UploadChannel != UploadChannelInternalService {
		t.Fatalf("service batch upload channel=%q", created.Batch.UploadChannel)
	}
	retried, isNew, err := service.CreateBatch(actor, "same-request", request)
	if err != nil || isNew || retried.Batch.ID != created.Batch.ID {
		t.Fatalf("idempotent retry: new=%v err=%v", isNew, err)
	}
	changed := request
	changed.Namespace = "uav"
	if _, _, err := service.CreateBatch(actor, "same-request", changed); faultCode(err) != "idempotency_conflict" {
		t.Fatalf("expected idempotency conflict, got %v", err)
	}

	for index, content := range [][]byte{video, annotation} {
		entry := created.Files[index]
		for chunk := 0; chunk < entry.Upload.ChunkCount; chunk++ {
			start := chunk * int(entry.Upload.ChunkSizeBytes)
			end := min(start+int(entry.Upload.ChunkSizeBytes), len(content))
			receipt, stored, err := service.PutChunk(entry.Credential.Token, entry.Upload.ID, chunk, testDigest(content[start:end]), bytes.NewReader(content[start:end]))
			if err != nil || !stored || receipt.Index != chunk {
				t.Fatalf("put chunk %d: stored=%v err=%v", chunk, stored, err)
			}
			_, stored, err = service.PutChunk(entry.Credential.Token, entry.Upload.ID, chunk, testDigest(content[start:end]), bytes.NewReader(content[start:end]))
			if err != nil || stored {
				t.Fatalf("repeat chunk %d: stored=%v err=%v", chunk, stored, err)
			}
		}
		if _, started, err := service.FinalizeUpload(entry.Credential.Token, entry.Upload.ID); err != nil || !started {
			t.Fatalf("finalize: started=%v err=%v", started, err)
		}
	}
	waitBatch(t, service, created.Batch.ID, BatchReady)
	completed, err := service.CompleteBatch(created.Batch.ID)
	if err != nil || completed.Batch.Status != BatchCompleted {
		t.Fatalf("complete batch: %+v err=%v", completed.Batch, err)
	}

	read, err := service.CreateReadCredential(actor, created.Files[0].File.ID)
	if err != nil {
		t.Fatal(err)
	}
	httpAPI := &HTTPServer{Service: service, AllowedOrigins: map[string]bool{}}
	recorder := httptest.NewRecorder()
	httpRequest := httptest.NewRequest(http.MethodGet, "/v1/files/"+created.Files[0].File.ID+"/content", nil)
	httpRequest.Header.Set("Authorization", "Bearer "+read.Token)
	httpRequest.Header.Set("Range", "bytes=2-5")
	httpAPI.DataHandler().ServeHTTP(recorder, httpRequest)
	if recorder.Code != http.StatusPartialContent || recorder.Body.String() != "2345" {
		t.Fatalf("range response status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	download, err := service.CreateDownloadURL(actor, created.Files[0].File.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(download.URL, read.Token) || strings.Contains(download.URL, "?") || !strings.HasSuffix(download.URL, "/clip.mp4") {
		t.Fatalf("download URL does not contain an independent URL capability: %q", download.URL)
	}
	recorder = httptest.NewRecorder()
	httpRequest = httptest.NewRequest(http.MethodGet, download.URL, nil)
	httpRequest.Header.Set("Range", "bytes=6-9")
	httpAPI.DataHandler().ServeHTTP(recorder, httpRequest)
	if recorder.Code != http.StatusPartialContent || recorder.Body.String() != "6789" {
		t.Fatalf("signed URL range response status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	parsed, err := url.Parse(download.URL)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(parsed.Path, "/")
	urlToken := parts[len(parts)-2]
	legacyURL := "/v1/files/" + created.Files[0].File.ID + "/content?capability=" + url.QueryEscape(urlToken)
	for _, check := range []struct {
		name, method, target string
		authorization        string
		status               int
	}{
		{"head", http.MethodHead, download.URL, "", http.StatusOK},
		{"legacy query", http.MethodGet, legacyURL, "", http.StatusOK},
		{"wrong filename", http.MethodGet, strings.TrimSuffix(download.URL, "/clip.mp4") + "/wrong.kmz", "", http.StatusNotFound},
		{"wrong file", http.MethodGet, strings.Replace(download.URL, created.Files[0].File.ID, created.Files[1].File.ID, 1), "", http.StatusUnauthorized},
		{"wrong capability", http.MethodGet, strings.Replace(download.URL, urlToken, "invalid", 1), "", http.StatusUnauthorized},
		{"two capabilities", http.MethodGet, download.URL + "?capability=" + urlToken, "", http.StatusBadRequest},
		{"bearer and URL", http.MethodGet, download.URL, "Bearer " + read.Token, http.StatusBadRequest},
	} {
		t.Run(check.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(check.method, check.target, nil)
			if check.authorization != "" {
				request.Header.Set("Authorization", check.authorization)
			}
			httpAPI.DataHandler().ServeHTTP(recorder, request)
			if recorder.Code != check.status {
				t.Fatalf("status=%d expected=%d", recorder.Code, check.status)
			}
		})
	}

	retention, err := service.RetainFile(actor, created.Files[0].File.ID, "analysis-task-1")
	if err != nil || retention.FileID != created.Files[0].File.ID || retention.ExpiresAt == nil || !retention.ExpiresAt.After(retention.CreatedAt) {
		t.Fatalf("retain file: %+v err=%v", retention, err)
	}
	now = now.Add(time.Minute)
	renewed, err := service.RetainFile(actor, created.Files[0].File.ID, retention.ID)
	if err != nil || !renewed.CreatedAt.Equal(retention.CreatedAt) || renewed.ExpiresAt == nil || !renewed.ExpiresAt.After(*retention.ExpiresAt) {
		t.Fatalf("renew retention: %+v err=%v", renewed, err)
	}
	if err := service.DeleteBatch(actor, created.Batch.ID, "must remain in use"); faultCode(err) != "file_retained" {
		t.Fatalf("active retention did not block batch deletion: %v", err)
	}
	if err := service.ReleaseFile(Principal{Type: "SERVICE", ID: "workload:other"}, created.Files[0].File.ID, retention.ID); faultCode(err) != "retention_conflict" {
		t.Fatalf("another holder released retention: %v", err)
	}
	now = renewed.ExpiresAt.Add(time.Second)
	if err := service.SweepExpired(); err != nil {
		t.Fatal(err)
	}
	retention, err = service.RetainFile(actor, created.Files[0].File.ID, retention.ID)
	if err != nil || !retention.CreatedAt.Equal(now) {
		t.Fatalf("expired retention was not recreated: %+v err=%v", retention, err)
	}
	if err := service.ReleaseFile(actor, created.Files[0].File.ID, retention.ID); err != nil {
		t.Fatal(err)
	}

	if err := service.DeleteBatch(actor, created.Batch.ID, "test cleanup"); err != nil {
		t.Fatal(err)
	}
	recorder = httptest.NewRecorder()
	httpAPI.DataHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, download.URL, nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("deleted signed download status=%d", recorder.Code)
	}
	if _, err := service.GetBatch(created.Batch.ID); faultCode(err) != "batch_not_found" {
		t.Fatalf("deleted batch remains visible: %v", err)
	}
}

func TestExpectedMD5IsVerifiedAndCanonicalSHA256IsProduced(t *testing.T) {
	service := testService(t, Config{DefaultChunkSize: 4, MaxChunkSize: 8, MaxManagedBytes: 1024, DataPublicBaseURL: "http://data.test"})
	actor := Principal{Type: "SERVICE", ID: "workload:uav-adapter"}
	content := []byte("provider-video")
	created, _, err := service.CreateBatch(actor, "provider-md5", CreateBatchRequest{
		Namespace: "uav",
		Files: []FileDeclaration{{
			ItemKey: "provider-file", Role: "VIDEO", OriginalName: "flight.mp4", MimeType: "video/mp4",
			SizeBytes: int64(len(content)), ExpectedChecksum: Checksum{Algorithm: "MD5", Value: strings.ToUpper(testMD5(content))},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	entry := created.Files[0]
	if entry.File.ExpectedChecksum.Algorithm != ChecksumMD5 || entry.File.ExpectedChecksum.Value != testMD5(content) || entry.File.SHA256 != "" {
		t.Fatalf("unexpected pre-verification checksums: %+v", entry.File)
	}
	for index := 0; index < entry.Upload.ChunkCount; index++ {
		start := index * int(entry.Upload.ChunkSizeBytes)
		end := min(start+int(entry.Upload.ChunkSizeBytes), len(content))
		if _, _, err := service.PutChunk(entry.Credential.Token, entry.Upload.ID, index, testDigest(content[start:end]), bytes.NewReader(content[start:end])); err != nil {
			t.Fatal(err)
		}
	}
	if _, started, err := service.FinalizeUpload(entry.Credential.Token, entry.Upload.ID); err != nil || !started {
		t.Fatalf("finalize: started=%v err=%v", started, err)
	}
	waitBatch(t, service, created.Batch.ID, BatchReady)
	file, err := service.GetFile(entry.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	if file.SHA256 != testDigest(content) || file.ExpectedChecksum.Algorithm != ChecksumMD5 || file.ExpectedChecksum.Value != testMD5(content) {
		t.Fatalf("unexpected verified checksums: %+v", file)
	}
}

func TestExpectedChecksumValidationAndMismatch(t *testing.T) {
	service := testService(t, Config{DefaultChunkSize: 32, MaxChunkSize: 32, MaxManagedBytes: 1024, DataPublicBaseURL: "http://data.test"})
	actor := Principal{Type: "SERVICE", ID: "workload:uav-adapter"}
	content := []byte("provider-video")
	base := FileDeclaration{
		ItemKey: "provider-file", Role: "VIDEO", OriginalName: "flight.mp4", MimeType: "video/mp4", SizeBytes: int64(len(content)),
	}
	unsupported := base
	unsupported.ExpectedChecksum = Checksum{Algorithm: "crc32", Value: "00000000"}
	if _, _, err := service.CreateBatch(actor, "unsupported-checksum", CreateBatchRequest{Namespace: "uav", Files: []FileDeclaration{unsupported}}); faultCode(err) != "unsupported_checksum_algorithm" {
		t.Fatalf("expected unsupported checksum rejection, got %v", err)
	}
	malformed := base
	malformed.ExpectedChecksum = Checksum{Algorithm: ChecksumMD5, Value: "not-an-md5"}
	if _, _, err := service.CreateBatch(actor, "malformed-checksum", CreateBatchRequest{Namespace: "uav", Files: []FileDeclaration{malformed}}); faultCode(err) != "invalid_expected_checksum" {
		t.Fatalf("expected malformed checksum rejection, got %v", err)
	}

	mismatch := base
	mismatch.ExpectedChecksum = Checksum{Algorithm: ChecksumMD5, Value: testMD5([]byte("different-data"))}
	created, _, err := service.CreateBatch(actor, "mismatched-checksum", CreateBatchRequest{Namespace: "uav", Files: []FileDeclaration{mismatch}})
	if err != nil {
		t.Fatal(err)
	}
	entry := created.Files[0]
	if _, _, err := service.PutChunk(entry.Credential.Token, entry.Upload.ID, 0, testDigest(content), bytes.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	if _, started, err := service.FinalizeUpload(entry.Credential.Token, entry.Upload.ID); err != nil || !started {
		t.Fatalf("finalize: started=%v err=%v", started, err)
	}
	waitUpload(t, service, entry.Upload.ID, UploadFailed)
	upload, err := service.GetUpload(entry.Upload.ID)
	if err != nil {
		t.Fatal(err)
	}
	if upload.Failure != "integrity verification failed" {
		t.Fatalf("verification failure must remain bounded, got %q", upload.Failure)
	}
	file, err := service.GetFile(entry.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	if file.Status != FileFailed || file.SHA256 != "" {
		t.Fatalf("mismatched file should fail without canonical digest: %+v", file)
	}
}

func TestAcceptedReadRemainsAvailableAfterCredentialExpiry(t *testing.T) {
	now := time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC)
	service := testService(t, Config{
		Clock: func() time.Time { return now }, DefaultChunkSize: 4, MaxChunkSize: 8,
		MaxManagedBytes: 1024, CapabilityTTL: time.Minute, DataPublicBaseURL: "http://data.test",
	})
	actor := Principal{Type: "SERVICE", ID: "workload:analysis"}
	content := []byte("long-video-stream")
	created, _, err := service.CreateBatch(actor, "long-read", CreateBatchRequest{
		Namespace: "uav",
		Files: []FileDeclaration{{
			ItemKey: "video", Role: "VIDEO", OriginalName: "flight.mp4", MimeType: "video/mp4",
			SizeBytes: int64(len(content)), ExpectedChecksum: testChecksum(content),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	entry := created.Files[0]
	for index := 0; index < entry.Upload.ChunkCount; index++ {
		start := index * int(entry.Upload.ChunkSizeBytes)
		end := min(start+int(entry.Upload.ChunkSizeBytes), len(content))
		if _, _, err := service.PutChunk(entry.Credential.Token, entry.Upload.ID, index, testDigest(content[start:end]), bytes.NewReader(content[start:end])); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := service.FinalizeUpload(entry.Credential.Token, entry.Upload.ID); err != nil {
		t.Fatal(err)
	}
	waitBatch(t, service, created.Batch.ID, BatchReady)
	if _, err := service.CompleteBatch(created.Batch.ID); err != nil {
		t.Fatal(err)
	}
	credential, err := service.CreateReadCredential(actor, entry.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	download, err := service.CreateDownloadURL(actor, entry.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	stream, _, err := service.OpenContent(credential.Token, entry.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	now = now.Add(2 * time.Minute)
	actual, err := io.ReadAll(stream)
	if err != nil || !bytes.Equal(actual, content) {
		t.Fatalf("accepted stream changed after credential expiry: bytes=%q err=%v", actual, err)
	}
	if _, _, err := service.OpenContent(credential.Token, entry.File.ID); faultCode(err) != "invalid_capability" {
		t.Fatalf("a new request should reject the expired credential, got %v", err)
	}
	recorder := httptest.NewRecorder()
	(&HTTPServer{Service: service}).DataHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, download.URL, nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expired signed download status=%d", recorder.Code)
	}
}

func TestBatchConstraintsAndCapacityReservation(t *testing.T) {
	service, store := testServiceWithStore(t, Config{DefaultChunkSize: 4, MaxChunkSize: 8, MaxManagedBytes: 10, DataPublicBaseURL: "http://data.test"})
	actor := Principal{Type: "SERVICE", ID: "workload:test"}
	content := []byte("123456")
	request := CreateBatchRequest{Namespace: "uav", Files: []FileDeclaration{{ItemKey: "one", Role: "IMAGE", OriginalName: "one.png", MimeType: "image/png", SizeBytes: int64(len(content)), ExpectedChecksum: testChecksum(content)}}}
	first, _, err := service.CreateBatch(actor, "first", request)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CreateBatch(actor, "second", request); faultCode(err) != "capacity_limit" {
		t.Fatalf("expected capacity_limit, got %v", err)
	}
	request.Files[0].RelatedItemKey = "missing"
	if _, _, err := service.CreateBatch(actor, "invalid-related", request); faultCode(err) != "invalid_related_item" {
		t.Fatalf("expected relationship rejection, got %v", err)
	}
	related := CreateBatchRequest{Namespace: "uav", Files: []FileDeclaration{
		{ItemKey: "video", Role: "VIDEO", GroupKey: "event-a", RelatedItemKey: "boxes", OriginalName: "a.mp4", MimeType: "video/mp4", SizeBytes: 1, ExpectedChecksum: testChecksum([]byte("a"))},
		{ItemKey: "boxes", Role: "ANNOTATION", GroupKey: "event-b", RelatedItemKey: "video", OriginalName: "a.json", MimeType: "application/json", SizeBytes: 1, ExpectedChecksum: testChecksum([]byte("b"))},
	}}
	if _, _, err := service.CreateBatch(actor, "group-mismatch", related); faultCode(err) != "invalid_related_group" {
		t.Fatalf("expected group relationship rejection, got %v", err)
	}
	related.Files[1].GroupKey = "event-a"
	if _, _, err := service.CreateBatch(actor, "cycle", related); faultCode(err) != "cyclic_file_relation" {
		t.Fatalf("expected cyclic relationship rejection, got %v", err)
	}
	if err := store.Update(func(state *State) error {
		state.Files[first.Files[0].File.ID].Status = FileFailed
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CreateBatch(actor, "after-failed-reservation", CreateBatchRequest{Namespace: "uav", Files: []FileDeclaration{{ItemKey: "two", Role: "IMAGE", OriginalName: "two.png", MimeType: "image/png", SizeBytes: int64(len(content)), ExpectedChecksum: testChecksum(content)}}}); err != nil {
		t.Fatalf("failed upload reservation was not released: %v", err)
	}
}

func TestCapacityReservationIncludesVerificationCopy(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	available := int64(29)
	service := NewService(store, Config{
		DefaultChunkSize:  4,
		MaxChunkSize:      8,
		MaxManagedBytes:   1024,
		MinimumFreeBytes:  10,
		DataPublicBaseURL: "http://data.test",
		AvailableBytes: func(string) (int64, error) {
			return available, nil
		},
	})
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	actor := Principal{Type: "SERVICE", ID: "workload:test"}
	content := []byte("1234567890")
	request := CreateBatchRequest{Namespace: "uav", Files: []FileDeclaration{{
		ItemKey: "video", Role: "VIDEO", OriginalName: "video.mp4", MimeType: "video/mp4",
		SizeBytes: int64(len(content)), ExpectedChecksum: testChecksum(content),
	}}}

	if _, _, err := service.CreateBatch(actor, "insufficient-for-verification", request); faultCode(err) != "disk_watermark" {
		t.Fatalf("expected verification-copy reservation to reject batch, got %v", err)
	}

	available = 30
	if _, _, err := service.CreateBatch(actor, "fits-verification-copy", request); err != nil {
		t.Fatalf("expected exact upload and verification reservation to fit: %v", err)
	}
	if _, _, err := service.CreateBatch(actor, "concurrent-batch", request); faultCode(err) != "disk_watermark" {
		t.Fatalf("expected unfinished batch reservation to reject concurrent batch, got %v", err)
	}
}

func TestGatewayUserWriteChecksAuthorization(t *testing.T) {
	service := testService(t, Config{DefaultChunkSize: 4, MaxChunkSize: 8, MaxManagedBytes: 1024, DataPublicBaseURL: "http://data.test"})
	allowed := false
	org := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Service") != "file-service" {
			t.Error("wrong permission caller")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"allowed": allowed, "checks": []any{map[string]any{"permission": "file.file.manage", "allowed": allowed}}})
	}))
	defer org.Close()
	cidrs, err := ParseCIDRs("192.0.2.0/24")
	if err != nil {
		t.Fatal(err)
	}
	auth := NewAuthenticator(AuthConfig{
		GatewayService:      "file-service",
		TrustedGatewayCIDRs: cidrs,
		IdentityIssuer:      "https://identity.test",
		OrganizationURL:     org.URL,
		OrganizationToken:   strings.Repeat("p", 32),
	})
	httpAPI := &HTTPServer{Service: service, Auth: auth}
	content := []byte("png")
	body, _ := json.Marshal(CreateBatchRequest{Namespace: "manual-upload", Files: []FileDeclaration{{ItemKey: "web-file", Role: "IMAGE", OriginalName: "web.png", MimeType: "image/png", SizeBytes: int64(len(content)), ExpectedChecksum: testChecksum(content)}}})
	makeReq := func() *http.Request {
		request := httptest.NewRequest(http.MethodPost, "/v1/batches", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", "web-request")
		request.Header.Set("X-Gateway-Service", "file-service")
		request.Header.Set("X-Gateway-Operation-ID", "fileManagementCreateBatch")
		request.Header.Set("X-Gateway-Authenticated", "true")
		request.Header.Set("X-Gateway-Principal-Type", "user")
		request.Header.Set("X-Gateway-Context-Version", "1")
		request.Header.Set("X-Gateway-Issuer", "https://identity.test")
		request.Header.Set("X-User-Issuer", "https://identity.test")
		request.Header.Set("X-User-Subject", "user-1")
		request.Header.Set("X-User-Token-Expires-At", time.Now().Add(time.Minute).UTC().Format(time.RFC3339))
		return request
	}
	denied := httptest.NewRecorder()
	httpAPI.ControlHandler().ServeHTTP(denied, makeReq())
	if denied.Code != 403 {
		t.Fatal("write without permission", denied.Code, denied.Body.String())
	}
	baseHeaders := makeReq().Header
	for _, entry := range []struct{ method, path, operation string }{{"GET", "/v1/batches", "fileManagementListBatches"}, {"GET", "/v1/files", "fileManagementListFiles"}} {
		r := httptest.NewRequest(entry.method, entry.path, nil)
		r.Header = baseHeaders.Clone()
		r.Header.Set("X-Gateway-Operation-ID", entry.operation)
		w := httptest.NewRecorder()
		httpAPI.ControlHandler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal("read without permission", w.Code, w.Body.String())
		}
	}
	// Business integrations can opt out of direct user control-plane access.
	auth.config.GatewayAdminOnly = true
	for _, op := range []string{"fileManagementListFiles", "fileManagementGetFile", "fileManagementCreateDownloadURL", "fileManagementCreateReadCredential"} {
		r := makeReq()
		r.Header.Set("X-Gateway-Operation-ID", op)
		if _, err := auth.Authenticate(r, op); faultCode(err) != "gateway_admin_required" {
			t.Fatalf("ordinary user allowed %s: %v", op, err)
		}
	}
	allowed = true
	// A delegated file manager remains a regular user for this policy.
	req := makeReq()
	if _, err := auth.Authenticate(req, "fileManagementCreateBatch"); faultCode(err) != "gateway_admin_required" {
		t.Fatalf("delegated file manager reached admin listener: %v", err)
	}
	req.Header.Set("X-User-Is-Admin", "true")
	if _, err := auth.Authenticate(req, "fileManagementCreateBatch"); err != nil {
		t.Fatalf("trusted administrator denied: %v", err)
	}
	workload, gateway := httpAPI.SplitControlHandlers()
	req.Header.Set("X-Gateway-Operation-ID", "fileManagementListFiles")
	req.Method = http.MethodGet
	req.URL.Path = "/v1/files"
	for _, tc := range []struct {
		handler http.Handler
		req     *http.Request
		want    int
	}{
		{workload, req, 401}, {gateway, req, 200},
	} {
		w := httptest.NewRecorder()
		tc.handler.ServeHTTP(w, tc.req)
		if w.Code != tc.want {
			t.Fatalf("listener routing: got %d want %d", w.Code, tc.want)
		}
	}
	req.Header.Add("X-User-Is-Admin", "true")
	if _, err := auth.Authenticate(req, "fileManagementListFiles"); faultCode(err) != "duplicate_identity_header" {
		t.Fatalf("duplicate admin claim accepted: %v", err)
	}
	req.Header.Set("Authorization", "Kubernetes sample")
	for _, handler := range []http.Handler{workload, gateway} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != 401 {
			t.Fatalf("mixed credential request accepted: %d", w.Code)
		}
	}
	auth.config.GatewayAdminOnly = false

	recorder := httptest.NewRecorder()
	httpAPI.ControlHandler().ServeHTTP(recorder, makeReq())
	if recorder.Code != http.StatusCreated {
		t.Fatalf("authorized user should create a file batch: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var created BatchResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Batch.UploadChannel != UploadChannelWeb || created.Batch.Producer.Type != "USER" {
		t.Fatalf("web batch provenance=%+v channel=%q", created.Batch.Producer, created.Batch.UploadChannel)
	}

	spoofedBody := bytes.Replace(body, []byte(`{"namespace":`), []byte(`{"uploadChannel":"INTERNAL_SERVICE","namespace":`), 1)
	spoofed := httptest.NewRequest(http.MethodPost, "/v1/batches", bytes.NewReader(spoofedBody))
	spoofed.Header = baseHeaders.Clone()
	spoofed.Header.Set("Idempotency-Key", "web-request-spoofed-channel")
	spoofedRecorder := httptest.NewRecorder()
	httpAPI.ControlHandler().ServeHTTP(spoofedRecorder, spoofed)
	if spoofedRecorder.Code != http.StatusBadRequest {
		t.Fatalf("caller-provided upload channel should be rejected: status=%d body=%s", spoofedRecorder.Code, spoofedRecorder.Body.String())
	}
}

func TestWorkloadIntrospectionValidatesAudience(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/internal/v1/authorization/check" {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"allowed":true,"checks":[{"permission":"file.file.read","allowed":true}]}`)), Request: r}, nil
		}
		user, password, ok := r.BasicAuth()
		if !ok || user != "file-service" || password != "secret" {
			t.Errorf("unexpected introspection credentials")
		}
		_ = r.ParseForm()
		if r.Form.Get("resource") != "https://files.test/api" {
			t.Errorf("unexpected resource %q", r.Form.Get("resource"))
		}
		body := fmt.Sprintf(`{"active":true,"sub":"workload:test-service","iss":"https://identity.test","aud":["https://files.test/api"],"exp":%d}`, time.Now().Add(time.Minute).Unix())
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	auth := NewAuthenticator(AuthConfig{
		OrganizationURL:           "https://organization.test",
		OrganizationToken:         strings.Repeat("o", 32),
		IntrospectionURL:          "https://identity.test/oauth2/introspect",
		IntrospectionClientID:     "file-service",
		IntrospectionClientSecret: "secret",
		IdentityIssuer:            "https://identity.test",
		WorkloadResource:          "https://files.test/api",
		HTTPClient:                client,
	})
	request := httptest.NewRequest(http.MethodGet, "/v1/files", nil)
	request.Header.Set("Authorization", "Bearer opaque-token")
	principal, err := auth.Authenticate(request, "fileManagementListFiles")
	if err != nil || principal.ID != "workload:test-service" || principal.Type != "SERVICE" {
		t.Fatalf("principal=%+v err=%v", principal, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestStoreSurvivesReopen(t *testing.T) {
	root := t.TempDir()
	store, err := OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(store, Config{DefaultChunkSize: 4, MaxChunkSize: 8, MaxManagedBytes: 1024, DataPublicBaseURL: "http://data.test"})
	data := []byte("abc")
	created, _, err := service.CreateBatch(Principal{Type: "SERVICE", ID: "workload:test"}, "persist", CreateBatchRequest{Namespace: "uav", Files: []FileDeclaration{{ItemKey: "a", Role: "IMAGE", OriginalName: "a.png", MimeType: "image/png", SizeBytes: 3, ExpectedChecksum: testChecksum(data)}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	view, err := NewService(reopened, Config{DataPublicBaseURL: "http://data.test"}).GetBatch(created.Batch.ID)
	if err != nil || view.Batch.ID != created.Batch.ID || view.Batch.UploadChannel != UploadChannelInternalService {
		t.Fatalf("reopened state=%+v err=%v", view.Batch, err)
	}
}

func TestNormalizeStateBackfillsLegacyUploadChannel(t *testing.T) {
	state := newState()
	state.Batches["service"] = &Batch{ID: "service", Producer: Principal{Type: "SERVICE", ID: "workload:test"}}
	state.Batches["user"] = &Batch{ID: "user", Producer: Principal{Type: "USER", ID: "issuer#subject"}}
	state.Files["pending"] = &File{ID: "pending", Status: FileUploading, SHA256: strings.Repeat("a", 64)}
	state.Files["completed"] = &File{ID: "completed", Status: FileCompleted, SHA256: strings.Repeat("b", 64)}

	normalizeState(&state)

	if state.Batches["service"].UploadChannel != UploadChannelInternalService || state.Batches["user"].UploadChannel != UploadChannelWeb {
		t.Fatalf("legacy channels were not backfilled: service=%q user=%q", state.Batches["service"].UploadChannel, state.Batches["user"].UploadChannel)
	}
	if state.Files["pending"].ExpectedChecksum != (Checksum{Algorithm: ChecksumSHA256, Value: strings.Repeat("a", 64)}) || state.Files["pending"].SHA256 != "" {
		t.Fatalf("legacy pending checksum was not migrated: %+v", state.Files["pending"])
	}
	if state.Files["completed"].ExpectedChecksum != (Checksum{Algorithm: ChecksumSHA256, Value: strings.Repeat("b", 64)}) || state.Files["completed"].SHA256 != strings.Repeat("b", 64) {
		t.Fatalf("legacy completed checksum was not preserved: %+v", state.Files["completed"])
	}
}

func TestStoreUpdateRollsBackRejectedMutation(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rejected := errors.New("reject transaction")
	if err := store.Update(func(state *State) error {
		state.Batches["must-not-exist"] = &Batch{ID: "must-not-exist"}
		return rejected
	}); !errors.Is(err, rejected) {
		t.Fatalf("expected rejected transaction, got %v", err)
	}
	if err := store.View(func(state State) error {
		if state.Batches["must-not-exist"] != nil {
			t.Fatal("rejected update leaked into in-memory state")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestFileTimeFilters(t *testing.T) {
	fixed := time.Date(2026, 10, 9, 7, 0, 0, 0, time.UTC)
	service := testService(t, Config{Clock: func() time.Time { return fixed }, DefaultChunkSize: 4, MaxChunkSize: 8, MaxManagedBytes: 1024, DataPublicBaseURL: "http://data.test"})
	data := []byte("abc")
	_, _, err := service.CreateBatch(Principal{Type: "SERVICE", ID: "workload:test"}, "time-filter", CreateBatchRequest{Namespace: "uav", Files: []FileDeclaration{{ItemKey: "a", Role: "IMAGE", OriginalName: "a.png", MimeType: "image/png", SizeBytes: 3, ExpectedChecksum: testChecksum(data)}}})
	if err != nil {
		t.Fatal(err)
	}
	future := fixed.Add(time.Second)
	result, err := service.ListFiles(FileFilters{CreatedFrom: &future})
	if err != nil || len(result.Items) != 0 {
		t.Fatalf("future filter returned %+v err=%v", result.Items, err)
	}
	result, err = service.ListFiles(FileFilters{CreatedTo: &fixed})
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("inclusive end filter returned %+v err=%v", result.Items, err)
	}
}

func TestBatchGroupedPaginationNewestFirstAndFilters(t *testing.T) {
	now := time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC)
	service, store := testServiceWithStore(t, Config{Clock: func() time.Time { return now }, DefaultChunkSize: 4, MaxChunkSize: 8, MaxManagedBytes: 1024, DataPublicBaseURL: "http://data.test"})
	actor := Principal{Type: "SERVICE", ID: "workload:test"}
	var created []BatchResponse
	for index := 0; index < 3; index++ {
		content := []byte{byte('a' + index)}
		result, _, err := service.CreateBatch(actor, fmt.Sprintf("grouped-%d", index), CreateBatchRequest{
			Namespace:      []string{"uav", "web", "uav"}[index],
			OriginalSource: OriginalSource{DeviceType: "UAV", DeviceID: fmt.Sprintf("device-%d", index)},
			Files: []FileDeclaration{{
				ItemKey: "file", Role: "IMAGE", OriginalName: fmt.Sprintf("file-%d.png", index),
				MimeType: "image/png", SizeBytes: 1, ExpectedChecksum: testChecksum(content),
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		created = append(created, result)
		now = now.Add(time.Minute)
	}

	firstPage, err := service.ListBatchFiles(FileFilters{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(firstPage.Items) != 2 || firstPage.Items[0].Batch.ID != created[2].Batch.ID || firstPage.Items[1].Batch.ID != created[1].Batch.ID {
		t.Fatalf("unexpected newest-first page: %+v", firstPage.Items)
	}
	if firstPage.NextCursor != created[1].Batch.ID {
		t.Fatalf("unexpected next cursor %q", firstPage.NextCursor)
	}
	secondPage, err := service.ListBatchFiles(FileFilters{Limit: 2, Cursor: firstPage.NextCursor})
	if err != nil || len(secondPage.Items) != 1 || secondPage.Items[0].Batch.ID != created[0].Batch.ID {
		t.Fatalf("unexpected second page: %+v err=%v", secondPage.Items, err)
	}

	for _, check := range []struct {
		filters     FileFilters
		total, size int
		id          string
	}{
		{FileFilters{Limit: 2, Page: 2}, 3, 1, created[0].Batch.ID},
		{FileFilters{Limit: 1, Page: 2, Namespace: "uav"}, 2, 1, created[0].Batch.ID},
		{FileFilters{Limit: 15, Page: 1, Search: "file-1"}, 1, 1, created[1].Batch.ID},
		{FileFilters{Limit: 15, Page: 9}, 3, 0, ""},
		{FileFilters{Limit: 15, Search: "%"}, 0, 0, ""},
	} {
		page, err := service.ListBatchFiles(check.filters)
		if err != nil || page.TotalCount != check.total || len(page.Items) != check.size {
			t.Fatalf("numbered filter: %+v %v", page, err)
		}
		if check.id != "" && page.Items[0].Batch.ID != check.id {
			t.Fatal("incorrect page item", page)
		}
	}
	if _, err := service.ListBatchFiles(FileFilters{Page: 2, Cursor: firstPage.NextCursor}); err == nil {
		t.Fatal("page and cursor accepted together")
	}

	devicePage, err := service.ListBatchFiles(FileFilters{DeviceID: "device-1"})
	if err != nil || len(devicePage.Items) != 1 || devicePage.Items[0].Batch.ID != created[1].Batch.ID {
		t.Fatalf("unexpected device filter: %+v err=%v", devicePage.Items, err)
	}
	if err := store.Update(func(state *State) error {
		state.Files[created[2].Files[0].File.ID].Status = FileCompleted
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	statusPage, err := service.ListBatchFiles(FileFilters{Status: FileCompleted})
	if err != nil || len(statusPage.Items) != 1 || len(statusPage.Items[0].Files) != 1 || statusPage.Items[0].Batch.ID != created[2].Batch.ID {
		t.Fatalf("unexpected status filter: %+v err=%v", statusPage.Items, err)
	}
	if _, err := service.ListBatchFiles(FileFilters{Cursor: "missing"}); faultCode(err) != "invalid_cursor" {
		t.Fatalf("expected invalid cursor, got %v", err)
	}
}

func testService(t *testing.T, config Config) *Service {
	t.Helper()
	service, _ := testServiceWithStore(t, config)
	return service
}

func testServiceWithStore(t *testing.T, config Config) (*Service, *Store) {
	t.Helper()
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config.MinimumFreeBytes = 0
	service := NewService(store, config)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = service.Close(ctx)
	})
	return service, store
}

func waitBatch(t *testing.T, service *Service, id, status string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		view, err := service.GetBatch(id)
		if err != nil {
			t.Fatal(err)
		}
		if view.Batch.Status == status {
			return
		}
		if view.Batch.Status == BatchFailed {
			t.Fatalf("batch failed: %+v", view)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("batch did not reach %s", status)
}

func waitUpload(t *testing.T, service *Service, id, status string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		upload, err := service.GetUpload(id)
		if err != nil {
			t.Fatal(err)
		}
		if upload.Status == status {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("upload did not reach %s", status)
}

func testDigest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func testChecksum(data []byte) Checksum {
	return Checksum{Algorithm: ChecksumSHA256, Value: testDigest(data)}
}
func testMD5(data []byte) string { sum := md5.Sum(data); return hex.EncodeToString(sum[:]) }
func faultCode(err error) string {
	var fault *Fault
	if errors.As(err, &fault) {
		return fault.Code
	}
	return ""
}

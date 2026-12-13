package files

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"testing"
)

func TestLocalImportRowsSplitsFanOut(t *testing.T) {
	state := newState()
	ids := []string{"last-by-name", "first-by-name"}
	state.Batches["b"] = &Batch{ID: "b", FileIDs: ids}
	upload := &Upload{ID: "u", ChunkCount: 2048, Chunks: map[string]ChunkReceipt{}}
	for i := range upload.ChunkCount {
		upload.Chunks[strconv.Itoa(i)] = ChunkReceipt{Index: i, SizeBytes: int64(i + 1), ReceivedAt: time.Unix(int64(i), 0).UTC()}
	}
	state.Uploads[upload.ID] = upload
	orders := map[string]int{}
	parts := map[string]ChunkReceipt{}
	var batches, uploads int
	for row := range localImportRows(state) {
		key := row[1].(string)
		switch row[0] {
		case "batch":
			batches++
			if key != "b" || row[2].(Batch).FileIDs != nil {
				t.Fatal("batch contains embedded order list")
			}
		case "upload":
			uploads++
			if key != "u" || row[2].(Upload).Chunks != nil {
				t.Fatal("upload contains embedded receipt list")
			}
		case "order":
			orders[key] = row[2].(int)
		case "part":
			part := row[2].(ChunkReceipt)
			if key != upload.ID || upload.Chunks[strconv.Itoa(part.Index)] != part {
				t.Fatal("incorrect receipt", part.Index)
			}
			parts[strconv.Itoa(part.Index)] = part
		default:
			t.Fatalf("unexpected staging row %v", row[0])
		}
	}
	if batches != 1 || uploads != 1 || len(orders) != len(ids) || orders[ids[0]] != 0 || orders[ids[1]] != 1 || len(parts) != upload.ChunkCount {
		t.Fatal("incomplete staging rows")
	}
	if !slices.Equal(state.Batches["b"].FileIDs, ids) || len(upload.Chunks) != upload.ChunkCount {
		t.Fatal("staging mutated the catalog used for volume binding")
	}
}

func TestImportLocalPostgres(t *testing.T) {
	owner, app := os.Getenv("TEST_FILE_DATABASE_URL"), os.Getenv("TEST_FILE_APP_DATABASE_URL")
	if owner == "" {
		t.Skip("set TEST_FILE_DATABASE_URL to an isolated, disposable owner database")
	}
	if app == "" {
		app = owner
	}
	ctx := context.Background()
	reset := func() {
		t.Helper()
		if err := MigrateDown(ctx, owner); err != nil {
			t.Fatal(err)
		}
		if err := MigrateUp(ctx, owner); err != nil {
			t.Fatal(err)
		}
	}
	reset()
	root := t.TempDir()
	cfg := Config{DefaultChunkSize: 8 << 20, MaxChunkSize: 16 << 20, DataPublicBaseURL: "http://data.test"}
	st, err := OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	local := NewService(st, cfg)
	actor := Principal{Type: "SERVICE", ID: "system:serviceaccount:dev:uav", Issuer: "https://k8s.test"}
	data := []byte("old content")
	_, original := uploadSingleFile(t, local, actor, "old-completed", "old.mp4", "video/mp4", data)
	read, err := local.CreateReadCredential(actor, original.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	url, err := local.CreateDownloadURL(actor, original.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = local.RetainFile(actor, original.File.ID, "old-retention"); err != nil {
		t.Fatal(err)
	}
	packedData := bytes.Repeat([]byte("x"), 16<<20)
	req := largeRequest(int64(len(packedData)), testChecksum(packedData))
	req.ChunkSizeBytes = 8 << 20
	part := packedData[:8<<20]
	batch, _, err := local.CreateBatch(actor, "old-parts", req)
	if err != nil {
		t.Fatal(err)
	}
	upload := batch.Files[0]
	if _, _, err := local.PutChunk(upload.Credential.Token, upload.Upload.ID, 1, testDigest(part), bytes.NewReader(part)); err != nil {
		t.Fatal(err)
	}
	if err := ImportLocal(ctx, root, app); err == nil {
		t.Fatal("import accepted running local service")
	}
	if err := local.Close(ctx); err != nil {
		t.Fatal(err)
	}

	// example-app's original catalog had no idempotency timestamps, permanent
	// flag, or physical-deletion map. Its packed receipts use upload-ID bbolt buckets.
	stateFile := filepath.Join(root, "state.json")
	raw, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	var old map[string]json.RawMessage
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	var ids map[string]map[string]any
	if err := json.Unmarshal(old["idempotency"], &ids); err != nil {
		t.Fatal(err)
	}
	for _, v := range ids {
		delete(v, "createdAt")
		delete(v, "expiresAt")
	}
	old["idempotency"], err = json.Marshal(ids)
	if err != nil {
		t.Fatal(err)
	}
	var ret map[string]map[string]any
	if err := json.Unmarshal(old["retentions"], &ret); err != nil {
		t.Fatal(err)
	}
	for _, v := range ret {
		delete(v, "permanent")
	}
	old["retentions"], err = json.Marshal(ret)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if pg, err := OpenPGStore(ctx, root, app, false); err == nil {
		pg.Close()
		t.Fatal("started on unimported legacy volume")
	}
	content := st.ObjectPath(original.File.ID)
	bad := bytes.Repeat([]byte("-"), len(data))
	if err := os.WriteFile(content, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if err := ImportLocal(ctx, root, app); err == nil {
		t.Fatal("accepted corrupt content")
	}
	if err := os.WriteFile(content, data, 0600); err != nil {
		t.Fatal(err)
	}
	// A missing batch on the final idempotency insert must roll back earlier
	// inserts as well as the volume binding. The repaired source can be retried.
	ids["orphan"] = map[string]any{"batchId": "missing-batch", "requestHash": "fixture"}
	old["idempotency"], err = json.Marshal(ids)
	if err != nil {
		t.Fatal(err)
	}
	failed, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, failed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := ImportLocal(ctx, root, app); err == nil {
		t.Fatal("import accepted orphan idempotency record")
	}
	if _, err := os.Stat(filepath.Join(root, volumeMarker)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed import bound the volume", err)
	}
	conn, err := pgx.Connect(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var clean bool
	if err := conn.QueryRow(ctx, `SELECT source_sha256 IS NULL AND imported_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM batches UNION ALL SELECT 1 FROM files UNION ALL SELECT 1 FROM uploads
 UNION ALL SELECT 1 FROM packed_parts UNION ALL SELECT 1 FROM credentials UNION ALL SELECT 1 FROM retentions
 UNION ALL SELECT 1 FROM idempotency) FROM file_local_catalog_import WHERE singleton`).Scan(&clean); err != nil || !clean {
		t.Fatal("failed import left partial metadata", err)
	}
	delete(ids, "orphan")
	if err := os.WriteFile(stateFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	// All simultaneous retries on the same source converge on one transaction.
	start := make(chan struct{})
	results := make(chan error, 3)
	for range cap(results) {
		go func() { <-start; results <- ImportLocal(ctx, root, app) }()
	}
	close(start)
	for range cap(results) {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}

	pg, err := OpenPGStore(ctx, root, app, false)
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(pg, cfg)
	defer service.Close(ctx)
	get, _, err := service.OpenContent(read.Token, original.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(get)
	get.Close()
	if err != nil || !bytes.Equal(body, data) {
		t.Fatal("imported read credential or bytes changed", err)
	}
	// Signed download URLs issued by the previous service keep their path token.
	request := httptest.NewRequest("GET", url.URL, nil)
	res := httptest.NewRecorder()
	(&HTTPServer{Service: service}).DataHandler().ServeHTTP(res, request)
	if res.Code != 200 || !bytes.Equal(res.Body.Bytes(), data) {
		t.Fatalf("legacy signed URL returned %d", res.Code)
	}
	if err := service.DeleteFile(actor, original.File.ID, "test"); faultCode(err) != "file_retained" {
		t.Fatalf("lost legacy retention: %v", err)
	}
	if duplicate, created, err := service.CreateBatch(actor, "old-parts", req); err != nil || created || duplicate.Batch.ID != batch.Batch.ID {
		t.Fatalf("old idempotency lost: %v", err)
	}
	after, err := service.GetUpload(upload.Upload.ID)
	if err != nil || len(after.Chunks) != 1 || after.Chunks["1"].SHA256 != testDigest(part) {
		t.Fatalf("packed receipt lost: %v", err)
	}
	if _, _, err := service.PutChunk(upload.Credential.Token, upload.Upload.ID, 0, testDigest(part), bytes.NewReader(part)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.FinalizeUpload(upload.Credential.Token, upload.Upload.ID); err != nil {
		t.Fatal(err)
	}
	waitBatch(t, service, batch.Batch.ID, BatchReady)
	if err := ImportLocal(ctx, root, app); err != nil {
		t.Fatal(err)
	}
	after, err = service.GetUpload(upload.Upload.ID)
	if err != nil || after.Status != UploadCompleted {
		t.Fatalf("rerun overwrote completed PG transfer: %v", err)
	}
	if err := ImportLocal(ctx, t.TempDir(), app); err == nil {
		t.Fatal("bound DB accepted new volume")
	}
	if s, err := OpenStore(root); err == nil {
		s.Close()
		t.Fatal("local backend accepted PG volume")
	}

	// A changed legacy catalog cannot be imported again over PG writes.
	delete(ids, "SERVICE:"+actor.ID+":old-parts")
	old["idempotency"], _ = json.Marshal(ids)
	changed, _ := json.Marshal(old)
	if err := os.WriteFile(stateFile, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := ImportLocal(ctx, root, app); err == nil {
		t.Fatal("accepted changed snapshot")
	}
	if err := service.Close(ctx); err != nil {
		t.Fatal(err)
	}
	reset()
	if err := ImportLocal(ctx, root, app); err == nil {
		t.Fatal("old volume accepted new database")
	}
	empty := t.TempDir()
	if err := ImportLocal(ctx, empty, app); err != nil {
		t.Fatal(err)
	}
	if err := ImportLocal(ctx, empty, app); err != nil {
		t.Fatal(err)
	}
	if p, err := OpenPGStore(ctx, t.TempDir(), app, false); err == nil {
		p.Close()
		t.Fatal("bound database served another volume")
	}
	reset()
	native, err := OpenPGStore(ctx, t.TempDir(), app, false)
	if err != nil {
		t.Fatal(err)
	}
	nativeService := NewService(native, cfg)
	if _, _, err := nativeService.CreateBatch(actor, "pg-only", req); err != nil {
		t.Fatal(err)
	}
	if err := nativeService.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := ImportLocal(ctx, t.TempDir(), app); err == nil {
		t.Fatal("empty volume accepted populated, unbound PostgreSQL catalog")
	}
}

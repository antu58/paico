package files

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRepeatedOrUnknownDeleteNeverRemovesOtherUploads(t *testing.T) {
	service, store := testServiceWithStore(t, Config{DefaultChunkSize: 4, MaxChunkSize: 8})
	actor := Principal{Type: "SERVICE", ID: "workload:test-media"}
	create := func(key string) FileWithUpload {
		t.Helper()
		result, _, err := service.CreateBatch(actor, key, CreateBatchRequest{Namespace: "test-media", Files: []FileDeclaration{
			{ItemKey: key, Role: "TEST_INPUT", OriginalName: key + ".mp4", MimeType: "video/mp4", SizeBytes: 4, ExpectedChecksum: testChecksum([]byte("test"))},
		}})
		if err != nil {
			t.Fatal(err)
		}
		return result.Files[0]
	}
	first, second := create("one"), create("two")
	if _, _, err := service.PutChunk(second.Credential.Token, second.Upload.ID, 0, testDigest([]byte("test")), bytes.NewReader([]byte("test"))); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first.File.ID, first.File.ID, "does-not-exist"} {
		if err := service.DeleteFile(actor, id, "test cleanup"); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(store.ChunkPath(second.Upload.ID, 0)); err != nil || string(data) != "test" {
			t.Fatalf("other upload lost: %v", err)
		}
	}
}

func TestDeleteReportsPhysicalFailureAndCanRetryTombstone(t *testing.T) {
	service, store := testServiceWithStore(t, Config{DefaultChunkSize: 4, MaxChunkSize: 8})
	actor := Principal{Type: "SERVICE", ID: "workload:test-media"}
	result, _, err := service.CreateBatch(actor, "retry", CreateBatchRequest{Namespace: "test-media", Files: []FileDeclaration{
		{ItemKey: "one", Role: "TEST_INPUT", OriginalName: "one.mp4", MimeType: "video/mp4", SizeBytes: 4, ExpectedChecksum: testChecksum([]byte("test"))},
	}})
	if err != nil {
		t.Fatal(err)
	}
	file := result.Files[0].File
	path := store.ObjectPath(file.ID)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(path, "blocks-remove")
	if err := os.WriteFile(blocker, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteFile(actor, file.ID, "test cleanup"); err == nil {
		t.Fatal("physical deletion failure was hidden")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteFile(actor, file.ID, "retry"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("object not removed: %v", err)
	}
}

func TestDeleteBatchReportsPhysicalFailureAndSweepRetries(t *testing.T) {
	service, store := testServiceWithStore(t, Config{DefaultChunkSize: 4, MaxChunkSize: 8})
	actor := Principal{Type: "SERVICE", ID: "workload:test-media"}
	result, _, err := service.CreateBatch(actor, "batch-retry", CreateBatchRequest{Namespace: "test-media", Files: []FileDeclaration{
		{ItemKey: "one", Role: "TEST_INPUT", OriginalName: "one.mp4", MimeType: "video/mp4", SizeBytes: 4, ExpectedChecksum: testChecksum([]byte("test"))},
	}})
	if err != nil {
		t.Fatal(err)
	}
	file := result.Files[0].File
	path := store.ObjectPath(file.ID)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(path, "blocks-remove")
	if err := os.WriteFile(blocker, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteBatch(actor, result.Batch.ID, "batch cleanup"); err == nil {
		t.Fatal("DeleteBatch silently ignored physical deletion failure")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := service.SweepExpired(); err != nil {
		t.Fatalf("SweepExpired failed to retry pending physical delete: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("object not removed by sweep retry: %v", err)
	}
}

func TestConditionalDeleteRequiresExactProducerAndOwnershipTuple(t *testing.T) {
	service := testService(t, Config{DefaultChunkSize: 4, MaxChunkSize: 8})
	actor := Principal{Type: "SERVICE", ID: "workload:test-media"}
	result, _, err := service.CreateBatch(actor, "owned", CreateBatchRequest{Namespace: "intelligence-test-media", Files: []FileDeclaration{
		{ItemKey: "one", Role: "TEST_INPUT", OriginalName: "one.mp4", MimeType: "video/mp4", SizeBytes: 4, ExpectedChecksum: testChecksum([]byte("test"))},
	}})
	if err != nil {
		t.Fatal(err)
	}
	entry := result.Files[0]
	condition := DeleteFileCondition{
		BatchID: result.Batch.ID, UploadID: entry.Upload.ID, Namespace: result.Batch.Namespace,
	}
	if err := service.DeleteFileWithCondition(actor, entry.File.ID, "test cleanup", DeleteFileCondition{BatchID: condition.BatchID}); err == nil {
		t.Fatal("partial ownership condition was accepted")
	} else if fault, ok := err.(*Fault); !ok || fault.Code != "incomplete_delete_condition" {
		t.Fatalf("unexpected partial-condition error: %#v", err)
	}
	for name, candidate := range map[string]struct {
		actor     Principal
		condition DeleteFileCondition
	}{
		"producer":  {Principal{Type: "SERVICE", ID: "workload:other"}, condition},
		"batch":     {actor, DeleteFileCondition{BatchID: "other", UploadID: condition.UploadID, Namespace: condition.Namespace}},
		"upload":    {actor, DeleteFileCondition{BatchID: condition.BatchID, UploadID: "other", Namespace: condition.Namespace}},
		"namespace": {actor, DeleteFileCondition{BatchID: condition.BatchID, UploadID: condition.UploadID, Namespace: "other"}},
	} {
		t.Run(name, func(t *testing.T) {
			err := service.DeleteFileWithCondition(candidate.actor, entry.File.ID, "test cleanup", candidate.condition)
			fault, ok := err.(*Fault)
			if !ok || fault.Code != "delete_ownership_mismatch" {
				t.Fatalf("unexpected error: %#v", err)
			}
		})
	}
	if _, err := service.GetFile(entry.File.ID); err != nil {
		t.Fatalf("ownership mismatch deleted file: %v", err)
	}
	if err := service.DeleteFileWithCondition(actor, entry.File.ID, "test cleanup", condition); err != nil {
		t.Fatal(err)
	}
}

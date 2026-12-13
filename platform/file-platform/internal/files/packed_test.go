package files

import (
	"bytes"
	"context"
	"os"
	"sync"
	"testing"
)

func largeRequest(size int64, checksum Checksum) CreateBatchRequest {
	return CreateBatchRequest{Namespace: "spatial-forest", Files: []FileDeclaration{{ItemKey: "point-cloud", Role: "GRID_POINT_CLOUD", OriginalName: "plot.las", MimeType: "application/octet-stream", SizeBytes: size, ExpectedChecksum: checksum}}}
}

func TestPackedMaximumOffsetAndAdmission(t *testing.T) {
	const maximum int64 = 100 << 30
	available := maximum + (8 << 30)
	config := Config{MaxFileBytes: maximum, MaxManagedBytes: maximum, MinimumFreeBytes: 8 << 30, AvailableBytes: func(string) (int64, error) { return available, nil }}
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, config)
	defer s.Close(context.Background())
	actor := Principal{Type: "SERVICE", ID: "spatial"}
	data := make([]byte, 16<<20)
	req := largeRequest(maximum, testChecksum(data))
	available--
	if _, _, err := s.CreateBatch(actor, "over-watermark", req); err == nil {
		t.Fatal("admitted without free space reserve")
	}
	available++
	req.Files[0].SizeBytes = maximum + 1
	if _, _, err := s.CreateBatch(actor, "too-big", req); err == nil {
		t.Fatal("accepted oversized file")
	}
	req.Files[0].SizeBytes = maximum
	batch, _, err := s.CreateBatch(actor, "maximum", req)
	if err != nil {
		t.Fatal(err)
	}
	item := batch.Files[0]
	if item.Upload.ChunkCount != 6400 {
		t.Fatal(item.Upload.ChunkCount)
	}
	if _, _, err := s.CreateBatch(actor, "over-quota", req); err == nil {
		t.Fatal("concurrent reservation over quota")
	}
	offset := item.Upload.ChunkCount - 1
	data[len(data)-1] = 0x7f
	hash := testChecksum(data).Value
	if _, _, err := s.PutChunk(item.Credential.Token, item.Upload.ID, offset, hash, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(store.packedPath(item.Upload.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var last [1]byte
	if _, err := f.ReadAt(last[:], maximum-1); err != nil || last[0] != 0x7f {
		t.Fatalf("last byte: %x %v", last, err)
	}
	if _, _, err := s.FinalizeUpload(item.Credential.Token, item.Upload.ID); err == nil {
		t.Fatal("finalized sparse upload with missing parts")
	}
}

func TestPackedConcurrentReceiptsAndRestartAfterRename(t *testing.T) {
	root := t.TempDir()
	store, err := OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, Config{})
	data := bytes.Repeat([]byte("a"), 16<<20)
	req := largeRequest(int64(len(data)), testChecksum(data))
	req.ChunkSizeBytes = 8 << 20
	batch, _, err := s.CreateBatch(Principal{Type: "SERVICE", ID: "spatial"}, "verify", req)
	if err != nil {
		t.Fatal(err)
	}
	item := batch.Files[0]
	part := data[:8<<20]
	hash := testChecksum(part).Value
	var group sync.WaitGroup
	for _, index := range []int{1, 0, 0} {
		idx := index
		group.Add(1)
		go func() {
			defer group.Done()
			if _, _, err := s.PutChunk(item.Credential.Token, item.Upload.ID, idx, hash, bytes.NewReader(part)); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	if _, _, err := s.PutChunk(item.Credential.Token, item.Upload.ID, 0, testChecksum([]byte("other")).Value, bytes.NewReader(nil)); err == nil {
		t.Fatal("conflicting duplicate accepted")
	}
	if err := store.Update(func(st *State) error {
		if st.Files[item.File.ID].ReceivedBytes != int64(len(data)) {
			t.Fatal("duplicate counted")
		}
		st.Uploads[item.Upload.ID].Status = UploadVerifying
		st.Files[item.File.ID].Status = FileVerifying
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(store.packedPath(item.Upload.ID), store.packedObjectPath(item.File.ID)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	store, err = OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	s = NewService(store, Config{})
	defer s.Close(context.Background())
	s.verifyUpload(item.Upload.ID)
	upload, err := s.GetUpload(item.Upload.ID)
	if err != nil || upload.Status != UploadCompleted || len(upload.Chunks) != 2 {
		t.Fatalf("verification recovery %s %v", upload.Status, err)
	}
}

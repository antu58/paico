package files

import (
	"errors"
	"testing"
	"time"
)

func TestFailedChunkTransactionLeavesExistingCatalogUntouched(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now()
	if err := store.Update(func(s *State) error {
		s.Files["f"] = &File{ID: "f", TransferComplete: &now}
		s.Batches["b"] = &Batch{ID: "b", FileIDs: []string{"f"}}
		s.Uploads["u"] = &Upload{ID: "u", Chunks: map[string]ChunkReceipt{"0": {SizeBytes: 7}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("abort")
	if err := store.Update(func(s *State) error {
		*s.Files["f"].TransferComplete = time.Time{}
		s.Batches["b"].FileIDs[0] = "other"
		s.Uploads["u"].Chunks["0"] = ChunkReceipt{}
		return stop
	}); err != stop {
		t.Fatalf("expected rollback, got %v", err)
	}
	if store.state.Files["f"].TransferComplete.IsZero() || store.state.Batches["b"].FileIDs[0] != "f" || store.state.Uploads["u"].Chunks["0"].SizeBytes != 7 {
		t.Fatal("failed mutation changed published state")
	}
}

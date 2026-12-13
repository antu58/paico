package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

type persistedReceipt struct {
	ChunkReceipt
	IdleExpiresAt time.Time
}

// Store is the local disk-backed fallback MetadataStore (state.json + bbolt
// receipts.db) intended for local development and lightweight unit tests.
// Production multi-instance deployments should configure FILE_DATABASE_URL to
// use PGStore.
type Store struct {
	mu        sync.RWMutex
	layout    *StorageLayout
	stateFile string
	state     State
	receipts  *bolt.DB
	closed    bool
}

func OpenStore(root string) (*Store, error) {
	layout, err := NewStorageLayout(root)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(filepath.Join(root, volumeMarker)); err == nil {
		return nil, errors.New("storage volume is bound to PostgreSQL")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	s := &Store{
		layout:    layout,
		stateFile: filepath.Join(layout.Root(), "state.json"),
		state:     newState(),
	}
	data, err := os.ReadFile(s.stateFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read state: %w", err)
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &s.state); err != nil {
			return nil, fmt.Errorf("decode state: %w", err)
		}
		normalizeState(&s.state)
	}
	db, err := bolt.Open(filepath.Join(layout.Root(), "receipts.db"), 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, fmt.Errorf("open receipt database: %w", err)
	}
	s.receipts = db
	if err := s.restoreReceipts(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func normalizeState(state *State) {
	if state.PackedUploads == nil {
		state.PackedUploads = map[string]bool{}
	}
	if state.PhysicalDeleted == nil {
		state.PhysicalDeleted = map[string]time.Time{}
	}
	if state.Batches == nil {
		state.Batches = map[string]*Batch{}
	}
	if state.Files == nil {
		state.Files = map[string]*File{}
	}
	if state.Uploads == nil {
		state.Uploads = map[string]*Upload{}
	}
	if state.Grants == nil {
		state.Grants = map[string]*Grant{}
	}
	if state.Retentions == nil {
		state.Retentions = map[string]*Retention{}
	}
	if state.Idempotency == nil {
		state.Idempotency = map[string]IdempotencyRecord{}
	}
	for id, upload := range state.Uploads {
		if upload.Chunks == nil {
			upload.Chunks = map[string]ChunkReceipt{}
		}
		upload.IsPacked = state.PackedUploads[id]
	}
	for _, batch := range state.Batches {
		if batch.UploadChannel == "" {
			if channel, ok := uploadChannelForPrincipal(batch.Producer); ok {
				batch.UploadChannel = channel
			}
		}
	}
	for _, file := range state.Files {
		file.IsPacked = state.PackedUploads[file.UploadID]
		file.ExpectedChecksum.Algorithm = strings.ToLower(strings.TrimSpace(file.ExpectedChecksum.Algorithm))
		file.ExpectedChecksum.Value = strings.ToLower(strings.TrimSpace(file.ExpectedChecksum.Value))
		if file.ExpectedChecksum.Algorithm == "" && validSHA256(file.SHA256) {
			file.ExpectedChecksum = Checksum{Algorithm: ChecksumSHA256, Value: file.SHA256}
			if file.Status != FileCompleted {
				file.SHA256 = ""
			}
		}
	}
}

func (s *Store) Layout() *StorageLayout { return s.layout }
func (s *Store) Root() string           { return s.layout.Root() }
func (s *Store) Backend() string        { return "local" }

func (s *Store) Ping(_ context.Context) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return errors.New("local store is closed")
	}
	return nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.receipts != nil {
		return s.receipts.Close()
	}
	return nil
}

func (s *Store) ChunkPath(uploadID string, index int) string {
	return s.layout.ChunkPath(uploadID, index)
}

func (s *Store) ObjectPath(fileID string) string {
	return s.layout.ObjectPath(fileID)
}

func (s *Store) packedPath(uploadID string) string {
	return s.layout.PackedStagingPath(uploadID)
}

func (s *Store) packedObjectPath(fileID string) string {
	return s.layout.PackedObjectPath(fileID)
}

// View executes a read-only callback against the local catalog state.
func (s *Store) View(fn func(State) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return fn(s.state)
}

// Update executes a transactional mutation on the local catalog (used by tests
// and legacy helpers), rolling back cleanly if fn or disk persistence fails.
func (s *Store) Update(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	if err := fn(&next); err != nil {
		return err
	}
	if err := s.persistLocked(next); err != nil {
		return err
	}
	for id := range next.PackedUploads {
		if u := next.Uploads[id]; u != nil && u.Status != UploadOpen && u.Status != UploadVerifying {
			u.Chunks = nil
		}
	}
	s.state = next
	return nil
}

func copyRows[T any](rows map[string]*T) map[string]*T {
	result := make(map[string]*T, len(rows))
	for k, v := range rows {
		result[k] = copyPointer(v)
	}
	return result
}

func cloneState(s State) State {
	next := State{
		PackedUploads:   maps.Clone(s.PackedUploads),
		PhysicalDeleted: maps.Clone(s.PhysicalDeleted),
		Batches:         copyRows(s.Batches),
		Files:           copyRows(s.Files),
		Uploads:         copyRows(s.Uploads),
		Grants:          copyRows(s.Grants),
		Retentions:      copyRows(s.Retentions),
		Idempotency:     maps.Clone(s.Idempotency),
	}
	for _, b := range next.Batches {
		b.FileIDs = slices.Clone(b.FileIDs)
		b.OriginalSource.CollectedAt = copyPointer(b.OriginalSource.CollectedAt)
		b.CompletedAt = copyPointer(b.CompletedAt)
		b.Deleted = copyPointer(b.Deleted)
	}
	for _, f := range next.Files {
		f.SequenceNo = copyPointer(f.SequenceNo)
		f.SegmentStartMs = copyPointer(f.SegmentStartMs)
		f.SegmentEndMs = copyPointer(f.SegmentEndMs)
		f.TransferComplete = copyPointer(f.TransferComplete)
		f.Deleted = copyPointer(f.Deleted)
	}
	for _, r := range next.Retentions {
		r.ExpiresAt = copyPointer(r.ExpiresAt)
	}
	for id, u := range next.Uploads {
		if !s.PackedUploads[id] {
			u.Chunks = maps.Clone(u.Chunks)
		}
	}
	return next
}

func (s *Store) persistLocked(state State) error {
	temp, err := os.CreateTemp(s.layout.Root(), ".state-*.json")
	if err != nil {
		return fmt.Errorf("create state temp file: %w", err)
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	// Strip packed upload chunk receipts from state.json; they live in bbolt.
	stateForDisk := state
	if len(state.PackedUploads) > 0 {
		stateForDisk.Uploads = maps.Clone(state.Uploads)
		for id := range state.PackedUploads {
			if existing := stateForDisk.Uploads[id]; existing != nil {
				copied := *existing
				copied.Chunks = nil
				stateForDisk.Uploads[id] = &copied
			}
		}
	}
	if err := json.NewEncoder(temp).Encode(stateForDisk); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write state: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync state: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close state: %w", err)
	}
	if err := os.Rename(name, s.stateFile); err != nil {
		return fmt.Errorf("publish state: %w", err)
	}
	return syncDir(s.layout.Root())
}

func (s *Store) uploadSnapshotLocked(u *Upload) (Upload, error) {
	if !s.state.PackedUploads[u.ID] || u.Status == UploadOpen || u.Status == UploadVerifying {
		return cloneUpload(*u), nil
	}
	out := *u
	out.Chunks = map[string]ChunkReceipt{}
	err := s.receipts.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(u.ID))
		if b == nil {
			return nil
		}
		return b.ForEach(func(key, value []byte) error {
			var r persistedReceipt
			if err := json.Unmarshal(value, &r); err != nil {
				return err
			}
			out.Chunks[string(key)] = r.ChunkReceipt
			return nil
		})
	})
	return out, err
}

func (s *Store) restoreReceipts() error {
	return s.receipts.View(func(tx *bolt.Tx) error {
		for id := range s.state.PackedUploads {
			u := s.state.Uploads[id]
			if u == nil {
				return fmt.Errorf("unknown packed upload %s", id)
			}
			if u.Status != UploadOpen && u.Status != UploadVerifying {
				u.Chunks = nil
				continue
			}
			f := s.state.Files[u.FileID]
			if f == nil {
				return errors.New("missing file for receipt recovery")
			}
			bucket := tx.Bucket([]byte(id))
			if bucket == nil {
				if f.ReceivedBytes != 0 {
					return fmt.Errorf("missing receipts for %s", id)
				}
				continue
			}
			var received int64
			err := bucket.ForEach(func(k, v []byte) error {
				var r persistedReceipt
				if err := json.Unmarshal(v, &r); err != nil {
					return err
				}
				if r.Index < 0 || r.Index >= u.ChunkCount || strconv.Itoa(r.Index) != string(k) {
					return errors.New("invalid persisted receipt")
				}
				u.Chunks[string(k)] = r.ChunkReceipt
				received += r.SizeBytes
				if u.Status == UploadOpen && r.ReceivedAt.After(u.UpdatedAt) {
					u.UpdatedAt = r.ReceivedAt
					u.IdleExpiresAt = r.IdleExpiresAt
				}
				return nil
			})
			if err != nil {
				return err
			}
			if received < f.ReceivedBytes {
				return fmt.Errorf("incomplete receipt database for %s", id)
			}
			f.ReceivedBytes = received
			if u.Status == UploadOpen && received > 0 {
				f.Status, f.UpdatedAt = FileUploading, u.UpdatedAt
				batch := s.state.Batches[f.BatchID]
				if batch == nil {
					return errors.New("missing batch for receipt recovery")
				}
				refreshBatchLocked(&s.state, f.BatchID, maxTimestamp(batch.UpdatedAt, u.UpdatedAt))
			}
		}
		return nil
	})
}

func (s *Store) deleteReceiptBucketLocked(uploadID string) {
	if s.receipts == nil || s.closed {
		return
	}
	_ = s.receipts.Update(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte(uploadID)) == nil {
			return nil
		}
		return tx.DeleteBucket([]byte(uploadID))
	})
}

// --- MetadataStore implementation (O(1) targeted mutations without full catalog cloning) ---

func (s *Store) CreateBatch(_ context.Context, input CreateBatchInput) (BatchResponse, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, ok := s.state.Idempotency[input.IdempotencyID]; ok {
		if existing.ExpiresAt.IsZero() || input.Now.Before(existing.ExpiresAt) {
			if existing.RequestHash != input.RequestHash {
				return BatchResponse{}, false, &Fault{
					Status:  http.StatusConflict,
					Code:    "idempotency_conflict",
					Message: "Idempotency-Key was already used with different batch content",
				}
			}
			batch := s.state.Batches[existing.BatchID]
			if batch == nil {
				return BatchResponse{}, false, errors.New("idempotency record refers to a missing batch")
			}
			var addedHashes []string
			response, err := s.buildBatchResponseLocked(batch, input.Actor, input.Now, input.CapabilityTTL, input.BuildUploadURL, &addedHashes)
			if err != nil {
				for _, h := range addedHashes {
					delete(s.state.Grants, h)
				}
				return BatchResponse{}, false, err
			}
			if len(addedHashes) > 0 {
				if err := s.persistLocked(s.state); err != nil {
					for _, h := range addedHashes {
						delete(s.state.Grants, h)
					}
					return BatchResponse{}, false, err
				}
			}
			return response, false, nil
		}
		delete(s.state.Idempotency, input.IdempotencyID)
	}

	usage, err := s.computeCapacityUsageLocked()
	if err != nil {
		return BatchResponse{}, false, err
	}
	if err := input.CapacityCheck(usage); err != nil {
		return BatchResponse{}, false, err
	}

	batchCopy := cloneBatch(input.Batch)
	batchPtr := &batchCopy
	addedFileIDs := make([]string, 0, len(input.Files))
	addedUploadIDs := make([]string, 0, len(input.Uploads))
	addedPacked := make([]string, 0)
	var addedHashes []string

	rollback := func() {
		delete(s.state.Batches, batchPtr.ID)
		delete(s.state.Idempotency, input.IdempotencyID)
		for _, id := range addedFileIDs {
			delete(s.state.Files, id)
		}
		for _, id := range addedUploadIDs {
			delete(s.state.Uploads, id)
		}
		for _, id := range addedPacked {
			delete(s.state.PackedUploads, id)
		}
		for _, h := range addedHashes {
			delete(s.state.Grants, h)
		}
	}

	for i := range input.Files {
		f := cloneFile(input.Files[i])
		u := cloneUpload(input.Uploads[i])
		if u.IsPacked {
			s.state.PackedUploads[u.ID] = true
			addedPacked = append(addedPacked, u.ID)
		}
		s.state.Files[f.ID] = &f
		s.state.Uploads[u.ID] = &u
		addedFileIDs = append(addedFileIDs, f.ID)
		addedUploadIDs = append(addedUploadIDs, u.ID)
	}
	s.state.Batches[batchPtr.ID] = batchPtr
	s.state.Idempotency[input.IdempotencyID] = IdempotencyRecord{
		RequestHash: input.RequestHash,
		BatchID:     batchPtr.ID,
		CreatedAt:   input.Now,
		ExpiresAt:   input.Now.Add(input.IdempotencyTTL),
	}

	response, err := s.buildBatchResponseLocked(batchPtr, input.Actor, input.Now, input.CapabilityTTL, input.BuildUploadURL, &addedHashes)
	if err != nil {
		rollback()
		return BatchResponse{}, false, err
	}
	if err := s.persistLocked(s.state); err != nil {
		rollback()
		return BatchResponse{}, false, err
	}
	return response, true, nil
}

func (s *Store) computeCapacityUsageLocked() (CapacityUsage, error) {
	var usage CapacityUsage
	addRegular := func(value int64) error {
		if value < 0 || usage.RemainingRegularBytes > math.MaxInt64-value {
			return &Fault{Status: http.StatusInsufficientStorage, Code: "capacity_limit", Message: "declared storage reservation exceeds the supported capacity"}
		}
		usage.RemainingRegularBytes += value
		return nil
	}
	for _, file := range s.state.Files {
		switch file.Status {
		case FileCompleted:
			usage.ManagedBytes += file.SizeBytes
		case FileFailed, FileDeleted:
			continue
		default:
			usage.ManagedBytes += file.SizeBytes
			left := max(file.SizeBytes-file.ReceivedBytes, 0)
			if s.state.PackedUploads[file.UploadID] || file.IsPacked {
				if usage.RemainingPackedBytes > math.MaxInt64-left {
					return CapacityUsage{}, invalid("capacity_limit", "storage reservation overflow")
				}
				usage.RemainingPackedBytes += left
			} else {
				if err := addRegular(left); err != nil {
					return CapacityUsage{}, err
				}
				if err := addRegular(file.SizeBytes); err != nil {
					return CapacityUsage{}, err
				}
			}
		}
	}
	return usage, nil
}

func (s *Store) buildBatchResponseLocked(batch *Batch, actor Principal, now time.Time, capTTL time.Duration, buildURL func(string) string, addedHashes *[]string) (BatchResponse, error) {
	response := BatchResponse{Batch: cloneBatch(*batch)}
	for _, fileID := range batch.FileIDs {
		file := s.state.Files[fileID]
		if file == nil {
			return BatchResponse{}, errors.New("batch contains missing file or upload")
		}
		upload := s.state.Uploads[file.UploadID]
		if upload == nil {
			return BatchResponse{}, errors.New("batch contains missing file or upload")
		}
		snapshot, err := s.uploadSnapshotLocked(upload)
		if err != nil {
			return BatchResponse{}, err
		}
		item := FileWithUpload{File: cloneFile(*file), Upload: snapshot}
		if upload.Status == UploadOpen {
			token, grant, err := mintUploadGrant(upload, actor, now, capTTL)
			if err != nil {
				return BatchResponse{}, err
			}
			s.state.Grants[grant.Hash] = &grant
			*addedHashes = append(*addedHashes, grant.Hash)
			item.Credential = Capability{Token: token, URL: buildURL(upload.ID), ExpiresAt: grant.ExpiresAt}
		}
		response.Files = append(response.Files, item)
	}
	return response, nil
}

func (s *Store) GetBatch(_ context.Context, batchID string) (BatchView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	batch := s.state.Batches[batchID]
	if batch == nil || batch.Status == BatchDeleted {
		return BatchView{}, notFound("batch_not_found", "batch does not exist")
	}
	result := BatchView{Batch: cloneBatch(*batch)}
	for _, fileID := range batch.FileIDs {
		if file := s.state.Files[fileID]; file != nil {
			result.Files = append(result.Files, cloneFile(*file))
		}
	}
	return result, nil
}

func (s *Store) GetUpload(_ context.Context, uploadID string) (Upload, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	upload := s.state.Uploads[uploadID]
	if upload == nil {
		return Upload{}, notFound("upload_not_found", "upload session does not exist")
	}
	return s.uploadSnapshotLocked(upload)
}

func (s *Store) RenewUploadCredential(_ context.Context, actor Principal, uploadID string, now time.Time, capTTL time.Duration, buildURL func(string) string) (Capability, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	upload := s.state.Uploads[uploadID]
	if upload == nil {
		return Capability{}, notFound("upload_not_found", "upload session does not exist")
	}
	file := s.state.Files[upload.FileID]
	if file == nil {
		return Capability{}, errors.New("upload references missing state")
	}
	batch := s.state.Batches[file.BatchID]
	if batch == nil {
		return Capability{}, errors.New("upload references missing state")
	}
	if batch.Producer != actor {
		return Capability{}, &Fault{Status: http.StatusForbidden, Code: "producer_mismatch", Message: "only the batch producer can renew this upload credential"}
	}
	if upload.Status != UploadOpen {
		return Capability{}, &Fault{Status: http.StatusConflict, Code: "upload_not_open", Message: "upload session is not open"}
	}
	if !now.Before(upload.AbsoluteExpiresAt) || !now.Before(upload.IdleExpiresAt) {
		return Capability{}, &Fault{Status: http.StatusGone, Code: "upload_expired", Message: "upload session has expired"}
	}
	token, grant, err := mintUploadGrant(upload, actor, now, capTTL)
	if err != nil {
		return Capability{}, err
	}
	s.state.Grants[grant.Hash] = &grant
	if err := s.persistLocked(s.state); err != nil {
		delete(s.state.Grants, grant.Hash)
		return Capability{}, err
	}
	return Capability{Token: token, URL: buildURL(uploadID), ExpiresAt: grant.ExpiresAt}, nil
}

func (s *Store) CreateContentGrant(_ context.Context, actor Principal, fileID, kind string, now time.Time, capTTL time.Duration) (File, string, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file := s.state.Files[fileID]
	if file == nil || file.Status == FileDeleted {
		return File{}, "", time.Time{}, notFound("file_not_found", "file does not exist")
	}
	if file.Status != FileCompleted {
		return File{}, "", time.Time{}, &Fault{Status: http.StatusConflict, Code: "file_not_ready", Message: "file content is not ready"}
	}
	token, grant, err := mintGrant(kind, fileID, actor, now, capTTL)
	if err != nil {
		return File{}, "", time.Time{}, err
	}
	s.state.Grants[grant.Hash] = &grant
	if err := s.persistLocked(s.state); err != nil {
		delete(s.state.Grants, grant.Hash)
		return File{}, "", time.Time{}, err
	}
	return cloneFile(*file), token, grant.ExpiresAt, nil
}

func (s *Store) RetainFile(_ context.Context, actor Principal, fileID, retentionID, holderLabel string, permanent bool, ttl time.Duration, now time.Time) (Retention, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file := s.state.Files[fileID]
	if file == nil || file.Status == FileDeleted {
		return Retention{}, notFound("file_not_found", "file does not exist")
	}
	if file.Status != FileCompleted {
		return Retention{}, &Fault{Status: http.StatusConflict, Code: "file_not_ready", Message: "file content is not ready"}
	}
	pruneRetentionsLocked(&s.state, now)

	var prev *Retention
	if existing := s.state.Retentions[retentionID]; existing != nil {
		if existing.FileID != fileID || existing.Holder != actor {
			return Retention{}, &Fault{Status: http.StatusConflict, Code: "retention_conflict", Message: "retention id is already bound to another holder or file"}
		}
		cp := cloneRetention(*existing)
		prev = &cp
	}

	var expiresAt *time.Time
	if !permanent {
		exp := now.Add(ttl)
		expiresAt = &exp
	}

	var updated *Retention
	if prev != nil {
		next := cloneRetention(*prev)
		next.Permanent = permanent
		next.ExpiresAt = expiresAt
		if holderLabel != "" {
			next.HolderLabel = holderLabel
		}
		next.UpdatedAt = now
		updated = &next
	} else {
		updated = &Retention{
			ID:          retentionID,
			FileID:      fileID,
			Holder:      actor,
			HolderLabel: holderLabel,
			Permanent:   permanent,
			ExpiresAt:   expiresAt,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
	}

	s.state.Retentions[retentionID] = updated
	if err := s.persistLocked(s.state); err != nil {
		if prev != nil {
			s.state.Retentions[retentionID] = prev
		} else {
			delete(s.state.Retentions, retentionID)
		}
		return Retention{}, err
	}
	return cloneRetention(*updated), nil
}

func (s *Store) ReleaseFile(_ context.Context, actor Principal, fileID, retentionID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	pruneRetentionsLocked(&s.state, now)
	existing := s.state.Retentions[retentionID]
	if existing == nil {
		return nil
	}
	if existing.FileID != fileID || existing.Holder != actor {
		return &Fault{Status: http.StatusConflict, Code: "retention_conflict", Message: "retention does not belong to this holder and file"}
	}
	delete(s.state.Retentions, retentionID)
	if err := s.persistLocked(s.state); err != nil {
		s.state.Retentions[retentionID] = existing
		return err
	}
	return nil
}

func (s *Store) ValidateChunkUpload(_ context.Context, tokenHash, uploadID string, index int, now time.Time) (Upload, File, *ChunkReceipt, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := validateGrantHashLocked(s.state, tokenHash, "upload", uploadID, now); err != nil {
		return Upload{}, File{}, nil, err
	}
	u := s.state.Uploads[uploadID]
	if u == nil {
		return Upload{}, File{}, nil, notFound("upload_not_found", "upload session does not exist")
	}
	if u.Status != UploadOpen {
		return Upload{}, File{}, nil, &Fault{Status: http.StatusConflict, Code: "upload_not_open", Message: "upload session is not open"}
	}
	if !now.Before(u.IdleExpiresAt) || !now.Before(u.AbsoluteExpiresAt) {
		return Upload{}, File{}, nil, &Fault{Status: http.StatusGone, Code: "upload_expired", Message: "upload session has expired"}
	}
	if index < 0 || index >= u.ChunkCount {
		return Upload{}, File{}, nil, invalid("invalid_chunk_index", "chunk index is outside the upload manifest")
	}
	f := s.state.Files[u.FileID]
	if f == nil {
		return Upload{}, File{}, nil, errors.New("upload references missing file")
	}
	var existing *ChunkReceipt
	if r, ok := u.Chunks[strconv.Itoa(index)]; ok {
		cp := r
		existing = &cp
	}
	// Return lightweight metadata without copying the entire chunks map.
	uploadMeta := *u
	uploadMeta.Chunks = nil
	uploadMeta.IsPacked = s.state.PackedUploads[uploadID] || u.IsPacked
	fileMeta := cloneFile(*f)
	fileMeta.IsPacked = uploadMeta.IsPacked
	return uploadMeta, fileMeta, existing, nil
}

func (s *Store) RecordChunkReceipt(_ context.Context, uploadID string, receipt ChunkReceipt, idleExpiresAt time.Time, now time.Time) (ChunkReceipt, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.state.Uploads[uploadID]
	if u == nil {
		return ChunkReceipt{}, false, notFound("upload_not_found", "upload session does not exist")
	}
	if u.Status != UploadOpen {
		return ChunkReceipt{}, false, &Fault{Status: http.StatusConflict, Code: "upload_not_open", Message: "upload session is not open"}
	}
	if !now.Before(u.AbsoluteExpiresAt) || !now.Before(u.IdleExpiresAt) {
		return ChunkReceipt{}, false, &Fault{Status: http.StatusGone, Code: "upload_expired", Message: "upload session has expired"}
	}
	key := strconv.Itoa(receipt.Index)
	if existing, ok := u.Chunks[key]; ok {
		if existing.SHA256 != receipt.SHA256 {
			return ChunkReceipt{}, false, &Fault{Status: http.StatusConflict, Code: "chunk_conflict", Message: "chunk was concurrently replaced"}
		}
		return existing, false, nil
	}
	f := s.state.Files[u.FileID]
	if f == nil {
		return ChunkReceipt{}, false, errors.New("upload references missing file")
	}

	if s.state.PackedUploads[uploadID] || u.IsPacked {
		value, err := json.Marshal(persistedReceipt{ChunkReceipt: receipt, IdleExpiresAt: idleExpiresAt})
		if err != nil {
			return ChunkReceipt{}, false, err
		}
		if err := s.receipts.Update(func(tx *bolt.Tx) error {
			b, err := tx.CreateBucketIfNotExists([]byte(uploadID))
			if err != nil {
				return err
			}
			return b.Put([]byte(key), value)
		}); err != nil {
			return ChunkReceipt{}, false, err
		}
		u.Chunks[key] = receipt
		u.UpdatedAt = now
		u.IdleExpiresAt = idleExpiresAt
		f.Status, f.UpdatedAt = FileUploading, now
		f.ReceivedBytes += receipt.SizeBytes
		refreshBatchLocked(&s.state, f.BatchID, now)
		return receipt, true, nil
	}

	// Regular upload: snapshot affected records for O(1) rollback on persist error.
	prevUpload := *u
	prevFile := *f
	var prevBatch Batch
	batch := s.state.Batches[f.BatchID]
	if batch != nil {
		prevBatch = *batch
	}
	u.Chunks[key] = receipt
	u.UpdatedAt = now
	u.IdleExpiresAt = idleExpiresAt
	f.Status, f.UpdatedAt = FileUploading, now
	f.ReceivedBytes += receipt.SizeBytes
	refreshBatchLocked(&s.state, f.BatchID, now)
	if err := s.persistLocked(s.state); err != nil {
		delete(u.Chunks, key)
		u.UpdatedAt = prevUpload.UpdatedAt
		u.IdleExpiresAt = prevUpload.IdleExpiresAt
		*f = prevFile
		if batch != nil {
			*batch = prevBatch
		}
		return ChunkReceipt{}, false, err
	}
	return receipt, true, nil
}

func (s *Store) FinalizeUpload(_ context.Context, tokenHash, uploadID string, now time.Time) (Upload, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validateGrantHashLocked(s.state, tokenHash, "upload", uploadID, now); err != nil {
		return Upload{}, false, err
	}
	u := s.state.Uploads[uploadID]
	if u == nil {
		return Upload{}, false, notFound("upload_not_found", "upload session does not exist")
	}
	if u.Status == UploadCompleted || u.Status == UploadVerifying {
		snap, err := s.uploadSnapshotLocked(u)
		return snap, false, err
	}
	if u.Status != UploadOpen {
		return Upload{}, false, &Fault{Status: http.StatusConflict, Code: "upload_not_open", Message: "upload session cannot be completed"}
	}
	if !now.Before(u.IdleExpiresAt) || !now.Before(u.AbsoluteExpiresAt) {
		return Upload{}, false, &Fault{Status: http.StatusGone, Code: "upload_expired", Message: "upload session has expired"}
	}
	if len(u.Chunks) != u.ChunkCount {
		return Upload{}, false, &Fault{Status: http.StatusConflict, Code: "chunks_incomplete", Message: "not all chunks have been received"}
	}
	f := s.state.Files[u.FileID]
	if f == nil {
		return Upload{}, false, errors.New("upload references missing file")
	}

	prevUploadStatus, prevUploadUpdated := u.Status, u.UpdatedAt
	prevFileStatus, prevFileUpdated := f.Status, f.UpdatedAt
	var prevBatch Batch
	batch := s.state.Batches[f.BatchID]
	if batch != nil {
		prevBatch = *batch
	}

	u.Status, u.UpdatedAt = UploadVerifying, now
	f.Status, f.UpdatedAt = FileVerifying, now
	refreshBatchLocked(&s.state, f.BatchID, now)

	if err := s.persistLocked(s.state); err != nil {
		u.Status, u.UpdatedAt = prevUploadStatus, prevUploadUpdated
		f.Status, f.UpdatedAt = prevFileStatus, prevFileUpdated
		if batch != nil {
			*batch = prevBatch
		}
		return Upload{}, false, err
	}
	return cloneUpload(*u), true, nil
}

func (s *Store) ListVerifyingUploads(_ context.Context) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var ids []string
	for id, u := range s.state.Uploads {
		if u.Status == UploadVerifying {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (s *Store) GetUploadForVerification(_ context.Context, uploadID string) (Upload, File, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u := s.state.Uploads[uploadID]
	if u == nil || u.Status != UploadVerifying {
		return Upload{}, File{}, false, nil
	}
	f := s.state.Files[u.FileID]
	if f == nil {
		return Upload{}, File{}, false, errors.New("upload references missing file")
	}
	uploadCopy := *u
	uploadCopy.Chunks = nil
	uploadCopy.IsPacked = s.state.PackedUploads[uploadID] || u.IsPacked
	fileCopy := cloneFile(*f)
	fileCopy.IsPacked = uploadCopy.IsPacked
	return uploadCopy, fileCopy, true, nil
}

func (s *Store) CompleteVerification(_ context.Context, uploadID, fileID, actualSHA256 string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.state.Uploads[uploadID]
	f := s.state.Files[fileID]
	if u == nil || f == nil || u.Status != UploadVerifying {
		return nil
	}
	prevUpload := *u
	prevFile := *f
	var prevBatch Batch
	batch := s.state.Batches[f.BatchID]
	if batch != nil {
		prevBatch = *batch
	}

	u.Status, u.UpdatedAt = UploadCompleted, now
	f.Status, f.UpdatedAt, f.TransferComplete = FileCompleted, now, &now
	f.SHA256 = actualSHA256
	refreshBatchLocked(&s.state, f.BatchID, now)

	if err := s.persistLocked(s.state); err != nil {
		*u = prevUpload
		*f = prevFile
		if batch != nil {
			*batch = prevBatch
		}
		return err
	}
	if s.state.PackedUploads[uploadID] {
		u.Chunks = nil
	}
	return nil
}

func (s *Store) FailVerification(_ context.Context, uploadID, failure string, now time.Time) (Upload, File, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.state.Uploads[uploadID]
	if u == nil {
		return Upload{}, File{}, false, nil
	}
	f := s.state.Files[u.FileID]
	if f == nil {
		return Upload{}, File{}, false, errors.New("upload references missing file")
	}
	prevUpload := *u
	prevFile := *f
	var prevBatch Batch
	batch := s.state.Batches[f.BatchID]
	if batch != nil {
		prevBatch = *batch
	}

	u.Status, u.UpdatedAt, u.Failure = UploadFailed, now, failure
	f.Status, f.UpdatedAt, f.Failure = FileFailed, now, failure
	refreshBatchLocked(&s.state, f.BatchID, now)

	if err := s.persistLocked(s.state); err != nil {
		*u = prevUpload
		*f = prevFile
		if batch != nil {
			*batch = prevBatch
		}
		return Upload{}, File{}, false, err
	}
	isPacked := s.state.PackedUploads[uploadID] || u.IsPacked
	if isPacked {
		u.Chunks = nil
	}
	uCopy := *u
	uCopy.Chunks = nil
	uCopy.IsPacked = isPacked
	fCopy := cloneFile(*f)
	fCopy.IsPacked = isPacked
	return uCopy, fCopy, true, nil
}

func (s *Store) CompleteBatch(_ context.Context, batchID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	batch := s.state.Batches[batchID]
	if batch == nil || batch.Status == BatchDeleted {
		return notFound("batch_not_found", "batch does not exist")
	}
	if batch.Status == BatchCompleted {
		return nil
	}
	if batch.Status != BatchReady {
		return &Fault{Status: http.StatusConflict, Code: "batch_not_ready", Message: "all files must pass verification before the batch can complete"}
	}
	prevStatus, prevUpdated, prevCompleted := batch.Status, batch.UpdatedAt, batch.CompletedAt
	batch.Status, batch.UpdatedAt, batch.CompletedAt = BatchCompleted, now, &now
	if err := s.persistLocked(s.state); err != nil {
		batch.Status, batch.UpdatedAt, batch.CompletedAt = prevStatus, prevUpdated, prevCompleted
		return err
	}
	return nil
}

func (s *Store) GetFile(_ context.Context, fileID string) (File, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	file := s.state.Files[fileID]
	if file == nil || file.Status == FileDeleted {
		return File{}, notFound("file_not_found", "file does not exist")
	}
	out := cloneFile(*file)
	out.IsPacked = s.state.PackedUploads[file.UploadID] || file.IsPacked
	return out, nil
}

func (s *Store) ListFiles(_ context.Context, filters FileFilters) (ListFilesResponse, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := ListFilesResponse{}
	var items []File
	for _, file := range s.state.Files {
		if file.Status == FileDeleted {
			continue
		}
		batch := s.state.Batches[file.BatchID]
		if batch == nil || batch.Status == BatchDeleted {
			continue
		}
		if filters.Namespace != "" && batch.Namespace != filters.Namespace {
			continue
		}
		if filters.Status != "" && file.Status != filters.Status {
			continue
		}
		if filters.ProducerID != "" && batch.Producer.ID != filters.ProducerID {
			continue
		}
		if filters.DeviceID != "" && batch.OriginalSource.DeviceID != filters.DeviceID {
			continue
		}
		if filters.BatchID != "" && file.BatchID != filters.BatchID {
			continue
		}
		if filters.CreatedFrom != nil && file.CreatedAt.Before(*filters.CreatedFrom) {
			continue
		}
		if filters.CreatedTo != nil && file.CreatedAt.After(*filters.CreatedTo) {
			continue
		}
		items = append(items, cloneFile(*file))
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].ID > items[j].ID
		}
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})
	start := 0
	if filters.Cursor != "" {
		for index := range items {
			if items[index].ID == filters.Cursor {
				start = index + 1
				break
			}
		}
	}
	limit := filters.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if start > len(items) {
		start = len(items)
	}
	end := min(start+limit, len(items))
	result.Items = items[start:end]
	if end < len(items) && end > 0 {
		result.NextCursor = items[end-1].ID
	}
	return result, nil
}

func (s *Store) ListBatchFiles(_ context.Context, filters FileFilters) (ListBatchFilesResponse, error) {
	result := ListBatchFilesResponse{}
	if filters.Page < 0 || filters.Page > 100000 || (filters.Page > 0 && filters.Cursor != "") || len([]rune(filters.Search)) > 200 {
		return result, invalid("invalid_query", "invalid page or search")
	}
	search := strings.ToLower(strings.TrimSpace(filters.Search))

	s.mu.RLock()
	defer s.mu.RUnlock()

	groups := make([]BatchFileGroup, 0, len(s.state.Batches))
	for _, batch := range s.state.Batches {
		if batch.Status == BatchDeleted {
			continue
		}
		if filters.Namespace != "" && batch.Namespace != filters.Namespace {
			continue
		}
		if filters.ProducerID != "" && batch.Producer.ID != filters.ProducerID {
			continue
		}
		if filters.DeviceID != "" && batch.OriginalSource.DeviceID != filters.DeviceID {
			continue
		}
		if filters.BatchID != "" && batch.ID != filters.BatchID {
			continue
		}
		if filters.CreatedFrom != nil && batch.CreatedAt.Before(*filters.CreatedFrom) {
			continue
		}
		if filters.CreatedTo != nil && batch.CreatedAt.After(*filters.CreatedTo) {
			continue
		}

		group := BatchFileGroup{Batch: cloneBatch(*batch)}
		for _, fileID := range batch.FileIDs {
			file := s.state.Files[fileID]
			if file == nil || file.Status == FileDeleted {
				continue
			}
			if filters.Status != "" && file.Status != filters.Status {
				continue
			}
			group.Files = append(group.Files, cloneFile(*file))
		}
		if len(group.Files) == 0 {
			continue
		}
		if search != "" {
			var b strings.Builder
			b.WriteString(batch.ID)
			b.WriteByte(' ')
			b.WriteString(batch.Namespace)
			b.WriteByte(' ')
			b.WriteString(batch.Producer.ID)
			b.WriteByte(' ')
			b.WriteString(batch.OriginalSource.DeviceID)
			for _, file := range group.Files {
				b.WriteByte(' ')
				b.WriteString(file.OriginalName)
				b.WriteByte(' ')
				b.WriteString(file.ID)
			}
			if !strings.Contains(strings.ToLower(b.String()), search) {
				continue
			}
		}
		groups = append(groups, group)
	}

	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Batch.CreatedAt.Equal(groups[j].Batch.CreatedAt) {
			return groups[i].Batch.ID > groups[j].Batch.ID
		}
		return groups[i].Batch.CreatedAt.After(groups[j].Batch.CreatedAt)
	})

	start := 0
	if filters.Cursor != "" {
		found := false
		for index := range groups {
			if groups[index].Batch.ID == filters.Cursor {
				start, found = index+1, true
				break
			}
		}
		if !found {
			return ListBatchFilesResponse{}, invalid("invalid_cursor", "cursor does not identify a batch in the filtered result")
		}
	}
	limit := filters.Limit
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	result.TotalCount = len(groups)
	if filters.Page > 0 {
		start = min((filters.Page-1)*limit, len(groups))
	}
	end := min(start+limit, len(groups))
	result.Items = groups[start:end]
	if end < len(groups) && end > 0 {
		result.NextCursor = groups[end-1].Batch.ID
	}
	return result, nil
}

func (s *Store) MarkFileDeleted(_ context.Context, actor Principal, fileID, reason string, condition DeleteFileCondition, now time.Time) (DeletedFileTarget, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file := s.state.Files[fileID]
	if file == nil {
		if !condition.Empty() {
			return DeletedFileTarget{}, false, notFound("file_not_found", "file does not exist")
		}
		return DeletedFileTarget{}, false, nil
	}
	if !condition.Empty() {
		batch := s.state.Batches[file.BatchID]
		if batch == nil {
			return DeletedFileTarget{}, false, errors.New("file refers to a missing batch")
		}
		if file.BatchID != condition.BatchID || file.UploadID != condition.UploadID ||
			batch.Namespace != condition.Namespace || batch.Producer != actor {
			return DeletedFileTarget{}, false, &Fault{
				Status:  http.StatusConflict,
				Code:    "delete_ownership_mismatch",
				Message: "file ownership does not match the destructive request",
			}
		}
	}
	pruneRetentionsLocked(&s.state, now)
	for _, retention := range s.state.Retentions {
		if retention.FileID == fileID {
			return DeletedFileTarget{}, false, &Fault{Status: http.StatusConflict, Code: "file_retained", Message: "file is retained by an active consumer"}
		}
	}
	target := DeletedFileTarget{
		FileID:   file.ID,
		UploadID: file.UploadID,
		IsPacked: s.state.PackedUploads[file.UploadID] || file.IsPacked,
	}
	if file.Status == FileDeleted {
		return target, true, nil
	}

	prevFile := cloneFile(*file)
	var prevUpload *Upload
	upload := s.state.Uploads[file.UploadID]
	if upload != nil {
		cp := *upload
		prevUpload = &cp
	}
	var prevBatch *Batch
	batch := s.state.Batches[file.BatchID]
	if batch != nil {
		cp := cloneBatch(*batch)
		prevBatch = &cp
	}
	removedGrants := map[string]*Grant{}

	file.Status, file.UpdatedAt = FileDeleted, now
	file.Deleted = &DeleteRecord{Actor: actor, Reason: reason, At: now}
	if upload != nil && upload.Status != UploadCompleted {
		upload.Status, upload.UpdatedAt = UploadDiscarded, now
	}
	for hash, grant := range s.state.Grants {
		if grant.TargetID == fileID || grant.TargetID == file.UploadID {
			removedGrants[hash] = grant
			delete(s.state.Grants, hash)
		}
	}
	refreshBatchLocked(&s.state, file.BatchID, now)

	if err := s.persistLocked(s.state); err != nil {
		*file = prevFile
		if upload != nil && prevUpload != nil {
			*upload = *prevUpload
		}
		if batch != nil && prevBatch != nil {
			*batch = *prevBatch
		}
		for h, g := range removedGrants {
			s.state.Grants[h] = g
		}
		return DeletedFileTarget{}, false, err
	}
	return target, true, nil
}

func (s *Store) MarkBatchDeleted(_ context.Context, actor Principal, batchID, reason string, now time.Time) ([]DeletedFileTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	batch := s.state.Batches[batchID]
	if batch == nil {
		return nil, nil
	}
	if batch.Status == BatchDeleted {
		var pending []DeletedFileTarget
		for _, fileID := range batch.FileIDs {
			file := s.state.Files[fileID]
			if file == nil {
				continue
			}
			if _, cleaned := s.state.PhysicalDeleted[fileID]; !cleaned {
				pending = append(pending, DeletedFileTarget{
					FileID:   file.ID,
					UploadID: file.UploadID,
					IsPacked: s.state.PackedUploads[file.UploadID] || file.IsPacked,
				})
			}
		}
		return pending, nil
	}
	pruneRetentionsLocked(&s.state, now)
	for _, fileID := range batch.FileIDs {
		for _, retention := range s.state.Retentions {
			if retention.FileID == fileID {
				return nil, &Fault{Status: http.StatusConflict, Code: "file_retained", Message: "batch contains a file retained by an active consumer"}
			}
		}
	}

	prevBatch := cloneBatch(*batch)
	prevFiles := map[string]File{}
	prevUploads := map[string]Upload{}
	removedGrants := map[string]*Grant{}
	var targets []DeletedFileTarget

	batch.Status, batch.UpdatedAt = BatchDeleted, now
	batch.Deleted = &DeleteRecord{Actor: actor, Reason: reason, At: now}
	for _, fileID := range batch.FileIDs {
		file := s.state.Files[fileID]
		if file == nil {
			continue
		}
		prevFiles[fileID] = cloneFile(*file)
		file.Status, file.UpdatedAt = FileDeleted, now
		file.Deleted = &DeleteRecord{Actor: actor, Reason: reason, At: now}
		if upload := s.state.Uploads[file.UploadID]; upload != nil && upload.Status != UploadCompleted {
			prevUploads[upload.ID] = *upload
			upload.Status, upload.UpdatedAt = UploadDiscarded, now
		}
		targets = append(targets, DeletedFileTarget{
			FileID:   file.ID,
			UploadID: file.UploadID,
			IsPacked: s.state.PackedUploads[file.UploadID] || file.IsPacked,
		})
	}
	for hash, grant := range s.state.Grants {
		for _, target := range targets {
			if grant.TargetID == target.FileID || grant.TargetID == target.UploadID {
				removedGrants[hash] = grant
				delete(s.state.Grants, hash)
				break
			}
		}
	}

	if err := s.persistLocked(s.state); err != nil {
		*batch = prevBatch
		for id, f := range prevFiles {
			cp := f
			s.state.Files[id] = &cp
		}
		for id, u := range prevUploads {
			cp := u
			s.state.Uploads[id] = &cp
		}
		for h, g := range removedGrants {
			s.state.Grants[h] = g
		}
		return nil, err
	}
	return targets, nil
}

func (s *Store) MarkFilePhysicalDeleted(_ context.Context, fileID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	file := s.state.Files[fileID]
	if file == nil {
		return nil
	}
	s.state.PhysicalDeleted[fileID] = now
	if s.state.PackedUploads[file.UploadID] || file.IsPacked {
		s.deleteReceiptBucketLocked(file.UploadID)
	}
	return s.persistLocked(s.state)
}

func (s *Store) ValidateContentGrant(_ context.Context, tokenHash, kind, fileID string, now time.Time) (File, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := validateGrantHashLocked(s.state, tokenHash, kind, fileID, now); err != nil {
		return File{}, err
	}
	file := s.state.Files[fileID]
	if file == nil || file.Status == FileDeleted {
		return File{}, notFound("file_not_found", "file does not exist")
	}
	if file.Status != FileCompleted {
		return File{}, &Fault{Status: http.StatusConflict, Code: "file_not_ready", Message: "file content is not ready"}
	}
	out := cloneFile(*file)
	out.IsPacked = s.state.PackedUploads[file.UploadID] || file.IsPacked
	return out, nil
}

func (s *Store) SweepExpired(_ context.Context, now time.Time, unboundDraftTTL, deletedTombstoneTTL time.Duration) (SweepResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var res SweepResult
	changed := false

	for hash, grant := range s.state.Grants {
		if !now.Before(grant.ExpiresAt) {
			delete(s.state.Grants, hash)
			res.RemovedGrants++
			changed = true
		}
	}

	res.RemovedRetentions = pruneRetentionsLocked(&s.state, now)
	if res.RemovedRetentions > 0 {
		changed = true
	}

	for key, rec := range s.state.Idempotency {
		if !rec.ExpiresAt.IsZero() && !now.Before(rec.ExpiresAt) {
			delete(s.state.Idempotency, key)
			res.RemovedIdempotency++
			changed = true
		}
	}

	for id, upload := range s.state.Uploads {
		if upload.Status != UploadOpen || (now.Before(upload.IdleExpiresAt) && now.Before(upload.AbsoluteExpiresAt)) {
			continue
		}
		upload.Status, upload.UpdatedAt = UploadExpired, now
		file := s.state.Files[upload.FileID]
		if file == nil {
			return SweepResult{}, errors.New("upload references missing file")
		}
		file.Status, file.UpdatedAt, file.Failure = FileFailed, now, "upload session expired"
		refreshBatchLocked(&s.state, file.BatchID, now)
		isPacked := s.state.PackedUploads[id] || upload.IsPacked
		if isPacked {
			upload.Chunks = nil
			s.deleteReceiptBucketLocked(id)
		}
		res.ExpiredUploads = append(res.ExpiredUploads, ExpiredUploadTarget{UploadID: id, IsPacked: isPacked})
		changed = true
	}

	if unboundDraftTTL > 0 {
		retainedFiles := map[string]bool{}
		for _, r := range s.state.Retentions {
			retainedFiles[r.FileID] = true
		}
		cutoff := now.Add(-unboundDraftTTL)
		gcActor := Principal{Type: "SERVICE", ID: "system:gc"}
		for _, file := range s.state.Files {
			if file.Status != FileCompleted || retainedFiles[file.ID] {
				continue
			}
			completedAt := file.UpdatedAt
			if file.TransferComplete != nil {
				completedAt = *file.TransferComplete
			}
			if completedAt.After(cutoff) {
				continue
			}
			file.Status, file.UpdatedAt = FileDeleted, now
			file.Deleted = &DeleteRecord{Actor: gcActor, Reason: "unbound_draft_expired", At: now}
			for hash, grant := range s.state.Grants {
				if grant.TargetID == file.ID || grant.TargetID == file.UploadID {
					delete(s.state.Grants, hash)
				}
			}
			refreshBatchLocked(&s.state, file.BatchID, now)
			changed = true
		}
	}

	for _, file := range s.state.Files {
		if file.Status == FileDeleted {
			if _, cleaned := s.state.PhysicalDeleted[file.ID]; !cleaned {
				res.PendingPhysicalDeletes = append(res.PendingPhysicalDeletes, DeletedFileTarget{
					FileID:   file.ID,
					UploadID: file.UploadID,
					IsPacked: s.state.PackedUploads[file.UploadID] || file.IsPacked,
				})
			}
		}
	}

	if deletedTombstoneTTL > 0 {
		tombstoneCutoff := now.Add(-deletedTombstoneTTL)
		for fileID, cleanedAt := range s.state.PhysicalDeleted {
			if cleanedAt.After(tombstoneCutoff) {
				continue
			}
			file := s.state.Files[fileID]
			if file == nil {
				delete(s.state.PhysicalDeleted, fileID)
				changed = true
				continue
			}
			if file.Status != FileDeleted {
				continue
			}
			batch := s.state.Batches[file.BatchID]
			if batch != nil && batch.Status != BatchDeleted {
				continue
			}
			delete(s.state.Uploads, file.UploadID)
			delete(s.state.PackedUploads, file.UploadID)
			delete(s.state.Files, fileID)
			delete(s.state.PhysicalDeleted, fileID)
			res.PurgedTombstones++
			changed = true
		}
		for batchID, batch := range s.state.Batches {
			if batch.Status != BatchDeleted {
				continue
			}
			hasRemainingFile := false
			for _, fid := range batch.FileIDs {
				if s.state.Files[fid] != nil {
					hasRemainingFile = true
					break
				}
			}
			if !hasRemainingFile && batch.Deleted != nil && !batch.Deleted.At.After(tombstoneCutoff) {
				delete(s.state.Batches, batchID)
				for key, rec := range s.state.Idempotency {
					if rec.BatchID == batchID {
						delete(s.state.Idempotency, key)
					}
				}
				changed = true
			}
		}
	}

	if changed {
		if err := s.persistLocked(s.state); err != nil {
			return SweepResult{}, err
		}
	}
	return res, nil
}

func pruneRetentionsLocked(state *State, now time.Time) int64 {
	var removed int64
	for id, retention := range state.Retentions {
		if retention.Permanent {
			continue
		}
		if retention.ExpiresAt != nil && !now.Before(*retention.ExpiresAt) {
			delete(state.Retentions, id)
			removed++
		}
	}
	return removed
}

func validateGrantHashLocked(state State, tokenHash, kind, target string, now time.Time) error {
	if tokenHash == "" {
		return &Fault{Status: http.StatusUnauthorized, Code: "capability_required", Message: "data capability is required"}
	}
	grant := state.Grants[tokenHash]
	if grant == nil || grant.Kind != kind || grant.TargetID != target || !now.Before(grant.ExpiresAt) {
		return &Fault{Status: http.StatusUnauthorized, Code: "invalid_capability", Message: "data capability is invalid or expired"}
	}
	return nil
}

func maxTimestamp(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

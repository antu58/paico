package files

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type syncMutex = sync.Mutex

const maxRetentionTTLSeconds int64 = 365 * 24 * 60 * 60

type Config struct {
	DefaultChunkSize       int64
	MaxChunkSize           int64
	MaxFileBytes           int64
	MaxBatchBytes          int64
	MaxManagedBytes        int64
	MinimumFreeBytes       int64
	CapabilityTTL          time.Duration
	RetentionTTL           time.Duration
	SessionIdleTTL         time.Duration
	SessionAbsoluteTTL     time.Duration
	IdempotencyTTL         time.Duration
	UnboundDraftTTL        time.Duration
	DeletedTombstoneTTL    time.Duration
	MaxConcurrentWriters   int
	MaxConcurrentVerifiers int
	DataPublicBaseURL      string
	Clock                  func() time.Time
	AvailableBytes         func(string) (int64, error)
}

type Service struct {
	store       MetadataStore
	layout      *StorageLayout
	config      Config
	uploadLocks *uploadLockTable
	partLocks   [128]sync.Mutex
	writers     chan struct{}
	verifiers   chan struct{}
	verifying   sync.Map
	verifyMu    sync.Mutex
	closing     bool
	verifyWG    sync.WaitGroup
}

func NewService(store MetadataStore, config Config) *Service {
	if config.Clock == nil {
		config.Clock = time.Now
	}
	if config.DefaultChunkSize <= 0 {
		config.DefaultChunkSize = 1024 * 1024
	}
	if config.MaxChunkSize <= 0 {
		config.MaxChunkSize = 20 * 1024 * 1024
	}
	if config.MaxFileBytes <= 0 {
		config.MaxFileBytes = 100 * 1024 * 1024 * 1024
	}
	if config.MaxBatchBytes <= 0 {
		config.MaxBatchBytes = 200 * 1024 * 1024 * 1024
	}
	if config.CapabilityTTL <= 0 {
		config.CapabilityTTL = 5 * time.Minute
	}
	if config.RetentionTTL <= 0 {
		config.RetentionTTL = 5 * time.Minute
	}
	if config.SessionIdleTTL <= 0 {
		config.SessionIdleTTL = 24 * time.Hour
	}
	if config.SessionAbsoluteTTL <= 0 {
		config.SessionAbsoluteTTL = 7 * 24 * time.Hour
	}
	if config.IdempotencyTTL <= 0 {
		config.IdempotencyTTL = 7 * 24 * time.Hour
	}
	if config.DeletedTombstoneTTL < 0 {
		config.DeletedTombstoneTTL = 0
	}
	if config.MaxConcurrentWriters <= 0 {
		config.MaxConcurrentWriters = 16
	}
	if config.MaxConcurrentVerifiers <= 0 {
		config.MaxConcurrentVerifiers = 2
	}
	if config.AvailableBytes == nil {
		config.AvailableBytes = storageAvailableBytes
	}
	config.DataPublicBaseURL = strings.TrimRight(config.DataPublicBaseURL, "/")
	return &Service{
		store:       store,
		layout:      store.Layout(),
		config:      config,
		uploadLocks: newUploadLockTable(),
		writers:     make(chan struct{}, config.MaxConcurrentWriters),
		verifiers:   make(chan struct{}, config.MaxConcurrentVerifiers),
	}
}

// Ready verifies that both the physical storage volume (writable) and the
// metadata store (PostgreSQL ping or local store open) are healthy.
func (s *Service) Ready(ctx context.Context) error {
	if err := s.layout.CheckWritable(); err != nil {
		return err
	}
	if err := s.store.Ping(ctx); err != nil {
		return fmt.Errorf("metadata store unavailable: %w", err)
	}
	return nil
}

// Close stops accepting new background verifications, waits for active
// verification goroutines up to ctx deadline, and closes the metadata store.
func (s *Service) Close(ctx context.Context) error {
	s.verifyMu.Lock()
	s.closing = true
	s.verifyMu.Unlock()

	done := make(chan struct{})
	go func() {
		s.verifyWG.Wait()
		close(done)
	}()

	var waitErr error
	select {
	case <-done:
	case <-ctx.Done():
		waitErr = ctx.Err()
	}

	closeErr := s.store.Close()
	if waitErr != nil {
		return waitErr
	}
	return closeErr
}

func (s *Service) CreateBatch(actor Principal, idempotencyKey string, request CreateBatchRequest) (BatchResponse, bool, error) {
	if !validIdempotencyKey(idempotencyKey) {
		return BatchResponse{}, false, &Fault{Status: http.StatusBadRequest, Code: "invalid_idempotency_key", Message: "Idempotency-Key must contain 1 to 128 safe characters"}
	}
	uploadChannel, ok := uploadChannelForPrincipal(actor)
	if !ok {
		return BatchResponse{}, false, invalid("invalid_producer_type", "producer type must be SERVICE or USER")
	}
	normalizeBatchRequest(&request)
	chunkSize, total, err := s.validateBatch(request)
	if err != nil {
		return BatchResponse{}, false, err
	}
	var assemblyBytes int64
	for _, f := range request.Files {
		if usePackedFile(f) && 1+(f.SizeBytes-1)/chunkSize > 10000 {
			return BatchResponse{}, false, invalid("too_many_chunks", "large files support up to 10000 chunks; request a larger chunk size")
		}
		if !usePackedFile(f) {
			assemblyBytes += f.SizeBytes
		}
	}

	requestBytes, _ := json.Marshal(request)
	requestHash := hexDigest(requestBytes)
	idempotencyID := actor.Type + ":" + actor.ID + ":" + idempotencyKey

	now := s.config.Clock().UTC()
	batch := Batch{
		ID:             newID(),
		Namespace:      request.Namespace,
		Status:         BatchCreated,
		Producer:       actor,
		UploadChannel:  uploadChannel,
		OriginalSource: request.OriginalSource,
		TotalBytes:     total,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	batchFiles := make([]File, 0, len(request.Files))
	batchUploads := make([]Upload, 0, len(request.Files))
	for _, declaration := range request.Files {
		fileID, uploadID := newID(), newID()
		packed := usePackedFile(declaration)
		file := File{
			ID:               fileID,
			BatchID:          batch.ID,
			UploadID:         uploadID,
			ItemKey:          declaration.ItemKey,
			Role:             declaration.Role,
			GroupKey:         declaration.GroupKey,
			RelatedItemKey:   declaration.RelatedItemKey,
			SequenceNo:       declaration.SequenceNo,
			SegmentStartMs:   declaration.SegmentStartMs,
			SegmentEndMs:     declaration.SegmentEndMs,
			OriginalName:     declaration.OriginalName,
			MimeType:         declaration.MimeType,
			SizeBytes:        declaration.SizeBytes,
			ExpectedChecksum: declaration.ExpectedChecksum,
			Status:           FilePending,
			CreatedAt:        now,
			UpdatedAt:        now,
			IsPacked:         packed,
		}
		count := int((file.SizeBytes + chunkSize - 1) / chunkSize)
		upload := Upload{
			ID:                uploadID,
			FileID:            fileID,
			Status:            UploadOpen,
			ChunkSizeBytes:    chunkSize,
			ChunkCount:        count,
			Chunks:            map[string]ChunkReceipt{},
			CreatedAt:         now,
			UpdatedAt:         now,
			IdleExpiresAt:     now.Add(s.config.SessionIdleTTL),
			AbsoluteExpiresAt: now.Add(s.config.SessionAbsoluteTTL),
			IsPacked:          packed,
		}
		batch.FileIDs = append(batch.FileIDs, fileID)
		batchFiles = append(batchFiles, file)
		batchUploads = append(batchUploads, upload)
	}

	return s.store.CreateBatch(context.Background(), CreateBatchInput{
		Actor:          actor,
		IdempotencyID:  idempotencyID,
		RequestHash:    requestHash,
		Batch:          batch,
		Files:          batchFiles,
		Uploads:        batchUploads,
		Now:            now,
		CapabilityTTL:  s.config.CapabilityTTL,
		IdempotencyTTL: s.config.IdempotencyTTL,
		CapacityCheck: func(usage CapacityUsage) error {
			return s.checkCapacity(usage, total, assemblyBytes)
		},
		BuildUploadURL: func(uploadID string) string {
			return s.config.DataPublicBaseURL + "/v1/uploads/" + uploadID
		},
	})
}

func uploadChannelForPrincipal(principal Principal) (string, bool) {
	switch principal.Type {
	case "SERVICE":
		return UploadChannelInternalService, true
	case "USER":
		return UploadChannelWeb, true
	default:
		return "", false
	}
}

func (s *Service) GetBatch(batchID string) (BatchView, error) {
	return s.store.GetBatch(context.Background(), batchID)
}

func (s *Service) GetUpload(uploadID string) (Upload, error) {
	return s.store.GetUpload(context.Background(), uploadID)
}

func (s *Service) RenewUploadCredential(actor Principal, uploadID string) (Capability, error) {
	return s.store.RenewUploadCredential(
		context.Background(),
		actor,
		uploadID,
		s.config.Clock().UTC(),
		s.config.CapabilityTTL,
		func(id string) string {
			return s.config.DataPublicBaseURL + "/v1/uploads/" + id
		},
	)
}

func (s *Service) CreateReadCredential(actor Principal, fileID string) (Capability, error) {
	_, token, expires, err := s.store.CreateContentGrant(
		context.Background(),
		actor,
		fileID,
		"read",
		s.config.Clock().UTC(),
		s.config.CapabilityTTL,
	)
	if err != nil {
		return Capability{}, err
	}
	return Capability{
		Token:     token,
		URL:       s.config.DataPublicBaseURL + "/v1/files/" + fileID + "/content",
		ExpiresAt: expires,
	}, nil
}

func (s *Service) CreateDownloadURL(actor Principal, fileID string) (DownloadURL, error) {
	file, token, expires, err := s.store.CreateContentGrant(
		context.Background(),
		actor,
		fileID,
		"download-url",
		s.config.Clock().UTC(),
		s.config.CapabilityTTL,
	)
	if err != nil {
		return DownloadURL{}, err
	}
	// Some external downloaders infer the file format from the URL rather than
	// Content-Disposition. Keep the original filename last, without a query
	// string, while retaining the same expiring, file-bound capability.
	target, err := url.Parse(s.config.DataPublicBaseURL + "/v1/files/" + fileID + "/downloads/" + token + "/" + url.PathEscape(file.OriginalName))
	if err != nil {
		return DownloadURL{}, fmt.Errorf("build download URL: %w", err)
	}
	return DownloadURL{URL: target.String(), ExpiresAt: expires}, nil
}

func (s *Service) RetainFile(actor Principal, fileID, retentionID string) (Retention, error) {
	return s.RetainFileWithOptions(actor, fileID, RetainFileRequest{RetentionID: retentionID})
}

func (s *Service) RetainFileWithOptions(actor Principal, fileID string, req RetainFileRequest) (Retention, error) {
	if req.TTLSeconds < 0 || req.TTLSeconds > maxRetentionTTLSeconds {
		return Retention{}, invalid("invalid_ttl", "ttlSeconds must be between 1 and 31536000")
	}
	holderLabel := strings.TrimSpace(req.Holder)
	if len(holderLabel) > 128 || hasControlChars(holderLabel) {
		return Retention{}, invalid("invalid_holder", "holder must be 0 to 128 printable characters")
	}

	retentionID := strings.TrimSpace(req.RetentionID)
	if retentionID != "" {
		if !validRetentionID(retentionID) {
			return Retention{}, invalid("invalid_retention_id", "retention id must contain 1 to 128 safe characters")
		}
	} else {
		retentionID = deriveRetentionID(actor, fileID, holderLabel)
	}

	ttl := s.config.RetentionTTL
	if req.TTLSeconds > 0 {
		ttl = time.Duration(req.TTLSeconds) * time.Second
	}
	return s.store.RetainFile(
		context.Background(),
		actor,
		fileID,
		retentionID,
		holderLabel,
		req.Permanent,
		ttl,
		s.config.Clock().UTC(),
	)
}

func (s *Service) ReleaseFile(actor Principal, fileID, retentionID string) error {
	if !validRetentionID(retentionID) {
		return invalid("invalid_retention_id", "retention id must contain 1 to 128 safe characters")
	}
	return s.store.ReleaseFile(context.Background(), actor, fileID, retentionID, s.config.Clock().UTC())
}

func (s *Service) ReleaseFileWithOptions(actor Principal, fileID string, req ReleaseFileRequest) error {
	holderLabel := strings.TrimSpace(req.Holder)
	if len(holderLabel) > 128 || hasControlChars(holderLabel) {
		return invalid("invalid_holder", "holder must be 0 to 128 printable characters")
	}
	retentionID := strings.TrimSpace(req.RetentionID)
	if retentionID != "" {
		if !validRetentionID(retentionID) {
			return invalid("invalid_retention_id", "retention id must contain 1 to 128 safe characters")
		}
	} else {
		retentionID = deriveRetentionID(actor, fileID, holderLabel)
	}
	return s.store.ReleaseFile(context.Background(), actor, fileID, retentionID, s.config.Clock().UTC())
}

func deriveRetentionID(actor Principal, fileID, holderLabel string) string {
	key := actor.Type + "\x00" + actor.ID + "\x00" + actor.Issuer + "\x00" + fileID + "\x00" + holderLabel
	return "hold-" + hexDigest([]byte(key))[:32]
}

func (s *Service) PutChunk(token, uploadID string, index int, declaredHash string, body io.Reader) (ChunkReceipt, bool, error) {
	ctx := context.Background()
	now := s.config.Clock().UTC()
	u, _, _, err := s.store.ValidateChunkUpload(ctx, tokenHashOf(token), uploadID, index, now)
	if err != nil {
		return ChunkReceipt{}, false, err
	}
	if u.IsPacked {
		return s.putPackedChunk(token, uploadID, index, declaredHash, body)
	}

	// Regular (non-packed) upload path: bounded writers + per-uploadID RLock
	// + per-(uploadID, index) stripe lock. Never holds any global lock while
	// reading HTTP request bodies or computing SHA-256.
	select {
	case s.writers <- struct{}{}:
		defer func() { <-s.writers }()
	default:
		return ChunkReceipt{}, false, &Fault{Status: http.StatusTooManyRequests, Code: "upload_busy", Message: "retry this chunk shortly"}
	}

	unlockUpload := s.uploadLocks.RLock(uploadID)
	defer unlockUpload()

	partLock := s.partLockFor(uploadID, index)
	partLock.Lock()
	defer partLock.Unlock()

	now = s.config.Clock().UTC()
	upload, file, existing, err := s.store.ValidateChunkUpload(ctx, tokenHashOf(token), uploadID, index, now)
	if err != nil {
		return ChunkReceipt{}, false, err
	}
	expectedSize := upload.ChunkSizeBytes
	if index == upload.ChunkCount-1 {
		expectedSize = file.SizeBytes - int64(index)*upload.ChunkSizeBytes
	}
	if expectedSize <= 0 {
		return ChunkReceipt{}, false, invalid("invalid_chunk_size", "chunk manifest is invalid")
	}
	if existing != nil {
		if strings.EqualFold(existing.SHA256, declaredHash) && existing.SizeBytes == expectedSize {
			return *existing, false, nil
		}
		return ChunkReceipt{}, false, &Fault{Status: http.StatusConflict, Code: "chunk_conflict", Message: "chunk index already contains different bytes"}
	}
	if !validSHA256(declaredHash) {
		return ChunkReceipt{}, false, invalid("invalid_chunk_sha256", "X-Chunk-SHA256 must be a lowercase SHA-256 digest")
	}

	chunkDir := filepath.Dir(s.layout.ChunkPath(uploadID, index))
	temp, err := os.CreateTemp(chunkDir, ".chunk-*")
	if errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(chunkDir, 0o750); err == nil {
			temp, err = os.CreateTemp(chunkDir, ".chunk-*")
		}
	}
	if err != nil {
		return ChunkReceipt{}, false, fmt.Errorf("create chunk: %w", err)
	}
	tempName := temp.Name()
	defer os.Remove(tempName)

	limited := io.LimitReader(body, expectedSize+1)
	chunkHash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(temp, chunkHash), limited)
	closeErr := temp.Close()
	if copyErr != nil {
		return ChunkReceipt{}, false, fmt.Errorf("write chunk: %w", copyErr)
	}
	if closeErr != nil {
		return ChunkReceipt{}, false, fmt.Errorf("close chunk: %w", closeErr)
	}
	actualHash := hex.EncodeToString(chunkHash.Sum(nil))
	if written != expectedSize {
		return ChunkReceipt{}, false, invalid("chunk_size_mismatch", fmt.Sprintf("chunk must contain exactly %d bytes", expectedSize))
	}
	if actualHash != strings.ToLower(declaredHash) {
		return ChunkReceipt{}, false, invalid("chunk_hash_mismatch", "chunk SHA-256 does not match its bytes")
	}
	if err := os.Rename(tempName, s.layout.ChunkPath(uploadID, index)); err != nil {
		return ChunkReceipt{}, false, fmt.Errorf("publish chunk: %w", err)
	}

	recordedAt := s.config.Clock().UTC()
	receipt := ChunkReceipt{Index: index, SizeBytes: written, SHA256: actualHash, ReceivedAt: recordedAt}
	idleExpires := minTime(recordedAt.Add(s.config.SessionIdleTTL), upload.AbsoluteExpiresAt)
	return s.store.RecordChunkReceipt(ctx, uploadID, receipt, idleExpires, recordedAt)
}

func (s *Service) FinalizeUpload(token, uploadID string) (Upload, bool, error) {
	// Exclusive per-uploadID lock waits for any in-flight PutChunk writers on
	// this uploadID to close their file descriptors before transitioning to
	// VERIFYING. Subsequent late PutChunk calls immediately observe VERIFYING.
	unlockUpload := s.uploadLocks.Lock(uploadID)
	upload, started, err := s.store.FinalizeUpload(context.Background(), tokenHashOf(token), uploadID, s.config.Clock().UTC())
	unlockUpload()
	if err == nil && started {
		s.queueVerification(uploadID)
	}
	return upload, started, err
}

func (s *Service) ResumeVerifications() error {
	ids, err := s.store.ListVerifyingUploads(context.Background())
	if err != nil {
		return err
	}
	for _, id := range ids {
		s.queueVerification(id)
	}
	return nil
}

func (s *Service) queueVerification(id string) {
	s.verifyMu.Lock()
	if s.closing {
		s.verifyMu.Unlock()
		return
	}
	if _, running := s.verifying.LoadOrStore(id, true); running {
		s.verifyMu.Unlock()
		return
	}
	s.verifyWG.Add(1)
	s.verifyMu.Unlock()

	go func() {
		defer s.verifyWG.Done()
		defer s.verifying.Delete(id)
		s.verifyUpload(id)
	}()
}

func (s *Service) verifyUpload(uploadID string) {
	s.verifiers <- struct{}{}
	defer func() { <-s.verifiers }()

	ctx := context.Background()
	u, _, active, err := s.store.GetUploadForVerification(ctx, uploadID)
	if err != nil {
		log.Printf("WARN load verification upload=%s: %v", uploadID, err)
		return
	}
	if !active {
		return
	}
	if u.IsPacked {
		s.verifyPacked(uploadID)
		return
	}

	unlockUpload := s.uploadLocks.Lock(uploadID)
	defer unlockUpload()

	upload, file, active, err := s.store.GetUploadForVerification(ctx, uploadID)
	if err != nil {
		log.Printf("WARN reload verification upload=%s: %v", uploadID, err)
		return
	}
	if !active {
		return
	}

	temp, err := os.CreateTemp(filepath.Join(s.layout.Root(), "objects"), ".object-*")
	if err != nil {
		s.failVerificationLocked(uploadID, err)
		return
	}
	tempName := temp.Name()
	defer os.Remove(tempName)

	sha256Hash := sha256.New()
	writers := []io.Writer{temp, sha256Hash}
	var expectedHash hash.Hash
	if file.ExpectedChecksum.Algorithm == ChecksumMD5 {
		expectedHash = md5.New()
		writers = append(writers, expectedHash)
	}

	var size int64
	for index := 0; index < upload.ChunkCount; index++ {
		chunk, openErr := os.Open(s.layout.ChunkPath(uploadID, index))
		if openErr != nil {
			_ = temp.Close()
			s.failVerificationLocked(uploadID, openErr)
			return
		}
		written, copyErr := io.Copy(io.MultiWriter(writers...), chunk)
		_ = chunk.Close()
		if copyErr != nil {
			_ = temp.Close()
			s.failVerificationLocked(uploadID, copyErr)
			return
		}
		size += written
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		s.failVerificationLocked(uploadID, err)
		return
	}
	if err := temp.Close(); err != nil {
		s.failVerificationLocked(uploadID, err)
		return
	}
	actualSHA256 := hex.EncodeToString(sha256Hash.Sum(nil))
	actualExpected := actualSHA256
	if expectedHash != nil {
		actualExpected = hex.EncodeToString(expectedHash.Sum(nil))
	}
	if size != file.SizeBytes || actualExpected != file.ExpectedChecksum.Value {
		s.failVerificationLocked(uploadID, fmt.Errorf("expected size/%s checksum did not match received content", file.ExpectedChecksum.Algorithm))
		return
	}
	if err := os.Rename(tempName, s.layout.ObjectPath(file.ID)); err != nil {
		s.failVerificationLocked(uploadID, err)
		return
	}
	if err := syncDir(filepath.Dir(s.layout.ObjectPath(file.ID))); err != nil {
		log.Printf("WARN sync object dir file=%s: %v", file.ID, err)
	}
	now := s.config.Clock().UTC()
	if err := s.store.CompleteVerification(ctx, uploadID, file.ID, actualSHA256, now); err != nil {
		log.Printf("WARN persist verification upload=%s: %v", uploadID, err)
		return
	}
	if err := os.RemoveAll(s.layout.UploadDir(uploadID, false)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("WARN remove upload chunk dir upload=%s: %v", uploadID, err)
	}
}

func (s *Service) failVerificationLocked(uploadID string, cause error) {
	log.Printf("file verification failed upload=%s error=%v", uploadID, cause)
	now := s.config.Clock().UTC()
	ctx := context.Background()
	if u, _, active, err := s.store.GetUploadForVerification(ctx, uploadID); err == nil && active {
		if rmErr := os.RemoveAll(s.layout.UploadDir(uploadID, u.IsPacked)); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			log.Printf("WARN cleanup failed upload staging upload=%s: %v", uploadID, rmErr)
		}
	}
	upload, _, ok, err := s.store.FailVerification(ctx, uploadID, "integrity verification failed", now)
	if err != nil {
		log.Printf("WARN persist verification failure upload=%s: %v", uploadID, err)
		return
	}
	if !ok {
		return
	}
	if err := os.RemoveAll(s.layout.UploadDir(uploadID, upload.IsPacked)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("WARN cleanup failed upload staging upload=%s: %v", uploadID, err)
	}
}

func (s *Service) CompleteBatch(batchID string) (BatchView, error) {
	if err := s.store.CompleteBatch(context.Background(), batchID, s.config.Clock().UTC()); err != nil {
		return BatchView{}, err
	}
	return s.GetBatch(batchID)
}

func (s *Service) GetFile(fileID string) (File, error) {
	return s.store.GetFile(context.Background(), fileID)
}

type FileFilters struct {
	Namespace, Status, ProducerID, DeviceID, BatchID, Cursor string
	Limit, Page                                              int
	Search                                                   string
	CreatedFrom, CreatedTo                                   *time.Time
}

func (s *Service) ListFiles(filters FileFilters) (ListFilesResponse, error) {
	return s.store.ListFiles(context.Background(), filters)
}

func (s *Service) ListBatchFiles(filters FileFilters) (ListBatchFilesResponse, error) {
	return s.store.ListBatchFiles(context.Background(), filters)
}

func (s *Service) DeleteFile(actor Principal, fileID, reason string) error {
	return s.DeleteFileWithCondition(actor, fileID, reason, DeleteFileCondition{})
}

func (s *Service) DeleteFileWithCondition(actor Principal, fileID, reason string, condition DeleteFileCondition) error {
	if strings.TrimSpace(reason) == "" {
		return invalid("delete_reason_required", "delete reason is required")
	}
	if !condition.Empty() && (condition.BatchID == "" || condition.UploadID == "" || condition.Namespace == "") {
		return invalid("incomplete_delete_condition", "all expected ownership fields are required together")
	}
	ctx := context.Background()
	now := s.config.Clock().UTC()
	target, found, err := s.store.MarkFileDeleted(ctx, actor, fileID, reason, condition, now)
	if err != nil || !found {
		return err
	}
	return s.removePhysicalFile(ctx, target, now)
}

func (s *Service) DeleteBatch(actor Principal, batchID, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return invalid("delete_reason_required", "delete reason is required")
	}
	ctx := context.Background()
	now := s.config.Clock().UTC()
	targets, err := s.store.MarkBatchDeleted(ctx, actor, batchID, reason, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, target := range targets {
		if rmErr := s.removePhysicalFile(ctx, target, now); rmErr != nil {
			errs = append(errs, rmErr)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) removePhysicalFile(ctx context.Context, target DeletedFileTarget, now time.Time) error {
	if target.UploadID == "" || filepath.Base(target.UploadID) != target.UploadID || target.UploadID == "." || target.UploadID == ".." ||
		target.FileID == "" || filepath.Base(target.FileID) != target.FileID || target.FileID == "." || target.FileID == ".." {
		return errors.New("invalid stored file deletion identity")
	}
	unlockUpload := s.uploadLocks.Lock(target.UploadID)
	defer unlockUpload()

	objPath := s.layout.ContentPath(target.FileID, target.IsPacked)
	if err := os.Remove(objPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("WARN physical remove object failed file=%s: %v", target.FileID, err)
		return fmt.Errorf("remove file object: %w", err)
	}
	uploadDir := s.layout.UploadDir(target.UploadID, target.IsPacked)
	if err := os.RemoveAll(uploadDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("WARN physical remove upload dir failed file=%s upload=%s: %v", target.FileID, target.UploadID, err)
		return fmt.Errorf("remove upload chunks: %w", err)
	}
	if err := s.store.MarkFilePhysicalDeleted(ctx, target.FileID, now); err != nil {
		log.Printf("WARN record physical delete state failed file=%s: %v", target.FileID, err)
		return err
	}
	return nil
}

func (s *Service) OpenContent(token, fileID string) (*os.File, File, error) {
	return s.openContent(token, "read", fileID)
}

func (s *Service) OpenContentFromURL(token, fileID string) (*os.File, File, error) {
	return s.openContent(token, "download-url", fileID)
}

func (s *Service) openContent(token, kind, fileID string) (*os.File, File, error) {
	metadata, err := s.store.ValidateContentGrant(context.Background(), tokenHashOf(token), kind, fileID, s.config.Clock().UTC())
	if err != nil {
		return nil, File{}, err
	}
	content, err := os.Open(s.layout.ContentPath(fileID, metadata.IsPacked))
	if errors.Is(err, os.ErrNotExist) {
		return nil, File{}, notFound("content_not_found", "file content is unavailable")
	}
	return content, metadata, err
}

func (s *Service) SweepExpired() error {
	ctx := context.Background()
	now := s.config.Clock().UTC()
	res, err := s.store.SweepExpired(ctx, now, s.config.UnboundDraftTTL, s.config.DeletedTombstoneTTL)
	if err != nil {
		return err
	}
	var errs []error
	for _, expired := range res.ExpiredUploads {
		unlockUpload := s.uploadLocks.Lock(expired.UploadID)
		rmErr := os.RemoveAll(s.layout.UploadDir(expired.UploadID, expired.IsPacked))
		unlockUpload()
		if rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			log.Printf("WARN sweep remove expired upload dir upload=%s: %v", expired.UploadID, rmErr)
			errs = append(errs, rmErr)
		}
	}
	for _, pending := range res.PendingPhysicalDeletes {
		if rmErr := s.removePhysicalFile(ctx, pending, now); rmErr != nil {
			// Logged inside removePhysicalFile; leave pending for next sweep.
			errs = append(errs, rmErr)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) checkCapacity(usage CapacityUsage, requested, assemblyBytes int64) error {
	managed := usage.ManagedBytes
	remaining := usage.RemainingRegularBytes
	packedRemaining := usage.RemainingPackedBytes

	if s.config.MaxManagedBytes > 0 && (requested > s.config.MaxManagedBytes || managed > s.config.MaxManagedBytes-requested) {
		return &Fault{Status: http.StatusInsufficientStorage, Code: "capacity_limit", Message: "declared batch size exceeds the configured managed capacity"}
	}
	// Small/regular files need assembly space. Packed uploads publish their existing inode.
	if assemblyBytes > math.MaxInt64/2 || remaining > math.MaxInt64-2*assemblyBytes || packedRemaining > math.MaxInt64-(requested-assemblyBytes) {
		return &Fault{Status: http.StatusInsufficientStorage, Code: "capacity_limit", Message: "reservation overflow"}
	}
	remaining += 2 * assemblyBytes
	packedRemaining += requested - assemblyBytes

	root := s.layout.Root()
	large := filepath.Join(root, "large")
	var normalFS, largeFS syscall.Stat_t
	if err := syscall.Stat(root, &normalFS); err != nil {
		return err
	}
	if err := syscall.Stat(large, &largeFS); err != nil {
		return err
	}
	if normalFS.Dev == largeFS.Dev {
		if remaining > math.MaxInt64-packedRemaining {
			return &Fault{Status: http.StatusInsufficientStorage, Code: "capacity_limit", Message: "reservation overflow"}
		}
		remaining += packedRemaining
		packedRemaining = 0
	}
	paths := []struct {
		path     string
		required int64
	}{
		{root, remaining},
		{large, packedRemaining},
	}
	for _, entry := range paths {
		if entry.required == 0 {
			continue
		}
		available, err := s.config.AvailableBytes(entry.path)
		if err != nil {
			return fmt.Errorf("inspect storage capacity: %w", err)
		}
		if available < s.config.MinimumFreeBytes || entry.required > available-s.config.MinimumFreeBytes {
			return &Fault{Status: http.StatusInsufficientStorage, Code: "disk_watermark", Message: "storage watermark cannot reserve the declared batch size"}
		}
	}
	return nil
}

func storageAvailableBytes(root string) (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(root, &stat); err != nil {
		return 0, err
	}
	if stat.Bsize <= 0 || stat.Bavail > uint64(math.MaxInt64/int64(stat.Bsize)) {
		return 0, errors.New("storage capacity exceeds the supported range")
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}

func mintGrant(kind, targetID string, subject Principal, now time.Time, ttl time.Duration) (string, Grant, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", Grant{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	hash := hexDigest([]byte(token))
	expires := now.Add(ttl)
	return token, Grant{
		Hash:      hash,
		Kind:      kind,
		TargetID:  targetID,
		Subject:   subject,
		CreatedAt: now,
		ExpiresAt: expires,
	}, nil
}

func mintUploadGrant(upload *Upload, subject Principal, now time.Time, ttl time.Duration) (string, Grant, error) {
	token, grant, err := mintGrant("upload", upload.ID, subject, now, ttl)
	if err != nil {
		return "", Grant{}, err
	}
	grant.ExpiresAt = minTime(grant.ExpiresAt, minTime(upload.IdleExpiresAt, upload.AbsoluteExpiresAt))
	return token, grant, nil
}

func tokenHashOf(token string) string {
	if token == "" {
		return ""
	}
	return hexDigest([]byte(token))
}

func refreshBatchLocked(state *State, batchID string, now time.Time) {
	batch := state.Batches[batchID]
	if batch == nil || batch.Status == BatchDeleted || batch.Status == BatchCompleted {
		return
	}
	status := BatchCreated
	allCompleted := true
	for _, fileID := range batch.FileIDs {
		file := state.Files[fileID]
		if file == nil {
			status, allCompleted = BatchFailed, false
			break
		}
		switch file.Status {
		case FileFailed, FileDeleted:
			status, allCompleted = BatchFailed, false
		case FileVerifying:
			if status != BatchFailed {
				status = BatchVerifying
			}
			allCompleted = false
		case FileUploading:
			if status == BatchCreated {
				status = BatchUploading
			}
			allCompleted = false
		case FilePending:
			allCompleted = false
		}
	}
	if allCompleted {
		status = BatchReady
	}
	batch.Status, batch.UpdatedAt = status, now
}

func (s *Service) validateBatch(request CreateBatchRequest) (int64, int64, error) {
	if !validNamespace(request.Namespace) {
		return 0, 0, invalid("invalid_namespace", "namespace must be a lowercase stable identifier")
	}
	if len(request.Files) == 0 || len(request.Files) > 1000 {
		return 0, 0, invalid("invalid_file_count", "batch must contain 1 to 1000 files")
	}
	chunkSize := request.ChunkSizeBytes
	if chunkSize == 0 {
		chunkSize = s.config.DefaultChunkSize
		for _, f := range request.Files {
			if usePackedFile(f) {
				chunkSize = min(s.config.MaxChunkSize, max(chunkSize, packedFileThreshold))
				break
			}
		}
	}
	if chunkSize <= 0 || chunkSize > s.config.MaxChunkSize {
		return 0, 0, invalid("invalid_chunk_size", "chunk size exceeds the configured limit")
	}
	keys := map[string]bool{}
	declarations := map[string]FileDeclaration{}
	sequences := map[string]bool{}
	var total int64
	for _, file := range request.Files {
		if !validItemKey(file.ItemKey) || keys[file.ItemKey] {
			return 0, 0, invalid("invalid_item_key", "batch itemKey values must be unique safe identifiers")
		}
		keys[file.ItemKey] = true
		declarations[file.ItemKey] = file
		if strings.TrimSpace(file.Role) == "" || len(file.Role) > 64 {
			return 0, 0, invalid("invalid_role", "file role is required")
		}
		if !validFilename(file.OriginalName) {
			return 0, 0, invalid("invalid_filename", "originalName must be a plain filename")
		}
		if _, _, err := mime.ParseMediaType(file.MimeType); err != nil {
			return 0, 0, invalid("invalid_mime_type", "mimeType is invalid")
		}
		if file.SizeBytes <= 0 || file.SizeBytes > s.config.MaxFileBytes {
			return 0, 0, invalid("invalid_file_size", "file size exceeds the configured limit")
		}
		if err := validateChecksum(file.ExpectedChecksum); err != nil {
			return 0, 0, err
		}
		if (file.SegmentStartMs == nil) != (file.SegmentEndMs == nil) || (file.SegmentStartMs != nil && (*file.SegmentStartMs < 0 || *file.SegmentEndMs <= *file.SegmentStartMs)) {
			return 0, 0, invalid("invalid_segment", "segment start and end must form an increasing non-negative range")
		}
		if file.GroupKey != "" && !validItemKey(file.GroupKey) {
			return 0, 0, invalid("invalid_group_key", "groupKey must be a safe stable identifier")
		}
		if file.SequenceNo != nil {
			if *file.SequenceNo < 0 {
				return 0, 0, invalid("invalid_sequence", "sequenceNo must be non-negative")
			}
			sequenceKey := file.GroupKey + "\x00" + file.Role + "\x00" + strconv.Itoa(*file.SequenceNo)
			if sequences[sequenceKey] {
				return 0, 0, invalid("duplicate_sequence", "sequenceNo must be unique within a group and role")
			}
			sequences[sequenceKey] = true
		}
		if total > s.config.MaxBatchBytes-file.SizeBytes {
			return 0, 0, invalid("batch_too_large", "batch total size exceeds the configured limit")
		}
		total += file.SizeBytes
	}
	for _, file := range request.Files {
		if file.RelatedItemKey != "" && (!keys[file.RelatedItemKey] || file.RelatedItemKey == file.ItemKey) {
			return 0, 0, invalid("invalid_related_item", "relatedItemKey must reference a different file in the same batch")
		}
		if file.RelatedItemKey != "" {
			related := declarations[file.RelatedItemKey]
			if file.GroupKey == "" || related.GroupKey == "" || file.GroupKey != related.GroupKey {
				return 0, 0, invalid("invalid_related_group", "related files must share the same non-empty groupKey")
			}
		}
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	var visit func(string) bool
	visit = func(key string) bool {
		if visiting[key] {
			return false
		}
		if visited[key] {
			return true
		}
		visiting[key] = true
		if related := declarations[key].RelatedItemKey; related != "" && !visit(related) {
			return false
		}
		delete(visiting, key)
		visited[key] = true
		return true
	}
	orderedKeys := make([]string, 0, len(declarations))
	for k := range declarations {
		orderedKeys = append(orderedKeys, k)
	}
	sort.Strings(orderedKeys)
	for _, key := range orderedKeys {
		if !visit(key) {
			return 0, 0, invalid("cyclic_file_relation", "relatedItemKey relationships must not form a cycle")
		}
	}
	return chunkSize, total, nil
}

func newID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic(err)
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16])
}

func hexDigest(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func invalid(code, message string) error {
	return &Fault{Status: http.StatusBadRequest, Code: code, Message: message}
}

func notFound(code, message string) error {
	return &Fault{Status: http.StatusNotFound, Code: code, Message: message}
}

func validSHA256(value string) bool {
	return validHexDigest(value, sha256.Size*2)
}

func normalizeBatchRequest(request *CreateBatchRequest) {
	for index := range request.Files {
		checksum := &request.Files[index].ExpectedChecksum
		checksum.Algorithm = strings.ToLower(strings.TrimSpace(checksum.Algorithm))
		checksum.Value = strings.ToLower(strings.TrimSpace(checksum.Value))
	}
}

func validateChecksum(checksum Checksum) error {
	switch checksum.Algorithm {
	case ChecksumMD5:
		if !validHexDigest(checksum.Value, md5.Size*2) {
			return invalid("invalid_expected_checksum", "MD5 checksum must be a 32-character hexadecimal digest")
		}
	case ChecksumSHA256:
		if !validSHA256(checksum.Value) {
			return invalid("invalid_expected_checksum", "SHA-256 checksum must be a 64-character hexadecimal digest")
		}
	default:
		return invalid("unsupported_checksum_algorithm", "expectedChecksum.algorithm must be md5 or sha256")
	}
	return nil
}

func validHexDigest(value string, length int) bool {
	_, err := hex.DecodeString(value)
	return len(value) == length && strings.ToLower(value) == value && err == nil
}

func validNamespace(value string) bool {
	if len(value) == 0 || len(value) > 64 || value[0] < 'a' || value[0] > 'z' {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
			return false
		}
	}
	return true
}

func validItemKey(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && !strings.ContainsRune("._:-", r) {
			return false
		}
	}
	return true
}

func validIdempotencyKey(value string) bool { return validItemKey(value) }

func validRetentionID(value string) bool {
	if len(value) == 0 || len(value) > 128 || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '-' && r != '_' && r != ':' && r != '.' {
			return false
		}
	}
	return true
}

func validFilename(value string) bool {
	if value == "" || len(value) > 255 || filepath.Base(value) != value || value == "." || value == ".." {
		return false
	}
	return !hasControlChars(value)
}

func hasControlChars(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

package files

import (
	"context"
	"maps"
	"slices"
	"time"
)

// CapacityUsage aggregates currently reserved storage across unfinished and
// completed files so batch admission can enforce quotas and disk watermarks.
type CapacityUsage struct {
	ManagedBytes          int64
	RemainingRegularBytes int64
	RemainingPackedBytes  int64
}

// DeletedFileTarget identifies physical storage locations to remove after a
// file or batch has been marked deleted in metadata.
type DeletedFileTarget struct {
	FileID   string
	UploadID string
	IsPacked bool
}

// ExpiredUploadTarget identifies an upload whose staging directory should be
// removed after expiration.
type ExpiredUploadTarget struct {
	UploadID string
	IsPacked bool
}

// SweepResult describes physical cleanup work produced by SweepExpired.
type SweepResult struct {
	ExpiredUploads         []ExpiredUploadTarget
	PendingPhysicalDeletes []DeletedFileTarget
	RemovedGrants          int64
	RemovedRetentions      int64
	RemovedIdempotency     int64
	PurgedTombstones       int64
}

// CreateBatchInput carries validated batch data to MetadataStore.CreateBatch.
type CreateBatchInput struct {
	Actor          Principal
	IdempotencyID  string
	RequestHash    string
	Batch          Batch
	Files          []File
	Uploads        []Upload
	Now            time.Time
	CapabilityTTL  time.Duration
	IdempotencyTTL time.Duration
	CapacityCheck  func(CapacityUsage) error
	BuildUploadURL func(uploadID string) string
}

// MetadataStore abstracts file catalog persistence across PostgreSQL
// (production multi-instance) and local disk/memory fallback (dev/tests).
type MetadataStore interface {
	Layout() *StorageLayout
	Backend() string
	Ping(ctx context.Context) error
	Close() error

	CreateBatch(ctx context.Context, input CreateBatchInput) (BatchResponse, bool, error)
	GetBatch(ctx context.Context, batchID string) (BatchView, error)
	GetUpload(ctx context.Context, uploadID string) (Upload, error)
	RenewUploadCredential(ctx context.Context, actor Principal, uploadID string, now time.Time, capTTL time.Duration, buildURL func(string) string) (Capability, error)
	CreateContentGrant(ctx context.Context, actor Principal, fileID, kind string, now time.Time, capTTL time.Duration) (File, string, time.Time, error)

	RetainFile(ctx context.Context, actor Principal, fileID, retentionID, holderLabel string, permanent bool, ttl time.Duration, now time.Time) (Retention, error)
	ReleaseFile(ctx context.Context, actor Principal, fileID, retentionID string, now time.Time) error

	ValidateChunkUpload(ctx context.Context, tokenHash, uploadID string, index int, now time.Time) (Upload, File, *ChunkReceipt, error)
	RecordChunkReceipt(ctx context.Context, uploadID string, receipt ChunkReceipt, idleExpiresAt time.Time, now time.Time) (ChunkReceipt, bool, error)
	FinalizeUpload(ctx context.Context, tokenHash, uploadID string, now time.Time) (Upload, bool, error)

	ListVerifyingUploads(ctx context.Context) ([]string, error)
	GetUploadForVerification(ctx context.Context, uploadID string) (Upload, File, bool, error)
	CompleteVerification(ctx context.Context, uploadID, fileID, actualSHA256 string, now time.Time) error
	FailVerification(ctx context.Context, uploadID, failure string, now time.Time) (Upload, File, bool, error)

	CompleteBatch(ctx context.Context, batchID string, now time.Time) error
	GetFile(ctx context.Context, fileID string) (File, error)
	ListFiles(ctx context.Context, filters FileFilters) (ListFilesResponse, error)
	ListBatchFiles(ctx context.Context, filters FileFilters) (ListBatchFilesResponse, error)

	MarkFileDeleted(ctx context.Context, actor Principal, fileID, reason string, condition DeleteFileCondition, now time.Time) (DeletedFileTarget, bool, error)
	MarkBatchDeleted(ctx context.Context, actor Principal, batchID, reason string, now time.Time) ([]DeletedFileTarget, error)
	MarkFilePhysicalDeleted(ctx context.Context, fileID string, now time.Time) error

	ValidateContentGrant(ctx context.Context, tokenHash, kind, fileID string, now time.Time) (File, error)
	SweepExpired(ctx context.Context, now time.Time, unboundDraftTTL, deletedTombstoneTTL time.Duration) (SweepResult, error)
}

// Typed fast deep-copy helpers (avoids slow JSON marshal/unmarshal cloning).

func copyPointer[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneBatch(b Batch) Batch {
	b.FileIDs = slices.Clone(b.FileIDs)
	b.OriginalSource.CollectedAt = copyPointer(b.OriginalSource.CollectedAt)
	b.CompletedAt = copyPointer(b.CompletedAt)
	b.Deleted = copyPointer(b.Deleted)
	return b
}

func cloneFile(f File) File {
	f.SequenceNo = copyPointer(f.SequenceNo)
	f.SegmentStartMs = copyPointer(f.SegmentStartMs)
	f.SegmentEndMs = copyPointer(f.SegmentEndMs)
	f.TransferComplete = copyPointer(f.TransferComplete)
	f.Deleted = copyPointer(f.Deleted)
	return f
}

func cloneUpload(u Upload) Upload {
	if u.Chunks == nil {
		u.Chunks = map[string]ChunkReceipt{}
	} else {
		u.Chunks = maps.Clone(u.Chunks)
	}
	return u
}

func cloneRetention(r Retention) Retention {
	r.ExpiresAt = copyPointer(r.ExpiresAt)
	return r
}

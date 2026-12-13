package files

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/antu58/paico/platform/file-platform/migrations"
)

const pgBatchAdmissionAdvisoryLock int64 = 734928105422

// PGStore is the production PostgreSQL-backed MetadataStore supporting
// multi-instance deployments with row-level locking and indexed SQL queries.
type PGStore struct {
	pool   *pgxpool.Pool
	layout *StorageLayout
}

// MigrateUp applies the idempotent PostgreSQL baseline schema migration using
// an advisory transaction lock embedded in 001_init.up.sql.
func MigrateUp(ctx context.Context, dsn string) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres for migration: %w", err)
	}
	defer pool.Close()
	return migratePoolUp(ctx, pool)
}

// MigrateDown drops all file-platform metadata tables. Intended for testing and
// explicit schema teardown only.
func MigrateDown(ctx context.Context, dsn string) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres for rollback: %w", err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, migrations.LocalCatalogDownSQL); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, migrations.InitDownSQL); err != nil {
		return fmt.Errorf("apply down migration: %w", err)
	}
	return nil
}

func migratePoolUp(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, migrations.InitUpSQL); err != nil {
		return fmt.Errorf("apply up migration: %w", err)
	}
	_, err := pool.Exec(ctx, migrations.LocalCatalogUpSQL)
	return err
}

// OpenPGStore initializes the filesystem storage layout, connects to
// PostgreSQL, optionally runs idempotent migrations, and returns a PGStore.
func OpenPGStore(ctx context.Context, root, dsn string, autoMigrate bool) (*PGStore, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("FILE_DATABASE_URL is required for postgres store")
	}
	layout, err := NewStorageLayout(root)
	if err != nil {
		return nil, err
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse FILE_DATABASE_URL: %w", err)
	}
	if cfg.MaxConns == 0 || cfg.MaxConns < 16 {
		cfg.MaxConns = 32
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect postgres: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	if autoMigrate {
		migCtx, migCancel := context.WithTimeout(ctx, 30*time.Second)
		defer migCancel()
		if err := migratePoolUp(migCtx, pool); err != nil {
			pool.Close()
			return nil, err
		}
	}
	if err := verifyCatalogVolume(ctx, root, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &PGStore{pool: pool, layout: layout}, nil
}

func (p *PGStore) Layout() *StorageLayout { return p.layout }
func (p *PGStore) Backend() string        { return "postgres" }

func (p *PGStore) Ping(ctx context.Context) error {
	pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return p.pool.Ping(pingCtx)
}

func (p *PGStore) Close() error {
	p.pool.Close()
	return nil
}

func (p *PGStore) CreateBatch(ctx context.Context, input CreateBatchInput) (BatchResponse, bool, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return BatchResponse{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize batch admission across replicas for idempotency & capacity reservation.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", pgBatchAdmissionAdvisoryLock); err != nil {
		return BatchResponse{}, false, err
	}

	var existingHash, existingBatchID string
	var existingExpires time.Time
	err = tx.QueryRow(ctx,
		`SELECT request_hash, batch_id, expires_at FROM idempotency WHERE id = $1`,
		input.IdempotencyID,
	).Scan(&existingHash, &existingBatchID, &existingExpires)
	if err == nil {
		if input.Now.Before(existingExpires) {
			if existingHash != input.RequestHash {
				return BatchResponse{}, false, &Fault{
					Status:  http.StatusConflict,
					Code:    "idempotency_conflict",
					Message: "Idempotency-Key was already used with different batch content",
				}
			}
			resp, err := p.buildBatchResponseTx(ctx, tx, existingBatchID, input.Actor, input.Now, input.CapabilityTTL, input.BuildUploadURL)
			if err != nil {
				return BatchResponse{}, false, err
			}
			if err := tx.Commit(ctx); err != nil {
				return BatchResponse{}, false, err
			}
			return resp, false, nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM idempotency WHERE id = $1`, input.IdempotencyID); err != nil {
			return BatchResponse{}, false, err
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return BatchResponse{}, false, err
	}

	var usage CapacityUsage
	if err := tx.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(size_bytes), 0)::BIGINT,
			COALESCE(SUM(CASE WHEN status <> 'COMPLETED' AND NOT is_packed THEN GREATEST(size_bytes - received_bytes, 0) + size_bytes ELSE 0 END), 0)::BIGINT,
			COALESCE(SUM(CASE WHEN status <> 'COMPLETED' AND is_packed THEN GREATEST(size_bytes - received_bytes, 0) ELSE 0 END), 0)::BIGINT
		FROM files
		WHERE status NOT IN ('FAILED', 'DELETED')
	`).Scan(&usage.ManagedBytes, &usage.RemainingRegularBytes, &usage.RemainingPackedBytes); err != nil {
		return BatchResponse{}, false, err
	}
	if err := input.CapacityCheck(usage); err != nil {
		return BatchResponse{}, false, err
	}

	b := input.Batch
	if _, err := tx.Exec(ctx, `
		INSERT INTO batches (
			id, namespace, status, producer_type, producer_id, producer_issuer,
			upload_channel, source_device_type, source_device_id, source_reference,
			source_collected_at, total_bytes, created_at, updated_at, completed_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
	`,
		b.ID, b.Namespace, b.Status, b.Producer.Type, b.Producer.ID, b.Producer.Issuer,
		b.UploadChannel, b.OriginalSource.DeviceType, b.OriginalSource.DeviceID, b.OriginalSource.Reference,
		b.OriginalSource.CollectedAt, b.TotalBytes, b.CreatedAt, b.UpdatedAt, b.CompletedAt,
	); err != nil {
		return BatchResponse{}, false, err
	}

	for i := range input.Files {
		f := input.Files[i]
		u := input.Uploads[i]
		if _, err := tx.Exec(ctx, `
			INSERT INTO files (
				id, batch_id, batch_order, upload_id, item_key, role, group_key, related_item_key,
				sequence_no, segment_start_ms, segment_end_ms, original_name, mime_type, size_bytes,
				expected_checksum_algo, expected_checksum_value, sha256, status, received_bytes,
				is_packed, created_at, updated_at, transfer_completed_at, failure
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)
		`,
			f.ID, f.BatchID, i, f.UploadID, f.ItemKey, f.Role, f.GroupKey, f.RelatedItemKey,
			f.SequenceNo, f.SegmentStartMs, f.SegmentEndMs, f.OriginalName, f.MimeType, f.SizeBytes,
			f.ExpectedChecksum.Algorithm, f.ExpectedChecksum.Value, f.SHA256, f.Status, f.ReceivedBytes,
			f.IsPacked, f.CreatedAt, f.UpdatedAt, f.TransferComplete, f.Failure,
		); err != nil {
			return BatchResponse{}, false, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO uploads (
				id, file_id, status, is_packed, chunk_size_bytes, chunk_count,
				created_at, updated_at, idle_expires_at, absolute_expires_at, failure
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		`,
			u.ID, u.FileID, u.Status, u.IsPacked, u.ChunkSizeBytes, u.ChunkCount,
			u.CreatedAt, u.UpdatedAt, u.IdleExpiresAt, u.AbsoluteExpiresAt, u.Failure,
		); err != nil {
			return BatchResponse{}, false, err
		}
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO idempotency (id, request_hash, batch_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5)
	`, input.IdempotencyID, input.RequestHash, b.ID, input.Now, input.Now.Add(input.IdempotencyTTL)); err != nil {
		return BatchResponse{}, false, err
	}

	resp, err := p.buildBatchResponseTx(ctx, tx, b.ID, input.Actor, input.Now, input.CapabilityTTL, input.BuildUploadURL)
	if err != nil {
		return BatchResponse{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return BatchResponse{}, false, err
	}
	return resp, true, nil
}

func (p *PGStore) buildBatchResponseTx(ctx context.Context, tx pgx.Tx, batchID string, actor Principal, now time.Time, capTTL time.Duration, buildURL func(string) string) (BatchResponse, error) {
	batch, err := queryBatchTx(ctx, tx, batchID)
	if err != nil {
		return BatchResponse{}, err
	}
	files, err := queryBatchFilesTx(ctx, tx, batchID, false)
	if err != nil {
		return BatchResponse{}, err
	}
	batch.FileIDs = make([]string, 0, len(files))
	resp := BatchResponse{Batch: batch}
	for _, f := range files {
		batch.FileIDs = append(batch.FileIDs, f.ID)
		u, err := queryUploadWithChunksTx(ctx, tx, f.UploadID)
		if err != nil {
			return BatchResponse{}, err
		}
		item := FileWithUpload{File: f, Upload: u}
		if u.Status == UploadOpen {
			token, grant, err := mintUploadGrant(&u, actor, now, capTTL)
			if err != nil {
				return BatchResponse{}, err
			}
			if err := insertGrantTx(ctx, tx, grant); err != nil {
				return BatchResponse{}, err
			}
			item.Credential = Capability{Token: token, URL: buildURL(u.ID), ExpiresAt: grant.ExpiresAt}
		}
		resp.Files = append(resp.Files, item)
	}
	resp.Batch.FileIDs = batch.FileIDs
	return resp, nil
}

func (p *PGStore) GetBatch(ctx context.Context, batchID string) (BatchView, error) {
	batch, err := queryBatch(ctx, p.pool, batchID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && batch.Status == BatchDeleted) {
		return BatchView{}, notFound("batch_not_found", "batch does not exist")
	}
	if err != nil {
		return BatchView{}, err
	}
	files, err := queryBatchFiles(ctx, p.pool, batchID, false)
	if err != nil {
		return BatchView{}, err
	}
	batch.FileIDs = make([]string, 0, len(files))
	for _, f := range files {
		batch.FileIDs = append(batch.FileIDs, f.ID)
	}
	return BatchView{Batch: batch, Files: files}, nil
}

func (p *PGStore) GetUpload(ctx context.Context, uploadID string) (Upload, error) {
	u, err := queryUploadWithChunks(ctx, p.pool, uploadID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, notFound("upload_not_found", "upload session does not exist")
	}
	return u, err
}

func (p *PGStore) RenewUploadCredential(ctx context.Context, actor Principal, uploadID string, now time.Time, capTTL time.Duration, buildURL func(string) string) (Capability, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Capability{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var u Upload
	var producer Principal
	err = tx.QueryRow(ctx, `
		SELECT u.id, u.file_id, u.status, u.is_packed, u.chunk_size_bytes, u.chunk_count,
		       u.created_at, u.updated_at, u.idle_expires_at, u.absolute_expires_at, u.failure,
		       b.producer_type, b.producer_id, b.producer_issuer
		FROM uploads u
		JOIN files f ON f.id = u.file_id
		JOIN batches b ON b.id = f.batch_id
		WHERE u.id = $1
	`, uploadID).Scan(
		&u.ID, &u.FileID, &u.Status, &u.IsPacked, &u.ChunkSizeBytes, &u.ChunkCount,
		&u.CreatedAt, &u.UpdatedAt, &u.IdleExpiresAt, &u.AbsoluteExpiresAt, &u.Failure,
		&producer.Type, &producer.ID, &producer.Issuer,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Capability{}, notFound("upload_not_found", "upload session does not exist")
	}
	if err != nil {
		return Capability{}, err
	}
	if producer != actor {
		return Capability{}, &Fault{Status: http.StatusForbidden, Code: "producer_mismatch", Message: "only the batch producer can renew this upload credential"}
	}
	if u.Status != UploadOpen {
		return Capability{}, &Fault{Status: http.StatusConflict, Code: "upload_not_open", Message: "upload session is not open"}
	}
	if !now.Before(u.AbsoluteExpiresAt) || !now.Before(u.IdleExpiresAt) {
		return Capability{}, &Fault{Status: http.StatusGone, Code: "upload_expired", Message: "upload session has expired"}
	}
	token, grant, err := mintUploadGrant(&u, actor, now, capTTL)
	if err != nil {
		return Capability{}, err
	}
	if err := insertGrantTx(ctx, tx, grant); err != nil {
		return Capability{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Capability{}, err
	}
	return Capability{Token: token, URL: buildURL(uploadID), ExpiresAt: grant.ExpiresAt}, nil
}

func (p *PGStore) CreateContentGrant(ctx context.Context, actor Principal, fileID, kind string, now time.Time, capTTL time.Duration) (File, string, time.Time, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return File{}, "", time.Time{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	file, err := queryFileTx(ctx, tx, fileID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && file.Status == FileDeleted) {
		return File{}, "", time.Time{}, notFound("file_not_found", "file does not exist")
	}
	if err != nil {
		return File{}, "", time.Time{}, err
	}
	if file.Status != FileCompleted {
		return File{}, "", time.Time{}, &Fault{Status: http.StatusConflict, Code: "file_not_ready", Message: "file content is not ready"}
	}
	token, grant, err := mintGrant(kind, fileID, actor, now, capTTL)
	if err != nil {
		return File{}, "", time.Time{}, err
	}
	if err := insertGrantTx(ctx, tx, grant); err != nil {
		return File{}, "", time.Time{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return File{}, "", time.Time{}, err
	}
	return file, token, grant.ExpiresAt, nil
}

func (p *PGStore) RetainFile(ctx context.Context, actor Principal, fileID, retentionID, holderLabel string, permanent bool, ttl time.Duration, now time.Time) (Retention, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Retention{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the file row to serialize with concurrent DeleteFile/DeleteBatch.
	var fileStatus string
	err = tx.QueryRow(ctx, `SELECT status FROM files WHERE id = $1 FOR UPDATE`, fileID).Scan(&fileStatus)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && fileStatus == FileDeleted) {
		return Retention{}, notFound("file_not_found", "file does not exist")
	}
	if err != nil {
		return Retention{}, err
	}
	if fileStatus != FileCompleted {
		return Retention{}, &Fault{Status: http.StatusConflict, Code: "file_not_ready", Message: "file content is not ready"}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM retentions WHERE id = $1 AND permanent = FALSE AND expires_at <= $2`, retentionID, now); err != nil {
		return Retention{}, err
	}

	var expiresAt *time.Time
	if !permanent {
		exp := now.Add(ttl)
		expiresAt = &exp
	}

	var existing Retention
	var existingExpires sql.NullTime
	err = tx.QueryRow(ctx, `
		SELECT id, file_id, holder_type, holder_id, holder_issuer, holder_label, permanent, expires_at, created_at, updated_at
		FROM retentions WHERE id = $1 FOR UPDATE
	`, retentionID).Scan(
		&existing.ID, &existing.FileID, &existing.Holder.Type, &existing.Holder.ID, &existing.Holder.Issuer,
		&existing.HolderLabel, &existing.Permanent, &existingExpires, &existing.CreatedAt, &existing.UpdatedAt,
	)
	if err == nil {
		if existing.FileID != fileID || existing.Holder != actor {
			return Retention{}, &Fault{Status: http.StatusConflict, Code: "retention_conflict", Message: "retention id is already bound to another holder or file"}
		}
		nextLabel := existing.HolderLabel
		if holderLabel != "" {
			nextLabel = holderLabel
		}
		if _, err := tx.Exec(ctx, `
			UPDATE retentions
			SET permanent = $2, expires_at = $3, holder_label = $4, updated_at = $5
			WHERE id = $1
		`, retentionID, permanent, expiresAt, nextLabel, now); err != nil {
			return Retention{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return Retention{}, err
		}
		existing.Permanent = permanent
		existing.ExpiresAt = expiresAt
		existing.HolderLabel = nextLabel
		existing.UpdatedAt = now
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Retention{}, err
	}

	created := Retention{
		ID:          retentionID,
		FileID:      fileID,
		Holder:      actor,
		HolderLabel: holderLabel,
		Permanent:   permanent,
		ExpiresAt:   expiresAt,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO retentions (
			id, file_id, holder_type, holder_id, holder_issuer, holder_label,
			permanent, expires_at, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`,
		created.ID, created.FileID, created.Holder.Type, created.Holder.ID, created.Holder.Issuer,
		created.HolderLabel, created.Permanent, created.ExpiresAt, created.CreatedAt, created.UpdatedAt,
	); err != nil {
		return Retention{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Retention{}, err
	}
	return created, nil
}

func (p *PGStore) ReleaseFile(ctx context.Context, actor Principal, fileID, retentionID string, now time.Time) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM retentions WHERE id = $1 AND permanent = FALSE AND expires_at <= $2`, retentionID, now); err != nil {
		return err
	}
	var storedFileID string
	var holder Principal
	err = tx.QueryRow(ctx, `
		SELECT file_id, holder_type, holder_id, holder_issuer
		FROM retentions WHERE id = $1 FOR UPDATE
	`, retentionID).Scan(&storedFileID, &holder.Type, &holder.ID, &holder.Issuer)
	if errors.Is(err, pgx.ErrNoRows) {
		return tx.Commit(ctx)
	}
	if err != nil {
		return err
	}
	if storedFileID != fileID || holder != actor {
		return &Fault{Status: http.StatusConflict, Code: "retention_conflict", Message: "retention does not belong to this holder and file"}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM retentions WHERE id = $1`, retentionID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *PGStore) ValidateChunkUpload(ctx context.Context, tokenHash, uploadID string, index int, now time.Time) (Upload, File, *ChunkReceipt, error) {
	if err := validateGrantQuery(ctx, p.pool, tokenHash, "upload", uploadID, now); err != nil {
		return Upload{}, File{}, nil, err
	}
	u, err := queryUploadMeta(ctx, p.pool, uploadID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, File{}, nil, notFound("upload_not_found", "upload session does not exist")
	}
	if err != nil {
		return Upload{}, File{}, nil, err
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
	f, err := queryFile(ctx, p.pool, u.FileID)
	if err != nil {
		return Upload{}, File{}, nil, err
	}
	var receipt ChunkReceipt
	err = p.pool.QueryRow(ctx, `
		SELECT chunk_index, size_bytes, sha256, received_at
		FROM packed_parts
		WHERE upload_id = $1 AND chunk_index = $2
	`, uploadID, index).Scan(&receipt.Index, &receipt.SizeBytes, &receipt.SHA256, &receipt.ReceivedAt)
	if err == nil {
		return u, f, &receipt, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, File{}, nil, err
	}
	return u, f, nil, nil
}

func (p *PGStore) RecordChunkReceipt(ctx context.Context, uploadID string, receipt ChunkReceipt, idleExpiresAt time.Time, now time.Time) (ChunkReceipt, bool, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return ChunkReceipt{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status, fileID, batchID string
	var idleExp, absExp time.Time
	err = tx.QueryRow(ctx, `
		SELECT u.status, u.file_id, f.batch_id, u.idle_expires_at, u.absolute_expires_at
		FROM uploads u
		JOIN files f ON f.id = u.file_id
		WHERE u.id = $1
		FOR UPDATE OF u
	`, uploadID).Scan(&status, &fileID, &batchID, &idleExp, &absExp)
	if errors.Is(err, pgx.ErrNoRows) {
		return ChunkReceipt{}, false, notFound("upload_not_found", "upload session does not exist")
	}
	if err != nil {
		return ChunkReceipt{}, false, err
	}
	if status != UploadOpen {
		return ChunkReceipt{}, false, &Fault{Status: http.StatusConflict, Code: "upload_not_open", Message: "upload session is not open"}
	}
	if !now.Before(absExp) || !now.Before(idleExp) {
		return ChunkReceipt{}, false, &Fault{Status: http.StatusGone, Code: "upload_expired", Message: "upload session has expired"}
	}

	var existing ChunkReceipt
	err = tx.QueryRow(ctx, `
		SELECT chunk_index, size_bytes, sha256, received_at
		FROM packed_parts
		WHERE upload_id = $1 AND chunk_index = $2
	`, uploadID, receipt.Index).Scan(&existing.Index, &existing.SizeBytes, &existing.SHA256, &existing.ReceivedAt)
	if err == nil {
		if existing.SHA256 != receipt.SHA256 {
			return ChunkReceipt{}, false, &Fault{Status: http.StatusConflict, Code: "chunk_conflict", Message: "chunk was concurrently replaced"}
		}
		if err := tx.Commit(ctx); err != nil {
			return ChunkReceipt{}, false, err
		}
		return existing, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ChunkReceipt{}, false, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO packed_parts (upload_id, chunk_index, size_bytes, sha256, received_at)
		VALUES ($1, $2, $3, $4, $5)
	`, uploadID, receipt.Index, receipt.SizeBytes, receipt.SHA256, receipt.ReceivedAt); err != nil {
		return ChunkReceipt{}, false, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE uploads SET updated_at = $2, idle_expires_at = $3 WHERE id = $1
	`, uploadID, now, idleExpiresAt); err != nil {
		return ChunkReceipt{}, false, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE files SET status = $2, updated_at = $3, received_bytes = received_bytes + $4 WHERE id = $1
	`, fileID, FileUploading, now, receipt.SizeBytes); err != nil {
		return ChunkReceipt{}, false, err
	}
	if err := refreshBatchTx(ctx, tx, batchID, now); err != nil {
		return ChunkReceipt{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ChunkReceipt{}, false, err
	}
	return receipt, true, nil
}

func (p *PGStore) FinalizeUpload(ctx context.Context, tokenHash, uploadID string, now time.Time) (Upload, bool, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Upload{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := validateGrantQuery(ctx, tx, tokenHash, "upload", uploadID, now); err != nil {
		return Upload{}, false, err
	}
	var u Upload
	var batchID string
	err = tx.QueryRow(ctx, `
		SELECT u.id, u.file_id, u.status, u.is_packed, u.chunk_size_bytes, u.chunk_count,
		       u.created_at, u.updated_at, u.idle_expires_at, u.absolute_expires_at, u.failure,
		       f.batch_id
		FROM uploads u
		JOIN files f ON f.id = u.file_id
		WHERE u.id = $1
		FOR UPDATE OF u
	`, uploadID).Scan(
		&u.ID, &u.FileID, &u.Status, &u.IsPacked, &u.ChunkSizeBytes, &u.ChunkCount,
		&u.CreatedAt, &u.UpdatedAt, &u.IdleExpiresAt, &u.AbsoluteExpiresAt, &u.Failure,
		&batchID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, false, notFound("upload_not_found", "upload session does not exist")
	}
	if err != nil {
		return Upload{}, false, err
	}
	if u.Status == UploadCompleted || u.Status == UploadVerifying {
		u.Chunks, err = queryUploadChunksTx(ctx, tx, u.ID)
		if err != nil {
			return Upload{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return Upload{}, false, err
		}
		return u, false, nil
	}
	if u.Status != UploadOpen {
		return Upload{}, false, &Fault{Status: http.StatusConflict, Code: "upload_not_open", Message: "upload session cannot be completed"}
	}
	if !now.Before(u.IdleExpiresAt) || !now.Before(u.AbsoluteExpiresAt) {
		return Upload{}, false, &Fault{Status: http.StatusGone, Code: "upload_expired", Message: "upload session has expired"}
	}
	var receivedCount int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM packed_parts WHERE upload_id = $1`, uploadID).Scan(&receivedCount); err != nil {
		return Upload{}, false, err
	}
	if receivedCount != u.ChunkCount {
		return Upload{}, false, &Fault{Status: http.StatusConflict, Code: "chunks_incomplete", Message: "not all chunks have been received"}
	}

	u.Status, u.UpdatedAt = UploadVerifying, now
	if _, err := tx.Exec(ctx, `UPDATE uploads SET status = $2, updated_at = $3 WHERE id = $1`, uploadID, UploadVerifying, now); err != nil {
		return Upload{}, false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE files SET status = $2, updated_at = $3 WHERE id = $1`, u.FileID, FileVerifying, now); err != nil {
		return Upload{}, false, err
	}
	if err := refreshBatchTx(ctx, tx, batchID, now); err != nil {
		return Upload{}, false, err
	}
	u.Chunks, err = queryUploadChunksTx(ctx, tx, u.ID)
	if err != nil {
		return Upload{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Upload{}, false, err
	}
	return u, true, nil
}

func (p *PGStore) ListVerifyingUploads(ctx context.Context) ([]string, error) {
	rows, err := p.pool.Query(ctx, `SELECT id FROM uploads WHERE status = $1 ORDER BY updated_at ASC`, UploadVerifying)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (p *PGStore) GetUploadForVerification(ctx context.Context, uploadID string) (Upload, File, bool, error) {
	u, err := queryUploadMeta(ctx, p.pool, uploadID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, File{}, false, nil
	}
	if err != nil {
		return Upload{}, File{}, false, err
	}
	if u.Status != UploadVerifying {
		return Upload{}, File{}, false, nil
	}
	f, err := queryFile(ctx, p.pool, u.FileID)
	if err != nil {
		return Upload{}, File{}, false, err
	}
	return u, f, true, nil
}

func (p *PGStore) CompleteVerification(ctx context.Context, uploadID, fileID, actualSHA256 string, now time.Time) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status, batchID string
	err = tx.QueryRow(ctx, `
		SELECT u.status, f.batch_id
		FROM uploads u
		JOIN files f ON f.id = u.file_id
		WHERE u.id = $1 AND f.id = $2
		FOR UPDATE OF u
	`, uploadID, fileID).Scan(&status, &batchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if status != UploadVerifying {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE uploads SET status = $2, updated_at = $3 WHERE id = $1`, uploadID, UploadCompleted, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE files
		SET status = $2, updated_at = $3, transfer_completed_at = $3, sha256 = $4
		WHERE id = $1
	`, fileID, FileCompleted, now, actualSHA256); err != nil {
		return err
	}
	if err := refreshBatchTx(ctx, tx, batchID, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *PGStore) FailVerification(ctx context.Context, uploadID, failure string, now time.Time) (Upload, File, bool, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Upload{}, File{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	u, err := queryUploadMeta(ctx, tx, uploadID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, File{}, false, nil
	}
	if err != nil {
		return Upload{}, File{}, false, err
	}
	f, err := queryFileTx(ctx, tx, u.FileID)
	if err != nil {
		return Upload{}, File{}, false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE uploads SET status = $2, updated_at = $3, failure = $4 WHERE id = $1`, uploadID, UploadFailed, now, failure); err != nil {
		return Upload{}, File{}, false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE files SET status = $2, updated_at = $3, failure = $4 WHERE id = $1`, f.ID, FileFailed, now, failure); err != nil {
		return Upload{}, File{}, false, err
	}
	if err := refreshBatchTx(ctx, tx, f.BatchID, now); err != nil {
		return Upload{}, File{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Upload{}, File{}, false, err
	}
	u.Status, u.UpdatedAt, u.Failure = UploadFailed, now, failure
	f.Status, f.UpdatedAt, f.Failure = FileFailed, now, failure
	return u, f, true, nil
}

func (p *PGStore) CompleteBatch(ctx context.Context, batchID string, now time.Time) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM batches WHERE id = $1 FOR UPDATE`, batchID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && status == BatchDeleted) {
		return notFound("batch_not_found", "batch does not exist")
	}
	if err != nil {
		return err
	}
	if status == BatchCompleted {
		return tx.Commit(ctx)
	}
	if status != BatchReady {
		return &Fault{Status: http.StatusConflict, Code: "batch_not_ready", Message: "all files must pass verification before the batch can complete"}
	}
	if _, err := tx.Exec(ctx, `UPDATE batches SET status = $2, updated_at = $3, completed_at = $3 WHERE id = $1`, batchID, BatchCompleted, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *PGStore) GetFile(ctx context.Context, fileID string) (File, error) {
	file, err := queryFile(ctx, p.pool, fileID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && file.Status == FileDeleted) {
		return File{}, notFound("file_not_found", "file does not exist")
	}
	return file, err
}

func (p *PGStore) ListFiles(ctx context.Context, filters FileFilters) (ListFilesResponse, error) {
	limit := filters.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	var args []any
	where := []string{"f.status <> 'DELETED'", "b.status <> 'DELETED'"}
	addArg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if filters.Namespace != "" {
		where = append(where, "b.namespace = "+addArg(filters.Namespace))
	}
	if filters.Status != "" {
		where = append(where, "f.status = "+addArg(filters.Status))
	}
	if filters.ProducerID != "" {
		where = append(where, "b.producer_id = "+addArg(filters.ProducerID))
	}
	if filters.DeviceID != "" {
		where = append(where, "b.source_device_id = "+addArg(filters.DeviceID))
	}
	if filters.BatchID != "" {
		where = append(where, "f.batch_id = "+addArg(filters.BatchID))
	}
	if filters.CreatedFrom != nil {
		where = append(where, "f.created_at >= "+addArg(*filters.CreatedFrom))
	}
	if filters.CreatedTo != nil {
		where = append(where, "f.created_at <= "+addArg(*filters.CreatedTo))
	}
	if filters.Cursor != "" {
		var cursorCreated time.Time
		err := p.pool.QueryRow(ctx, `SELECT created_at FROM files WHERE id = $1`, filters.Cursor).Scan(&cursorCreated)
		if err == nil {
			p1 := addArg(cursorCreated)
			p2 := addArg(filters.Cursor)
			where = append(where, fmt.Sprintf("(f.created_at, f.id) < (%s, %s)", p1, p2))
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return ListFilesResponse{}, err
		}
	}

	limitArg := addArg(limit + 1)
	query := `
		SELECT f.id, f.batch_id, f.upload_id, f.item_key, f.role, f.group_key, f.related_item_key,
		       f.sequence_no, f.segment_start_ms, f.segment_end_ms, f.original_name, f.mime_type, f.size_bytes,
		       f.expected_checksum_algo, f.expected_checksum_value, f.sha256, f.status, f.received_bytes,
		       f.is_packed, f.created_at, f.updated_at, f.transfer_completed_at, f.failure,
		       f.deleted_actor_type, f.deleted_actor_id, f.deleted_actor_issuer, f.deleted_reason, f.deleted_at
		FROM files f
		JOIN batches b ON b.id = f.batch_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY f.created_at DESC, f.id DESC
		LIMIT ` + limitArg

	rows, err := p.pool.Query(ctx, query, args...)
	if err != nil {
		return ListFilesResponse{}, err
	}
	defer rows.Close()

	var items []File
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return ListFilesResponse{}, err
		}
		items = append(items, f)
	}
	if err := rows.Err(); err != nil {
		return ListFilesResponse{}, err
	}
	result := ListFilesResponse{}
	if len(items) > limit {
		items = items[:limit]
		result.NextCursor = items[len(items)-1].ID
	}
	result.Items = items
	return result, nil
}

func (p *PGStore) ListBatchFiles(ctx context.Context, filters FileFilters) (ListBatchFilesResponse, error) {
	result := ListBatchFilesResponse{}
	if filters.Page < 0 || filters.Page > 100000 || (filters.Page > 0 && filters.Cursor != "") || len([]rune(filters.Search)) > 200 {
		return result, invalid("invalid_query", "invalid page or search")
	}
	limit := filters.Limit
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	search := strings.TrimSpace(filters.Search)

	var args []any
	where := []string{"b.status <> 'DELETED'"}
	addArg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if filters.Namespace != "" {
		where = append(where, "b.namespace = "+addArg(filters.Namespace))
	}
	if filters.ProducerID != "" {
		where = append(where, "b.producer_id = "+addArg(filters.ProducerID))
	}
	if filters.DeviceID != "" {
		where = append(where, "b.source_device_id = "+addArg(filters.DeviceID))
	}
	if filters.BatchID != "" {
		where = append(where, "b.id = "+addArg(filters.BatchID))
	}
	if filters.CreatedFrom != nil {
		where = append(where, "b.created_at >= "+addArg(*filters.CreatedFrom))
	}
	if filters.CreatedTo != nil {
		where = append(where, "b.created_at <= "+addArg(*filters.CreatedTo))
	}

	fileFilterSQL := "f.batch_id = b.id AND f.status <> 'DELETED'"
	if filters.Status != "" {
		fileFilterSQL += " AND f.status = " + addArg(filters.Status)
	}
	where = append(where, "EXISTS (SELECT 1 FROM files f WHERE "+fileFilterSQL+")")

	if search != "" {
		pattern := "%" + escapeILIKE(search) + "%"
		pArg := addArg(pattern)
		where = append(where, fmt.Sprintf(`(
			b.id ILIKE %s ESCAPE '\' OR
			b.namespace ILIKE %s ESCAPE '\' OR
			b.producer_id ILIKE %s ESCAPE '\' OR
			b.source_device_id ILIKE %s ESCAPE '\' OR
			EXISTS (
				SELECT 1 FROM files f
				WHERE %s AND (f.original_name ILIKE %s ESCAPE '\' OR f.id ILIKE %s ESCAPE '\')
			)
		)`, pArg, pArg, pArg, pArg, fileFilterSQL, pArg, pArg))
	}

	baseWhere := strings.Join(where, " AND ")
	if err := p.pool.QueryRow(ctx, "SELECT COUNT(*) FROM batches b WHERE "+baseWhere, args...).Scan(&result.TotalCount); err != nil {
		return ListBatchFilesResponse{}, err
	}

	pageWhere := baseWhere
	pageArgs := append([]any(nil), args...)
	addPageArg := func(v any) string {
		pageArgs = append(pageArgs, v)
		return "$" + strconv.Itoa(len(pageArgs))
	}

	if filters.Cursor != "" {
		var cursorCreated time.Time
		cursorCheckArgs := append([]any(nil), args...)
		cursorCheckArgs = append(cursorCheckArgs, filters.Cursor)
		err := p.pool.QueryRow(
			ctx,
			fmt.Sprintf("SELECT b.created_at FROM batches b WHERE %s AND b.id = $%d", baseWhere, len(cursorCheckArgs)),
			cursorCheckArgs...,
		).Scan(&cursorCreated)
		if errors.Is(err, pgx.ErrNoRows) {
			return ListBatchFilesResponse{}, invalid("invalid_cursor", "cursor does not identify a batch in the filtered result")
		}
		if err != nil {
			return ListBatchFilesResponse{}, err
		}
		p1 := addPageArg(cursorCreated)
		p2 := addPageArg(filters.Cursor)
		pageWhere += fmt.Sprintf(" AND (b.created_at, b.id) < (%s, %s)", p1, p2)
	}

	offsetClause := ""
	if filters.Page > 0 {
		offset := (filters.Page - 1) * limit
		offsetClause = " OFFSET " + addPageArg(offset)
	}
	limitArg := addPageArg(limit + 1)

	batchQuery := `
		SELECT b.id, b.namespace, b.status, b.producer_type, b.producer_id, b.producer_issuer,
		       b.upload_channel, b.source_device_type, b.source_device_id, b.source_reference,
		       b.source_collected_at, b.total_bytes, b.created_at, b.updated_at, b.completed_at,
		       b.deleted_actor_type, b.deleted_actor_id, b.deleted_actor_issuer, b.deleted_reason, b.deleted_at
		FROM batches b
		WHERE ` + pageWhere + `
		ORDER BY b.created_at DESC, b.id DESC
		LIMIT ` + limitArg + offsetClause

	rows, err := p.pool.Query(ctx, batchQuery, pageArgs...)
	if err != nil {
		return ListBatchFilesResponse{}, err
	}
	defer rows.Close()

	var batches []Batch
	for rows.Next() {
		b, err := scanBatch(rows)
		if err != nil {
			return ListBatchFilesResponse{}, err
		}
		batches = append(batches, b)
	}
	if err := rows.Err(); err != nil {
		return ListBatchFilesResponse{}, err
	}

	hasMore := len(batches) > limit
	if hasMore {
		batches = batches[:limit]
	}
	if len(batches) == 0 {
		return result, nil
	}

	batchIDs := make([]string, len(batches))
	for i, b := range batches {
		batchIDs[i] = b.ID
	}

	// Load all files for the returned batches (both full FileIDs and status-filtered files).
	fileRows, err := p.pool.Query(ctx, `
		SELECT id, batch_id, upload_id, item_key, role, group_key, related_item_key,
		       sequence_no, segment_start_ms, segment_end_ms, original_name, mime_type, size_bytes,
		       expected_checksum_algo, expected_checksum_value, sha256, status, received_bytes,
		       is_packed, created_at, updated_at, transfer_completed_at, failure,
		       deleted_actor_type, deleted_actor_id, deleted_actor_issuer, deleted_reason, deleted_at
		FROM files
		WHERE batch_id = ANY($1)
		ORDER BY batch_id, batch_order ASC
	`, batchIDs)
	if err != nil {
		return ListBatchFilesResponse{}, err
	}
	defer fileRows.Close()

	allFileIDs := map[string][]string{}
	matchedFiles := map[string][]File{}
	for fileRows.Next() {
		f, err := scanFile(fileRows)
		if err != nil {
			return ListBatchFilesResponse{}, err
		}
		allFileIDs[f.BatchID] = append(allFileIDs[f.BatchID], f.ID)
		if f.Status == FileDeleted {
			continue
		}
		if filters.Status != "" && f.Status != filters.Status {
			continue
		}
		matchedFiles[f.BatchID] = append(matchedFiles[f.BatchID], f)
	}
	if err := fileRows.Err(); err != nil {
		return ListBatchFilesResponse{}, err
	}

	result.Items = make([]BatchFileGroup, 0, len(batches))
	for _, b := range batches {
		b.FileIDs = allFileIDs[b.ID]
		result.Items = append(result.Items, BatchFileGroup{
			Batch: b,
			Files: matchedFiles[b.ID],
		})
	}
	if hasMore && len(result.Items) > 0 {
		result.NextCursor = result.Items[len(result.Items)-1].Batch.ID
	}
	return result, nil
}

func (p *PGStore) MarkFileDeleted(ctx context.Context, actor Principal, fileID, reason string, condition DeleteFileCondition, now time.Time) (DeletedFileTarget, bool, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return DeletedFileTarget{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var batchID, uploadID, status, namespace string
	var isPacked bool
	var producer Principal
	err = tx.QueryRow(ctx, `
		SELECT f.batch_id, f.upload_id, f.status, f.is_packed, b.namespace, b.producer_type, b.producer_id, b.producer_issuer
		FROM files f
		JOIN batches b ON b.id = f.batch_id
		WHERE f.id = $1
		FOR UPDATE OF f
	`, fileID).Scan(&batchID, &uploadID, &status, &isPacked, &namespace, &producer.Type, &producer.ID, &producer.Issuer)
	if errors.Is(err, pgx.ErrNoRows) {
		if !condition.Empty() {
			return DeletedFileTarget{}, false, notFound("file_not_found", "file does not exist")
		}
		return DeletedFileTarget{}, false, nil
	}
	if err != nil {
		return DeletedFileTarget{}, false, err
	}
	if !condition.Empty() {
		if batchID != condition.BatchID || uploadID != condition.UploadID || namespace != condition.Namespace || producer != actor {
			return DeletedFileTarget{}, false, &Fault{
				Status:  http.StatusConflict,
				Code:    "delete_ownership_mismatch",
				Message: "file ownership does not match the destructive request",
			}
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM retentions WHERE file_id = $1 AND permanent = FALSE AND expires_at <= $2`, fileID, now); err != nil {
		return DeletedFileTarget{}, false, err
	}
	var retained bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM retentions WHERE file_id = $1)`, fileID).Scan(&retained); err != nil {
		return DeletedFileTarget{}, false, err
	}
	if retained {
		return DeletedFileTarget{}, false, &Fault{Status: http.StatusConflict, Code: "file_retained", Message: "file is retained by an active consumer"}
	}

	target := DeletedFileTarget{FileID: fileID, UploadID: uploadID, IsPacked: isPacked}
	if status == FileDeleted {
		if err := tx.Commit(ctx); err != nil {
			return DeletedFileTarget{}, false, err
		}
		return target, true, nil
	}

	if _, err := tx.Exec(ctx, `
		UPDATE files
		SET status = $2, updated_at = $3,
		    deleted_actor_type = $4, deleted_actor_id = $5, deleted_actor_issuer = $6,
		    deleted_reason = $7, deleted_at = $3
		WHERE id = $1
	`, fileID, FileDeleted, now, actor.Type, actor.ID, actor.Issuer, reason); err != nil {
		return DeletedFileTarget{}, false, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE uploads SET status = $2, updated_at = $3
		WHERE id = $1 AND status <> $4
	`, uploadID, UploadDiscarded, now, UploadCompleted); err != nil {
		return DeletedFileTarget{}, false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM credentials WHERE target_id IN ($1, $2)`, fileID, uploadID); err != nil {
		return DeletedFileTarget{}, false, err
	}
	if err := refreshBatchTx(ctx, tx, batchID, now); err != nil {
		return DeletedFileTarget{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return DeletedFileTarget{}, false, err
	}
	return target, true, nil
}

func (p *PGStore) MarkBatchDeleted(ctx context.Context, actor Principal, batchID, reason string, now time.Time) ([]DeletedFileTarget, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var batchStatus string
	err = tx.QueryRow(ctx, `SELECT status FROM batches WHERE id = $1 FOR UPDATE`, batchID).Scan(&batchStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	if batchStatus == BatchDeleted {
		rows, err := tx.Query(ctx, `
			SELECT id, upload_id, is_packed
			FROM files
			WHERE batch_id = $1 AND physical_deleted_at IS NULL
		`, batchID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var pending []DeletedFileTarget
		for rows.Next() {
			var t DeletedFileTarget
			if err := rows.Scan(&t.FileID, &t.UploadID, &t.IsPacked); err != nil {
				return nil, err
			}
			pending = append(pending, t)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return pending, nil
	}

	rows, err := tx.Query(ctx, `
		SELECT id, upload_id, is_packed
		FROM files
		WHERE batch_id = $1
		ORDER BY batch_order ASC
		FOR UPDATE
	`, batchID)
	if err != nil {
		return nil, err
	}
	var targets []DeletedFileTarget
	var fileIDs []string
	var targetIDs []string
	for rows.Next() {
		var t DeletedFileTarget
		if err := rows.Scan(&t.FileID, &t.UploadID, &t.IsPacked); err != nil {
			rows.Close()
			return nil, err
		}
		targets = append(targets, t)
		fileIDs = append(fileIDs, t.FileID)
		targetIDs = append(targetIDs, t.FileID, t.UploadID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(fileIDs) > 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM retentions WHERE file_id = ANY($1) AND permanent = FALSE AND expires_at <= $2`, fileIDs, now); err != nil {
			return nil, err
		}
		var retained bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM retentions WHERE file_id = ANY($1))`, fileIDs).Scan(&retained); err != nil {
			return nil, err
		}
		if retained {
			return nil, &Fault{Status: http.StatusConflict, Code: "file_retained", Message: "batch contains a file retained by an active consumer"}
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE batches
		SET status = $2, updated_at = $3,
		    deleted_actor_type = $4, deleted_actor_id = $5, deleted_actor_issuer = $6,
		    deleted_reason = $7, deleted_at = $3
		WHERE id = $1
	`, batchID, BatchDeleted, now, actor.Type, actor.ID, actor.Issuer, reason); err != nil {
		return nil, err
	}
	if len(fileIDs) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE files
			SET status = $2, updated_at = $3,
			    deleted_actor_type = $4, deleted_actor_id = $5, deleted_actor_issuer = $6,
			    deleted_reason = $7, deleted_at = $3
			WHERE batch_id = $1
		`, batchID, FileDeleted, now, actor.Type, actor.ID, actor.Issuer, reason); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE uploads SET status = $2, updated_at = $3
			WHERE file_id = ANY($1) AND status <> $4
		`, fileIDs, UploadDiscarded, now, UploadCompleted); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM credentials WHERE target_id = ANY($1)`, targetIDs); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return targets, nil
}

func (p *PGStore) MarkFilePhysicalDeleted(ctx context.Context, fileID string, now time.Time) error {
	_, err := p.pool.Exec(ctx, `UPDATE files SET physical_deleted_at = $2 WHERE id = $1`, fileID, now)
	return err
}

func (p *PGStore) ValidateContentGrant(ctx context.Context, tokenHash, kind, fileID string, now time.Time) (File, error) {
	if err := validateGrantQuery(ctx, p.pool, tokenHash, kind, fileID, now); err != nil {
		return File{}, err
	}
	file, err := queryFile(ctx, p.pool, fileID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && file.Status == FileDeleted) {
		return File{}, notFound("file_not_found", "file does not exist")
	}
	if err != nil {
		return File{}, err
	}
	if file.Status != FileCompleted {
		return File{}, &Fault{Status: http.StatusConflict, Code: "file_not_ready", Message: "file content is not ready"}
	}
	return file, nil
}

func (p *PGStore) SweepExpired(ctx context.Context, now time.Time, unboundDraftTTL, deletedTombstoneTTL time.Duration) (SweepResult, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return SweepResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var res SweepResult

	tag, err := tx.Exec(ctx, `DELETE FROM credentials WHERE expires_at <= $1`, now)
	if err != nil {
		return SweepResult{}, err
	}
	res.RemovedGrants = tag.RowsAffected()

	// Permanent retentions (permanent = TRUE) are NEVER swept.
	tag, err = tx.Exec(ctx, `DELETE FROM retentions WHERE permanent = FALSE AND expires_at <= $1`, now)
	if err != nil {
		return SweepResult{}, err
	}
	res.RemovedRetentions = tag.RowsAffected()

	tag, err = tx.Exec(ctx, `DELETE FROM idempotency WHERE expires_at <= $1`, now)
	if err != nil {
		return SweepResult{}, err
	}
	res.RemovedIdempotency = tag.RowsAffected()

	rows, err := tx.Query(ctx, `
		SELECT u.id, u.file_id, u.is_packed, f.batch_id
		FROM uploads u
		JOIN files f ON f.id = u.file_id
		WHERE u.status = $1 AND (u.idle_expires_at <= $2 OR u.absolute_expires_at <= $2)
		FOR UPDATE OF u SKIP LOCKED
	`, UploadOpen, now)
	if err != nil {
		return SweepResult{}, err
	}
	type expiredRow struct {
		uploadID string
		fileID   string
		isPacked bool
		batchID  string
	}
	var expiredRows []expiredRow
	for rows.Next() {
		var er expiredRow
		if err := rows.Scan(&er.uploadID, &er.fileID, &er.isPacked, &er.batchID); err != nil {
			rows.Close()
			return SweepResult{}, err
		}
		expiredRows = append(expiredRows, er)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return SweepResult{}, err
	}

	batchesToRefresh := map[string]bool{}
	for _, er := range expiredRows {
		if _, err := tx.Exec(ctx, `UPDATE uploads SET status = $2, updated_at = $3 WHERE id = $1`, er.uploadID, UploadExpired, now); err != nil {
			return SweepResult{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE files SET status = $2, updated_at = $3, failure = $4 WHERE id = $1`, er.fileID, FileFailed, now, "upload session expired"); err != nil {
			return SweepResult{}, err
		}
		batchesToRefresh[er.batchID] = true
		res.ExpiredUploads = append(res.ExpiredUploads, ExpiredUploadTarget{UploadID: er.uploadID, IsPacked: er.isPacked})
	}

	if unboundDraftTTL > 0 {
		cutoff := now.Add(-unboundDraftTTL)
		draftRows, err := tx.Query(ctx, `
			SELECT f.id, f.upload_id, f.batch_id
			FROM files f
			WHERE f.status = $1
			  AND COALESCE(f.transfer_completed_at, f.updated_at) <= $2
			  AND NOT EXISTS (
			      SELECT 1 FROM retentions r
			      WHERE r.file_id = f.id AND (r.permanent = TRUE OR r.expires_at > $3)
			  )
			FOR UPDATE OF f SKIP LOCKED
		`, FileCompleted, cutoff, now)
		if err != nil {
			return SweepResult{}, err
		}
		type draftRow struct {
			fileID, uploadID, batchID string
		}
		var drafts []draftRow
		for draftRows.Next() {
			var dr draftRow
			if err := draftRows.Scan(&dr.fileID, &dr.uploadID, &dr.batchID); err != nil {
				draftRows.Close()
				return SweepResult{}, err
			}
			drafts = append(drafts, dr)
		}
		draftRows.Close()
		if err := draftRows.Err(); err != nil {
			return SweepResult{}, err
		}
		for _, dr := range drafts {
			if _, err := tx.Exec(ctx, `
				UPDATE files
				SET status = $2, updated_at = $3,
				    deleted_actor_type = 'SERVICE', deleted_actor_id = 'system:gc', deleted_actor_issuer = '',
				    deleted_reason = 'unbound_draft_expired', deleted_at = $3
				WHERE id = $1
			`, dr.fileID, FileDeleted, now); err != nil {
				return SweepResult{}, err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM credentials WHERE target_id IN ($1, $2)`, dr.fileID, dr.uploadID); err != nil {
				return SweepResult{}, err
			}
			batchesToRefresh[dr.batchID] = true
		}
	}

	for batchID := range batchesToRefresh {
		if err := refreshBatchTx(ctx, tx, batchID, now); err != nil {
			return SweepResult{}, err
		}
	}

	cleanupRows, err := tx.Query(ctx, `
		SELECT id, upload_id, is_packed
		FROM files
		WHERE status = $1 AND physical_deleted_at IS NULL
		LIMIT 500
	`, FileDeleted)
	if err != nil {
		return SweepResult{}, err
	}
	for cleanupRows.Next() {
		var t DeletedFileTarget
		if err := cleanupRows.Scan(&t.FileID, &t.UploadID, &t.IsPacked); err != nil {
			cleanupRows.Close()
			return SweepResult{}, err
		}
		res.PendingPhysicalDeletes = append(res.PendingPhysicalDeletes, t)
	}
	cleanupRows.Close()
	if err := cleanupRows.Err(); err != nil {
		return SweepResult{}, err
	}

	if deletedTombstoneTTL > 0 {
		tombstoneCutoff := now.Add(-deletedTombstoneTTL)
		tag, err := tx.Exec(ctx, `
			DELETE FROM batches b
			WHERE b.status = $1
			  AND b.deleted_at <= $2
			  AND NOT EXISTS (
			      SELECT 1 FROM files f
			      WHERE f.batch_id = b.id AND (f.physical_deleted_at IS NULL OR f.physical_deleted_at > $2)
			  )
		`, BatchDeleted, tombstoneCutoff)
		if err != nil {
			return SweepResult{}, err
		}
		res.PurgedTombstones = tag.RowsAffected()
	}

	if err := tx.Commit(ctx); err != nil {
		return SweepResult{}, err
	}
	return res, nil
}

// --- PostgreSQL internal query helpers ---

type pgQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func insertGrantTx(ctx context.Context, tx pgx.Tx, g Grant) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO credentials (token_hash, kind, target_id, subject_type, subject_id, subject_issuer, expires_at, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
	`, g.Hash, g.Kind, g.TargetID, g.Subject.Type, g.Subject.ID, g.Subject.Issuer, g.ExpiresAt, g.CreatedAt)
	return err
}

func validateGrantQuery(ctx context.Context, q pgQuerier, tokenHash, kind, targetID string, now time.Time) error {
	if tokenHash == "" {
		return &Fault{Status: http.StatusUnauthorized, Code: "capability_required", Message: "data capability is required"}
	}
	var storedKind, storedTarget string
	var expiresAt time.Time
	err := q.QueryRow(ctx, `SELECT kind, target_id, expires_at FROM credentials WHERE token_hash = $1`, tokenHash).Scan(&storedKind, &storedTarget, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return &Fault{Status: http.StatusUnauthorized, Code: "invalid_capability", Message: "data capability is invalid or expired"}
	}
	if err != nil {
		return err
	}
	if storedKind != kind || storedTarget != targetID || !now.Before(expiresAt) {
		return &Fault{Status: http.StatusUnauthorized, Code: "invalid_capability", Message: "data capability is invalid or expired"}
	}
	return nil
}

func queryBatch(ctx context.Context, q pgQuerier, batchID string) (Batch, error) {
	row := q.QueryRow(ctx, `
		SELECT id, namespace, status, producer_type, producer_id, producer_issuer,
		       upload_channel, source_device_type, source_device_id, source_reference,
		       source_collected_at, total_bytes, created_at, updated_at, completed_at,
		       deleted_actor_type, deleted_actor_id, deleted_actor_issuer, deleted_reason, deleted_at
		FROM batches WHERE id = $1
	`, batchID)
	return scanBatch(row)
}

func queryBatchTx(ctx context.Context, tx pgx.Tx, batchID string) (Batch, error) {
	return queryBatch(ctx, tx, batchID)
}

func scanBatch(row pgx.Row) (Batch, error) {
	var b Batch
	var collectedAt, completedAt, deletedAt sql.NullTime
	var delActorType, delActorID, delActorIssuer, delReason sql.NullString
	err := row.Scan(
		&b.ID, &b.Namespace, &b.Status, &b.Producer.Type, &b.Producer.ID, &b.Producer.Issuer,
		&b.UploadChannel, &b.OriginalSource.DeviceType, &b.OriginalSource.DeviceID, &b.OriginalSource.Reference,
		&collectedAt, &b.TotalBytes, &b.CreatedAt, &b.UpdatedAt, &completedAt,
		&delActorType, &delActorID, &delActorIssuer, &delReason, &deletedAt,
	)
	if err != nil {
		return Batch{}, err
	}
	b.CreatedAt = b.CreatedAt.UTC()
	b.UpdatedAt = b.UpdatedAt.UTC()
	if collectedAt.Valid {
		t := collectedAt.Time.UTC()
		b.OriginalSource.CollectedAt = &t
	}
	if completedAt.Valid {
		t := completedAt.Time.UTC()
		b.CompletedAt = &t
	}
	if deletedAt.Valid {
		b.Deleted = &DeleteRecord{
			Actor:  Principal{Type: delActorType.String, ID: delActorID.String, Issuer: delActorIssuer.String},
			Reason: delReason.String,
			At:     deletedAt.Time.UTC(),
		}
	}
	return b, nil
}

func queryFile(ctx context.Context, q pgQuerier, fileID string) (File, error) {
	row := q.QueryRow(ctx, `
		SELECT id, batch_id, upload_id, item_key, role, group_key, related_item_key,
		       sequence_no, segment_start_ms, segment_end_ms, original_name, mime_type, size_bytes,
		       expected_checksum_algo, expected_checksum_value, sha256, status, received_bytes,
		       is_packed, created_at, updated_at, transfer_completed_at, failure,
		       deleted_actor_type, deleted_actor_id, deleted_actor_issuer, deleted_reason, deleted_at
		FROM files WHERE id = $1
	`, fileID)
	return scanFile(row)
}

func queryFileTx(ctx context.Context, tx pgx.Tx, fileID string) (File, error) {
	return queryFile(ctx, tx, fileID)
}

func queryBatchFiles(ctx context.Context, q pgQuerier, batchID string, excludeDeleted bool) ([]File, error) {
	sqlStr := `
		SELECT id, batch_id, upload_id, item_key, role, group_key, related_item_key,
		       sequence_no, segment_start_ms, segment_end_ms, original_name, mime_type, size_bytes,
		       expected_checksum_algo, expected_checksum_value, sha256, status, received_bytes,
		       is_packed, created_at, updated_at, transfer_completed_at, failure,
		       deleted_actor_type, deleted_actor_id, deleted_actor_issuer, deleted_reason, deleted_at
		FROM files WHERE batch_id = $1`
	if excludeDeleted {
		sqlStr += " AND status <> 'DELETED'"
	}
	sqlStr += " ORDER BY batch_order ASC"
	rows, err := q.Query(ctx, sqlStr, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []File
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, f)
	}
	return result, rows.Err()
}

func queryBatchFilesTx(ctx context.Context, tx pgx.Tx, batchID string, excludeDeleted bool) ([]File, error) {
	return queryBatchFiles(ctx, tx, batchID, excludeDeleted)
}

func scanFile(row pgx.Row) (File, error) {
	var f File
	var seqNo sql.NullInt32
	var segStart, segEnd sql.NullInt64
	var transferComplete, deletedAt sql.NullTime
	var delActorType, delActorID, delActorIssuer, delReason sql.NullString
	err := row.Scan(
		&f.ID, &f.BatchID, &f.UploadID, &f.ItemKey, &f.Role, &f.GroupKey, &f.RelatedItemKey,
		&seqNo, &segStart, &segEnd, &f.OriginalName, &f.MimeType, &f.SizeBytes,
		&f.ExpectedChecksum.Algorithm, &f.ExpectedChecksum.Value, &f.SHA256, &f.Status, &f.ReceivedBytes,
		&f.IsPacked, &f.CreatedAt, &f.UpdatedAt, &transferComplete, &f.Failure,
		&delActorType, &delActorID, &delActorIssuer, &delReason, &deletedAt,
	)
	if err != nil {
		return File{}, err
	}
	f.CreatedAt = f.CreatedAt.UTC()
	f.UpdatedAt = f.UpdatedAt.UTC()
	if seqNo.Valid {
		v := int(seqNo.Int32)
		f.SequenceNo = &v
	}
	if segStart.Valid {
		v := segStart.Int64
		f.SegmentStartMs = &v
	}
	if segEnd.Valid {
		v := segEnd.Int64
		f.SegmentEndMs = &v
	}
	if transferComplete.Valid {
		t := transferComplete.Time.UTC()
		f.TransferComplete = &t
	}
	if deletedAt.Valid {
		f.Deleted = &DeleteRecord{
			Actor:  Principal{Type: delActorType.String, ID: delActorID.String, Issuer: delActorIssuer.String},
			Reason: delReason.String,
			At:     deletedAt.Time.UTC(),
		}
	}
	return f, nil
}

func queryUploadMeta(ctx context.Context, q pgQuerier, uploadID string) (Upload, error) {
	var u Upload
	err := q.QueryRow(ctx, `
		SELECT id, file_id, status, is_packed, chunk_size_bytes, chunk_count,
		       created_at, updated_at, idle_expires_at, absolute_expires_at, failure
		FROM uploads WHERE id = $1
	`, uploadID).Scan(
		&u.ID, &u.FileID, &u.Status, &u.IsPacked, &u.ChunkSizeBytes, &u.ChunkCount,
		&u.CreatedAt, &u.UpdatedAt, &u.IdleExpiresAt, &u.AbsoluteExpiresAt, &u.Failure,
	)
	if err != nil {
		return Upload{}, err
	}
	u.CreatedAt = u.CreatedAt.UTC()
	u.UpdatedAt = u.UpdatedAt.UTC()
	u.IdleExpiresAt = u.IdleExpiresAt.UTC()
	u.AbsoluteExpiresAt = u.AbsoluteExpiresAt.UTC()
	return u, nil
}

func queryUploadChunks(ctx context.Context, q pgQuerier, uploadID string) (map[string]ChunkReceipt, error) {
	rows, err := q.Query(ctx, `
		SELECT chunk_index, size_bytes, sha256, received_at
		FROM packed_parts WHERE upload_id = $1
	`, uploadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	chunks := map[string]ChunkReceipt{}
	for rows.Next() {
		var r ChunkReceipt
		if err := rows.Scan(&r.Index, &r.SizeBytes, &r.SHA256, &r.ReceivedAt); err != nil {
			return nil, err
		}
		r.ReceivedAt = r.ReceivedAt.UTC()
		chunks[strconv.Itoa(r.Index)] = r
	}
	return chunks, rows.Err()
}

func queryUploadChunksTx(ctx context.Context, tx pgx.Tx, uploadID string) (map[string]ChunkReceipt, error) {
	return queryUploadChunks(ctx, tx, uploadID)
}

func queryUploadWithChunks(ctx context.Context, q pgQuerier, uploadID string) (Upload, error) {
	u, err := queryUploadMeta(ctx, q, uploadID)
	if err != nil {
		return Upload{}, err
	}
	u.Chunks, err = queryUploadChunks(ctx, q, uploadID)
	return u, err
}

func queryUploadWithChunksTx(ctx context.Context, tx pgx.Tx, uploadID string) (Upload, error) {
	return queryUploadWithChunks(ctx, tx, uploadID)
}

func refreshBatchTx(ctx context.Context, tx pgx.Tx, batchID string, now time.Time) error {
	var currentStatus string
	err := tx.QueryRow(ctx, `SELECT status FROM batches WHERE id = $1 FOR UPDATE`, batchID).Scan(&currentStatus)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (currentStatus == BatchDeleted || currentStatus == BatchCompleted)) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT status FROM files WHERE batch_id = $1`, batchID)
	if err != nil {
		return err
	}
	defer rows.Close()
	status := BatchCreated
	allCompleted := true
	hasFiles := false
	for rows.Next() {
		hasFiles = true
		var fs string
		if err := rows.Scan(&fs); err != nil {
			return err
		}
		switch fs {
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
	if err := rows.Err(); err != nil {
		return err
	}
	if hasFiles && allCompleted {
		status = BatchReady
	}
	_, err = tx.Exec(ctx, `UPDATE batches SET status = $2, updated_at = $3 WHERE id = $1`, batchID, status, now)
	return err
}

func escapeILIKE(value string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(value)
}

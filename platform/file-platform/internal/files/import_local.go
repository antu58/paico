package files

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	bolt "go.etcd.io/bbolt"
)

//go:embed import_local.sql
var importLocalSQL string

const volumeMarker = ".file-platform-volume"

type catalogQueryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func catalogBinding(ctx context.Context, q catalogQueryer) (string, *string, error) {
	var id string
	var hash *string
	err := q.QueryRow(ctx, "SELECT database_id::text, source_sha256 FROM file_local_catalog_import WHERE singleton").Scan(&id, &hash)
	return id, hash, err
}

func markerExists(root, id string) (bool, error) {
	f, err := os.OpenInRoot(root, volumeMarker)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 100))
	if err != nil {
		return false, err
	}
	if string(data) != id+"\n" {
		return false, errors.New("storage volume belongs to another file metadata database")
	}
	return true, nil
}

// Only an atomic, durable publication may precede the SQL commit. A retry
// after a crash during COMMIT can resume with the same database identity.
func bindVolume(root, id string) error {
	tmp, err := os.CreateTemp(root, ".file-platform-bind-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.WriteString(id + "\n"); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Link(tmp.Name(), filepath.Join(root, volumeMarker)); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		if present, err := markerExists(root, id); err != nil || !present {
			return errors.New("storage volume binding conflict")
		}
	}
	return syncDir(root)
}

func verifyCatalogVolume(ctx context.Context, root string, q catalogQueryer) error {
	id, hash, err := catalogBinding(ctx, q)
	if err != nil {
		return fmt.Errorf("read file metadata schema (run migrate up first): %w", err)
	}
	marked, err := markerExists(root, id)
	if err != nil {
		return err
	}
	if hash != nil && marked {
		return nil
	}
	if hash != nil || marked {
		return errors.New("incomplete or mismatched database/volume binding; check the PVC and run migrate import-local")
	}
	// Standalone PostgreSQL deployments predating volume binding are supported.
	for _, name := range []string{"receipts.db", "state.json"} {
		if _, err := os.Lstat(filepath.Join(root, name)); err == nil {
			return errors.New("offline local catalog found; run migrate import-local before starting PostgreSQL storage")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// ImportLocal imports the offline local catalog and preserves all file paths.
// The destination must be empty or already bound to this exact source.
func ImportLocal(ctx context.Context, root, dsn string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("cannot connect to file metadata database")
	}
	defer conn.Close(ctx)
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "LOCK TABLE file_local_catalog_import, batches, files, uploads, credentials, retentions, packed_parts, idempotency IN EXCLUSIVE MODE"); err != nil {
			return err
		}
		id, previous, err := catalogBinding(ctx, tx)
		if err != nil {
			return err
		}
		marked, err := markerExists(root, id)
		if err != nil {
			return err
		}
		if previous != nil && !marked {
			return errors.New("database already imported from another or missing storage volume")
		}

		var receipts *bolt.DB
		receiptPath := filepath.Join(root, "receipts.db")
		if info, err := os.Lstat(receiptPath); err == nil {
			if !info.Mode().IsRegular() {
				return errors.New("invalid local receipt database")
			}
			receipts, err = bolt.Open(receiptPath, 0600, &bolt.Options{ReadOnly: true, Timeout: time.Second})
			if err != nil {
				return fmt.Errorf("lock offline receipt catalog: %w", err)
			}
			defer receipts.Close()
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		state, legacy, err := loadLocalCatalog(root, receipts)
		if err != nil {
			return err
		}
		data, err := json.Marshal(state)
		if err != nil {
			return err
		}
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		if !legacy {
			hash = fmt.Sprintf("%x", sha256.Sum256([]byte("empty-volume")))
		}
		if previous != nil {
			if *previous != hash {
				return errors.New("offline catalog changed after import; reconcile the backup before cutover")
			}
			return nil
		}
		if len(state.Files) == 0 {
			for _, dir := range []string{"objects", "chunks", "large/objects", "large/staging"} {
				items, err := os.ReadDir(filepath.Join(root, dir))
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				if len(items) != 0 {
					return errors.New("file bytes exist without their local catalog")
				}
			}
		} else if err := verifyLocalBytes(ctx, root, state); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "CREATE TEMP TABLE legacy_catalog (kind text NOT NULL, key text NOT NULL, doc jsonb NOT NULL) ON COMMIT DROP"); err != nil {
			return err
		}
		next, stop := iter.Pull(localImportRows(state))
		defer stop()
		_, err = tx.CopyFrom(ctx, pgx.Identifier{"legacy_catalog"}, []string{"kind", "key", "doc"}, pgx.CopyFromFunc(func() ([]any, error) {
			row, _ := next()
			return row, nil
		}))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, importLocalSQL); err != nil {
			return err
		}
		if !marked {
			if err := bindVolume(root, id); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "UPDATE file_local_catalog_import SET source_sha256=$1, imported_at=now() WHERE singleton", hash)
		return err
	})
}

// Stream each logical record separately. File order and chunk receipts can
// grow independently of the metadata row that owns them.
func localImportRows(state State) iter.Seq[[]any] {
	return func(yield func([]any) bool) {
		row := func(kind, key string, value any) bool {
			return yield([]any{kind, key, value})
		}
		for key, batch := range state.Batches {
			meta := *batch
			meta.FileIDs = nil
			if !row("batch", key, meta) {
				return
			}
			for pos, id := range batch.FileIDs {
				if !row("order", id, pos) {
					return
				}
			}
		}
		for key, file := range state.Files {
			if !row("file", key, file) {
				return
			}
		}
		for key, upload := range state.Uploads {
			meta := *upload
			meta.Chunks = nil
			if !row("upload", key, meta) {
				return
			}
			for _, part := range upload.Chunks {
				if !row("part", key, part) {
					return
				}
			}
		}
		for key, packed := range state.PackedUploads {
			if !row("packed", key, packed) {
				return
			}
		}
		for key, at := range state.PhysicalDeleted {
			if !row("deleted", key, at) {
				return
			}
		}
		for key, grant := range state.Grants {
			if !row("grant", key, grant) {
				return
			}
		}
		for key, retention := range state.Retentions {
			if !row("retention", key, retention) {
				return
			}
		}
		for key, idempotency := range state.Idempotency {
			if !row("idempotency", key, idempotency) {
				return
			}
		}
	}
}

func loadLocalCatalog(root string, receipts *bolt.DB) (State, bool, error) {
	local := Store{state: newState(), receipts: receipts}
	snapshot, err := os.OpenInRoot(root, "state.json")
	if errors.Is(err, os.ErrNotExist) {
		if receipts != nil {
			err = receipts.View(func(tx *bolt.Tx) error {
				return tx.ForEach(func(_ []byte, _ *bolt.Bucket) error {
					return errors.New("receipt data exists without state.json")
				})
			})
			if err != nil {
				return State{}, false, err
			}
		}
		return local.state, false, nil
	}
	if err != nil {
		return State{}, false, err
	}
	defer snapshot.Close()
	if receipts == nil {
		return State{}, false, errors.New("local catalog is missing its receipt database")
	}
	var state State
	raw, err := io.ReadAll(snapshot)
	if err != nil {
		return State{}, false, err
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return State{}, false, fmt.Errorf("decode local catalog: %w", err)
	}
	if state.Batches == nil || state.Files == nil || state.Uploads == nil || state.Grants == nil || state.Retentions == nil || state.Idempotency == nil {
		return State{}, false, errors.New("incomplete local catalog")
	}
	for id, b := range state.Batches {
		if b == nil || id != b.ID {
			return State{}, false, errors.New("invalid local batch entry")
		}
		for _, fid := range b.FileIDs {
			f := state.Files[fid]
			if f == nil || f.BatchID != id {
				return State{}, false, errors.New("invalid local batch membership")
			}
		}
	}
	for id, f := range state.Files {
		if f == nil || id != f.ID || !filepath.IsLocal(id) || filepath.Base(id) != id || state.Batches[f.BatchID] == nil || state.Uploads[f.UploadID] == nil || state.Uploads[f.UploadID].FileID != id {
			return State{}, false, errors.New("invalid local file entry")
		}
	}
	for id, u := range state.Uploads {
		if u == nil || id != u.ID || !filepath.IsLocal(id) || filepath.Base(id) != id || state.Files[u.FileID] == nil || state.Files[u.FileID].UploadID != id {
			return State{}, false, errors.New("invalid local upload entry")
		}
	}
	for hash, g := range state.Grants {
		if g == nil || g.Hash != hash || !validSHA256(hash) {
			return State{}, false, errors.New("invalid local credential")
		}
	}
	for id, r := range state.Retentions {
		if r == nil || r.ID != id {
			return State{}, false, errors.New("invalid local retention")
		}
	}
	local.state = state
	normalizeState(&local.state)
	if err := local.restoreReceipts(); err != nil {
		return State{}, false, err
	}
	for _, u := range state.Uploads {
		snap, err := local.uploadSnapshotLocked(u)
		if err != nil {
			return State{}, false, err
		}
		u.Chunks = snap.Chunks
		for k, r := range u.Chunks {
			if k != strconv.Itoa(r.Index) || r.Index < 0 || r.Index >= u.ChunkCount || !validSHA256(r.SHA256) || r.SizeBytes <= 0 {
				return State{}, false, errors.New("invalid local chunk receipt")
			}
		}
	}
	return local.state, true, nil
}

// Check physical bytes only before the first import. Once PostgreSQL owns
// them it may legitimately delete old objects and complete pending transfers.
func verifyLocalBytes(ctx context.Context, root string, state State) error {
	layout := StorageLayout{root: ""}
	for _, f := range state.Files {
		u := state.Uploads[f.UploadID]
		if f.Status == FileCompleted {
			if err := verifyRange(ctx, root, layout.ContentPath(f.ID, f.IsPacked), 0, f.SizeBytes, f.SHA256, true); err != nil {
				return err
			}
			continue
		}
		if u.Status != UploadOpen && u.Status != UploadVerifying {
			continue
		}
		for _, r := range u.Chunks {
			name := layout.ChunkPath(u.ID, r.Index)
			offset := int64(0)
			if f.IsPacked {
				name = layout.PackedStagingPath(u.ID)
				offset = int64(r.Index) * u.ChunkSizeBytes
				if u.Status == UploadVerifying {
					if _, err := os.Stat(filepath.Join(root, name)); errors.Is(err, os.ErrNotExist) {
						name = layout.PackedObjectPath(f.ID)
					}
				}
			}
			if err := verifyRange(ctx, root, name, offset, r.SizeBytes, r.SHA256, !f.IsPacked); err != nil {
				return err
			}
		}
	}
	return nil
}

func verifyRange(ctx context.Context, root, name string, offset, size int64, digest string, exact bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.OpenInRoot(root, name)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || size < 0 || offset < 0 || offset > info.Size() || size > info.Size()-offset || (exact && size != info.Size()) {
		return fmt.Errorf("incomplete local content: %s", name)
	}
	hash := sha256.New()
	if _, err := io.CopyN(hash, io.NewSectionReader(f, offset, size), size); err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != digest {
		return fmt.Errorf("local content checksum mismatch: %s", name)
	}
	return nil
}

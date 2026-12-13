package files

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"hash/fnv"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const packedFileThreshold int64 = 16 << 20

// Large SHA-256 and MD5 uploads (>= 16 MiB) use one offset-addressed inode on
// the same volume as the final object, avoiding an extra assembly copy and
// eliminating multi-gigabyte verification stalls. The storage format is chosen
// once when creating a batch.
func usePackedFile(f FileDeclaration) bool {
	return f.SizeBytes >= packedFileThreshold &&
		(f.ExpectedChecksum.Algorithm == ChecksumSHA256 || f.ExpectedChecksum.Algorithm == ChecksumMD5)
}

func (s *Service) partLockFor(uploadID string, index int) *syncMutex {
	h := fnv.New32a()
	_, _ = io.WriteString(h, uploadID)
	return &s.partLocks[(uint(h.Sum32())+uint(index))%uint(len(s.partLocks))]
}

func (s *Service) putPackedChunk(token, id string, index int, digest string, body io.Reader) (ChunkReceipt, bool, error) {
	if !validSHA256(digest) {
		return ChunkReceipt{}, false, invalid("invalid_chunk_sha256", "X-Chunk-SHA256 must be a lowercase SHA-256 digest")
	}
	// A slow client occupies one bounded writer slot. Other uploads and offsets
	// make progress independently.
	select {
	case s.writers <- struct{}{}:
		defer func() { <-s.writers }()
	default:
		return ChunkReceipt{}, false, &Fault{Status: http.StatusTooManyRequests, Code: "upload_busy", Message: "retry this chunk shortly"}
	}

	// Shared lock per uploadID allows concurrent chunk writes on different
	// indices while preventing FinalizeUpload/verifyPacked from renaming or
	// hashing the staging inode while any chunk writer holds an open fd.
	unlockUpload := s.uploadLocks.RLock(id)
	defer unlockUpload()

	partLock := s.partLockFor(id, index)
	partLock.Lock()
	defer partLock.Unlock()

	ctx := context.Background()
	now := s.config.Clock().UTC()
	u, f, existing, err := s.store.ValidateChunkUpload(ctx, tokenHashOf(token), id, index, now)
	if err != nil {
		return ChunkReceipt{}, false, err
	}
	offset := int64(index) * u.ChunkSizeBytes
	size := min(u.ChunkSizeBytes, f.SizeBytes-offset)
	if size <= 0 {
		return ChunkReceipt{}, false, invalid("invalid_chunk_size", "chunk manifest is invalid")
	}
	if existing != nil {
		if strings.EqualFold(existing.SHA256, digest) && existing.SizeBytes == size {
			return *existing, false, nil
		}
		return ChunkReceipt{}, false, &Fault{Status: http.StatusConflict, Code: "chunk_conflict", Message: "chunk already contains different bytes"}
	}

	path := s.layout.PackedStagingPath(id)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return ChunkReceipt{}, false, fmt.Errorf("create packed staging dir: %w", err)
	}
	fd, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return ChunkReceipt{}, false, fmt.Errorf("open packed staging file: %w", err)
	}

	chunkHash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(io.NewOffsetWriter(fd, offset), chunkHash), io.LimitReader(body, size))
	if copyErr != nil {
		_ = fd.Close()
		return ChunkReceipt{}, false, fmt.Errorf("write packed chunk: %w", copyErr)
	}
	if written != size {
		_ = fd.Close()
		return ChunkReceipt{}, false, invalid("chunk_size_mismatch", fmt.Sprintf("chunk must contain exactly %d bytes", size))
	}
	var extra [1]byte
	if n, readErr := io.ReadFull(body, extra[:]); n != 0 || readErr != io.EOF {
		_ = fd.Close()
		return ChunkReceipt{}, false, invalid("chunk_size_mismatch", fmt.Sprintf("chunk must contain exactly %d bytes", size))
	}
	actual := hex.EncodeToString(chunkHash.Sum(nil))
	if actual != strings.ToLower(digest) {
		_ = fd.Close()
		return ChunkReceipt{}, false, invalid("chunk_hash_mismatch", "chunk SHA-256 does not match its bytes")
	}
	if err := fd.Sync(); err != nil {
		_ = fd.Close()
		return ChunkReceipt{}, false, fmt.Errorf("sync packed chunk: %w", err)
	}
	if err := fd.Close(); err != nil {
		return ChunkReceipt{}, false, fmt.Errorf("close packed chunk: %w", err)
	}
	for _, syncTarget := range []string{dir, filepath.Dir(dir)} {
		if err := syncDir(syncTarget); err != nil {
			return ChunkReceipt{}, false, fmt.Errorf("sync packed staging dir: %w", err)
		}
	}

	recordedAt := s.config.Clock().UTC()
	receipt := ChunkReceipt{Index: index, SizeBytes: written, SHA256: actual, ReceivedAt: recordedAt}
	idleExpires := minTime(recordedAt.Add(s.config.SessionIdleTTL), u.AbsoluteExpiresAt)
	return s.store.RecordChunkReceipt(ctx, id, receipt, idleExpires, recordedAt)
}

func (s *Service) verifyPacked(id string) {
	// Exclusive per-uploadID lock guarantees no late chunk writer can modify
	// the staging inode before or after hashing and publishing.
	unlockUpload := s.uploadLocks.Lock(id)
	defer unlockUpload()

	ctx := context.Background()
	_, f, active, err := s.store.GetUploadForVerification(ctx, id)
	if err != nil {
		log.Printf("WARN load packed verification upload=%s: %v", id, err)
		return
	}
	if !active {
		return
	}

	stagingPath := s.layout.PackedStagingPath(id)
	targetPath := s.layout.PackedObjectPath(f.ID)
	path := stagingPath
	fd, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		// Crash recovery: restart may occur between rename and metadata commit.
		path = targetPath
		fd, err = os.Open(path)
	}
	if err != nil {
		log.Printf("WARN open packed verification input upload=%s: %v", id, err)
		return
	}

	sha256Hash := sha256.New()
	writers := []io.Writer{sha256Hash}
	var expectedHash hash.Hash
	if f.ExpectedChecksum.Algorithm == ChecksumMD5 {
		expectedHash = md5.New()
		writers = append(writers, expectedHash)
	}
	size, copyErr := io.Copy(io.MultiWriter(writers...), fd)
	closeErr := fd.Close()
	if copyErr != nil {
		log.Printf("WARN read packed verification input upload=%s: %v", id, copyErr)
		return
	}
	if closeErr != nil {
		log.Printf("WARN close packed verification input upload=%s: %v", id, closeErr)
		return
	}

	actualSHA256 := hex.EncodeToString(sha256Hash.Sum(nil))
	actualExpected := actualSHA256
	if expectedHash != nil {
		actualExpected = hex.EncodeToString(expectedHash.Sum(nil))
	}
	if size != f.SizeBytes || actualExpected != f.ExpectedChecksum.Value {
		s.failVerificationLocked(id, fmt.Errorf("expected size/%s checksum did not match received content", f.ExpectedChecksum.Algorithm))
		return
	}

	if path != targetPath {
		if err := os.Rename(path, targetPath); err != nil {
			log.Printf("WARN publish verified packed file upload=%s file=%s: %v", id, f.ID, err)
			return
		}
	}
	if err := syncDir(filepath.Dir(targetPath)); err != nil {
		log.Printf("WARN sync verified packed object dir upload=%s file=%s: %v", id, f.ID, err)
		return
	}
	if err := os.RemoveAll(filepath.Dir(stagingPath)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("WARN cleanup packed staging dir upload=%s: %v", id, err)
	}

	now := s.config.Clock().UTC()
	if err := s.store.CompleteVerification(ctx, id, f.ID, actualSHA256, now); err != nil {
		log.Printf("WARN save verified packed file upload=%s file=%s: %v", id, f.ID, err)
		return
	}
}

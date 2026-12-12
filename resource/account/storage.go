package account

import (
	"context"
	"database/sql"
	"math"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/antu58/skiff/packages/storageusage"
)

type Storage = protocol.CloudStorage

func Allows(s Storage, delta int64) bool {
	return delta < 0 || (s.UsedBytes <= s.QuotaBytes && delta <= s.QuotaBytes-s.UsedBytes)
}
func add(a, b int64) int64 {
	if b > math.MaxInt64-a {
		return math.MaxInt64
	}
	return a + b
}

// File reports are absolute counts for physically separated directories.
// A source has zero usage until its first authenticated report.
func Snapshot(ctx context.Context, q Query, user string, metadata *int64, registering bool) (Storage, error) {
	var s Storage
	policy, err := ResolveUserPolicy(ctx, q, user)
	if err != nil && !(registering && err == sql.ErrNoRows) {
		return s, err
	}
	s.QuotaBytes = policy.StorageQuotaBytes
	var bot, worker *int64
	err = q.QueryRowContext(ctx, "SELECT max(file_bytes) FILTER(WHERE source='bot'),max(file_bytes) FILTER(WHERE source='worker') FROM cloud_storage_reports WHERE user_id=$1", user).Scan(&bot, &worker)
	if err != nil {
		return s, err
	}
	if bot != nil {
		s.BotUsedBytes = *bot
	}
	if worker != nil {
		s.WorkerUsedBytes = *worker
	}
	if metadata == nil {
		n, err := storageusage.MetadataBytes(ctx, q, user)
		if err != nil {
			return s, err
		}
		metadata = &n
	}
	s.BotUsedBytes = add(s.BotUsedBytes, *metadata)
	s.UsedBytes = add(s.BotUsedBytes, s.WorkerUsedBytes)
	s.FreeBytes = max(int64(0), s.QuotaBytes-s.UsedBytes)
	return s, nil
}

// Package storageusage measures persisted Core-owned attachment and skill content.
package storageusage

import (
	"context"
	"database/sql"
)

type Query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func MetadataBytes(ctx context.Context, q Query, user string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT (SELECT coalesce(sum(octet_length(v.content)),0) FROM skill_versions v JOIN skills s ON (s.user_id,s.id)=(v.user_id,v.skill_id) WHERE s.user_id=$1 AND NOT s.builtin)
 + (SELECT coalesce(sum(size_bytes),0) FROM session_attachments WHERE user_id=$1)`, user).Scan(&n)
	return n, err
}

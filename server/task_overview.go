package main

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

// One snapshot for both totals and page. A closed task can still own live
// processes; waiting for a decision isn't a running process.
const overviewSQL = `WITH scope AS (
 SELECT id,code,bot_id,session_id,status,epoch FROM items WHERE user_id=$1 AND ($2='' OR bot_id=$2) AND ($3='' OR session_id=$3)
), runs AS (
 SELECT task_id,count(*) FILTER(WHERE status='running') running,count(*) FILTER(WHERE status='queued') queued
 FROM workers WHERE user_id=$1 AND status IN ('running','queued') GROUP BY task_id
), pending AS (
 SELECT d.task_id,d.task_epoch,array_agg(d.id ORDER BY d.id) decision_ids FROM decisions d
 JOIN scope i ON (i.id,i.epoch)=(d.task_id,d.task_epoch)
 WHERE d.user_id=$1 AND d.status='pending' AND (d.expires_at IS NULL OR d.expires_at>now())
 AND (d.kind='worker-decision' OR i.status IN ` + taskActive + `) GROUP BY d.task_id,d.task_epoch
), reviews AS (
 SELECT e.task_id,e.epoch,array_agg(e.activity_id ORDER BY e.activity_id) review_ids
 FROM task_events e WHERE e.user_id=$1 AND ` + openReview + `
 AND CASE WHEN e.event_type='review.ready' THEN (e.evidence_ref::jsonb->>'expires_at')::bigint>extract(epoch FROM now()) END
 GROUP BY e.task_id,e.epoch
), overview AS (
 SELECT i.*,coalesce(running,0) running,coalesce(queued,0) queued,coalesce(decision_ids,'{}') decision_ids,coalesce(review_ids,'{}') review_ids
 FROM scope i LEFT JOIN runs r ON r.task_id=i.id LEFT JOIN pending d ON (d.task_id,d.task_epoch)=(i.id,i.epoch)
 LEFT JOIN reviews v ON (v.task_id,v.epoch)=(i.id,i.epoch)
 WHERE i.status IN ` + taskActive + ` OR r.task_id IS NOT NULL OR d.task_id IS NOT NULL OR v.task_id IS NOT NULL
)
SELECT count(*),coalesce(sum(running),0),coalesce(sum(queued),0),coalesce(sum(cardinality(decision_ids)),0),coalesce(sum(cardinality(review_ids)),0),
 (SELECT coalesce(json_agg(p),'[]') FROM (SELECT * FROM overview WHERE id>=$4 ORDER BY id LIMIT $5) p) FROM overview`

func (a *app) taskOverview(ctx context.Context, user, bot, session string, i input) map[string]any {
	limit := 50
	if raw := i["limit"]; raw != nil {
		require(json.Unmarshal(raw, &limit) == nil && limit > 0 && limit <= 100, 400, "invalid limit")
	}
	var cursor string
	scheduleString(i, "cursor", &cursor)
	start, part, split := strings.Cut(cursor, ":")
	offset := 0
	if split {
		n, err := strconv.Atoi(part)
		require(err == nil && n > 0 && start != "", 400, "invalid cursor")
		offset = n
	}
	if start != "" {
		safeID(start)
	}
	var total, running, queued, pending, reviews int
	var raw []byte
	must(a.db.QueryRowContext(ctx, overviewSQL, user, bot, session, start, limit+1).Scan(&total, &running, &queued, &pending, &reviews, &raw))
	var rows []map[string]any
	must(json.Unmarshal(raw, &rows))
	page := []json.RawMessage{}
	result := map[string]any{"total": total, "running": running, "queued": queued, "pending": pending, "reviews": reviews}
	// Reserve space for totals and the Host envelope. Split even a single
	// oversized task's ID lists instead of truncating the evidence.
	remaining := 60 << 10
	for _, row := range rows {
		key := row["id"].(string)
		if len(page) == limit {
			result["next_cursor"] = key
			break
		}
		d, r := row["decision_ids"].([]any), row["review_ids"].([]any)
		if key != start {
			offset = 0
		}
		dskip := min(offset, len(d))
		rskip := min(offset-dskip, len(r))
		d, r = d[dskip:], r[rskip:]
		take := min(len(d)+len(r), 1000)
		row["decision_ids"], row["review_ids"] = d[:min(len(d), take)], r[:max(0, take-len(d))]
		b := mustJSON(row)
		if len(b) > remaining {
			result["next_cursor"] = key
			break
		}
		page = append(page, b)
		remaining -= len(b) + 1
		if take < len(d)+len(r) {
			result["next_cursor"] = key + ":" + strconv.Itoa(offset+take)
			break
		}
	}
	result["tasks"] = page
	return result
}

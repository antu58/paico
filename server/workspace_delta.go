package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

const (
	workspaceCursorTTL          = 15 * time.Minute
	workspaceDeltaLimit         = 512
	workspaceCheckpointInterval = 30 * time.Minute
)

var workspaceDomains = []string{"bots", "notifications", "schedules", "projects", "groups", "skills", "workers", "collaborations", "sessions", "nodes", "profile", "cloud_setup"}

// A cursor records transaction visibility, not the maximum outbox ID. A
// transaction may allocate its outbox ID before another transaction commits;
// using that ID as a watermark would permanently miss the late commit.
type workspaceCursor struct {
	User       string `json:"u"`
	Generation string `json:"g"`
	Snapshot   string `json:"s"`
	IssuedAt   int64  `json:"t"`
}

func (c workspaceCursor) encode() string {
	aead := workspaceCursorCipher(c.Generation)
	nonce := make([]byte, aead.NonceSize())
	_, err := rand.Read(nonce)
	must(err)
	return base64.RawURLEncoding.EncodeToString(aead.Seal(nonce, nonce, mustJSON(c), []byte("skiff-workspace-delta-v2")))
}

// The random generation is held by the database, not the client. Encrypting
// the token keeps global PostgreSQL transaction metadata private and rejects
// forged cursors that could otherwise skip an account's committed changes.
func workspaceCursorCipher(generation string) cipher.AEAD {
	key := sha256.Sum256([]byte(generation))
	block, err := aes.NewCipher(key[:])
	must(err)
	aead, err := cipher.NewGCM(block)
	must(err)
	return aead
}

func workspaceCursorAt(ctx context.Context, q querier, user string) workspaceCursor {
	c := workspaceCursor{User: user}
	var now time.Time
	must(q.QueryRowContext(ctx, `SELECT generation::text,pg_current_snapshot()::text,clock_timestamp() FROM workspace_sync_meta WHERE singleton`).Scan(&c.Generation, &c.Snapshot, &now))
	c.IssuedAt = now.Unix()
	return c
}

// Validate PostgreSQL's xmin:xmax:xip syntax before casting client input.
// The transaction bounds also rule out cursors from a database reset/future.
func snapshotBounds(snapshot string) (uint64, uint64, bool) {
	parts := strings.Split(snapshot, ":")
	if len(parts) != 3 {
		return 0, 0, false
	}
	parse := func(value string) (uint64, bool) {
		if value == "" || strings.Trim(value, "0123456789") != "" {
			return 0, false
		}
		n, err := strconv.ParseUint(value, 10, 64)
		return n, err == nil
	}
	min, ok := parse(parts[0])
	max, maxOK := parse(parts[1])
	if !ok || !maxOK || min < 3 || min > max {
		return 0, 0, false
	}
	if parts[2] != "" {
		var previous uint64
		for _, raw := range strings.Split(parts[2], ",") {
			n, ok := parse(raw)
			if !ok || n < min || n >= max || n <= previous {
				return 0, 0, false
			}
			previous = n
		}
	}
	return min, max, true
}

func decodeWorkspaceCursor(encoded string, current workspaceCursor) (workspaceCursor, bool) {
	var prior workspaceCursor
	if len(encoded) == 0 || len(encoded) > 8192 {
		return prior, false
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return prior, false
	}
	aead := workspaceCursorCipher(current.Generation)
	n := aead.NonceSize()
	if len(data) < n+aead.Overhead() {
		return prior, false
	}
	clear, err := aead.Open(nil, data[:n], data[n:], []byte("skiff-workspace-delta-v2"))
	if err != nil || json.Unmarshal(clear, &prior) != nil || prior.User != current.User || prior.Generation != current.Generation || prior.IssuedAt > current.IssuedAt || prior.IssuedAt <= current.IssuedAt-int64(workspaceCursorTTL/time.Second) {
		return prior, false
	}
	_, priorMax, ok := snapshotBounds(prior.Snapshot)
	_, currentMax, currentOK := snapshotBounds(current.Snapshot)
	return prior, ok && currentOK && priorMax <= currentMax
}

type workspaceSelection struct {
	domains     map[string]bool
	sessionIDs  map[string]bool
	allSessions bool
	limit       int
	snapshot    bool
	historyID   string
	messageIDs  map[string][]string
}

func newWorkspaceSelection() workspaceSelection {
	return workspaceSelection{domains: map[string]bool{}, sessionIDs: map[string]bool{}, messageIDs: map[string][]string{}}
}

func (s *workspaceSelection) add(domains ...string) {
	for _, domain := range domains {
		s.domains[domain] = true
		if domain == "sessions" {
			s.allSessions = true
		}
	}
}

func (s *workspaceSelection) addSession(id string) {
	s.domains["sessions"] = true
	s.sessionIDs[id] = true
}

func (s workspaceSelection) sortedSessionIDs() []string {
	ids := make([]string, 0, len(s.sessionIDs))
	for id := range s.sessionIDs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Resource-to-projection mapping includes denormalized relation views. For
// example a project rename also changes the related members' labels, but never
// requires loading unrelated conversation histories.
func (s *workspaceSelection) apply(kind, resource, id, session string) bool {
	switch resource {
	case "profile":
		s.add("profile")
	case "node", "node_agent":
		s.add("nodes")
		if id == "cloud" {
			s.add("cloud_setup")
		}
	case "session":
		if id == "" {
			return false
		}
		s.addSession(id)
	case "message":
		if session == "" {
			return false
		}
		s.addSession(session)
		s.messageIDs[session] = append(s.messageIDs[session], id)
	case "attachment":
		s.add("nodes") // Cloud storage includes retained attachments.
		if session != "" {
			s.addSession(session)
		}
	case "workspace":
		if kind != "cloud_storage.updated" {
			return false
		}
		s.add("nodes")
	case "bot", "project", "project_group":
		// Read-only connector bindings also derive validity from these
		// member/project/group relationships.
		s.add("bots", "projects", "groups")
	case "skill":
		s.add("skills", "bots", "workers", "nodes")
	case "collaboration":
		s.add("collaborations")
	case "worker":
		s.add("workers")
	case "item", "task", "task_projection":
		s.add("projects")
	case "connector":
		s.add("bots")
	case "schedule":
		s.add("schedules")
	case "notification":
		s.add("notifications")
	default:
		return false // A new/unrecognized domain must not silently lose state.
	}
	return true
}

func readWorkspaceChanges(ctx context.Context, t *sql.Tx, before, after workspaceCursor, selection *workspaceSelection) bool {
	rows, err := t.QueryContext(ctx, `SELECT type,CASE WHEN task_projection THEN 'task_projection' ELSE resource_type END,resource_id,COALESCE(delta_session_id,''),
		CASE WHEN resource_type='task' THEN ARRAY(
			SELECT d.session_id || '/' || d.id FROM decisions d JOIN items i ON (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch)
			WHERE d.user_id=e.user_id AND d.task_id=e.resource_id AND d.kind='item-decision' AND d.status='pending'
		) END FROM event_outbox e
		WHERE user_id=$1 AND type <> 'token_usage.updated' AND transaction_id >= pg_snapshot_xmin($2::pg_snapshot)
		AND transaction_id < pg_snapshot_xmax($3::pg_snapshot)
		AND NOT pg_visible_in_snapshot(transaction_id,$2::pg_snapshot)
		AND pg_visible_in_snapshot(transaction_id,$3::pg_snapshot) LIMIT $4`, after.User, before.Snapshot, after.Snapshot, workspaceDeltaLimit+1)
	must(err)
	defer rows.Close()
	count := 0
	for rows.Next() {
		var kind, resource, id, session string
		var cardSessions pq.StringArray
		must(rows.Scan(&kind, &resource, &id, &session, &cardSessions))
		count++
		if count > workspaceDeltaLimit || !selection.apply(kind, resource, id, session) {
			return false
		}
		// Pending owner cards project the current task text and version.
		for _, card := range cardSessions {
			sid, mid, _ := strings.Cut(card, "/")
			selection.addSession(sid)
			selection.messageIDs[sid] = append(selection.messageIDs[sid], mid)
		}
	}
	must(rows.Err())
	return true
}

func (a *app) workspaceDelta(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	query := r.URL.Query()
	selection := newWorkspaceSelection()
	selection.limit = messageLimit(r)
	if history := query.Get("history_id"); history != "" && selection.limit > 0 {
		selection.historyID = safeID(history)
		selection.addSession(history)
	}
	// Force ephemeral projections after notification reconnect/foreground or
	// when a browser presence event has no corresponding committed journal row.
	for _, domain := range strings.Split(query.Get("domains"), ",") {
		if domain == "" {
			continue
		}
		// Older clients may still force a connector refresh. The only
		// connector projection now belongs to its Pai.
		if domain == "connectors" {
			domain = "bots"
		}
		known := false
		for _, candidate := range workspaceDomains {
			known = known || domain == candidate
		}
		require(known, 400, "unknown workspace domain")
		selection.add(domain)
	}
	if forced := query.Get("session_ids"); forced != "" {
		ids := strings.Split(forced, ",")
		require(len(ids) <= workspaceDeltaLimit, 400, "too many workspace sessions")
		for _, id := range ids {
			selection.addSession(safeID(id))
		}
	}
	response := map[string]any{"resync_required": true}
	var valid bool
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		current := workspaceCursorAt(ctx, t, p.UserID)
		prior, ok := decodeWorkspaceCursor(query.Get("since"), current)
		if !ok || !readWorkspaceChanges(ctx, t, prior, current, &selection) {
			return
		}
		valid = true
		response = map[string]any{"cursor": current.encode(), "resync_required": false}
		a.readWorkspaceDomains(ctx, t, p, selection, response)
	})
	if valid && selection.domains["nodes"] {
		response["nodes"] = a.nodeProjection(ctx, p, "")
	}
	jsonOut(w, http.StatusOK, response)
}

// Prune by a saved visibility checkpoint older than any accepted cursor, not
// by event creation time (a long transaction can commit much later). No
// business transaction locks or event delivery dependencies are introduced.
func pruneWorkspaceChanges(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	var checkpoint string
	var due bool
	if err = t.QueryRowContext(ctx, `SELECT checkpoint::text,checkpoint_at <= clock_timestamp()-interval '30 minutes' FROM workspace_sync_meta WHERE singleton FOR UPDATE`).Scan(&checkpoint, &due); err != nil {
		return err
	}
	if due {
		if _, err = t.ExecContext(ctx, "DELETE FROM token_usage WHERE occurred_at < now() - interval '90 days'"); err != nil {
			return err
		}
		if _, err = t.ExecContext(ctx, `DELETE FROM event_outbox WHERE payload IS NULL AND transaction_id < pg_snapshot_xmax($1::pg_snapshot) AND pg_visible_in_snapshot(transaction_id,$1::pg_snapshot)`, checkpoint); err != nil {
			return err
		}
		if _, err = t.ExecContext(ctx, `UPDATE workspace_sync_meta SET checkpoint=pg_current_snapshot(),checkpoint_at=clock_timestamp() WHERE singleton`); err != nil {
			return err
		}
	}
	return t.Commit()
}

func (a *app) runWorkspaceChangePruning(ctx context.Context) {
	ticker := time.NewTicker(workspaceCheckpointInterval)
	defer ticker.Stop()
	for {
		work, cancel := context.WithTimeout(ctx, time.Minute)
		err := pruneWorkspaceChanges(work, a.db)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Print("workspace change log pruning deferred")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

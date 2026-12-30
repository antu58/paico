package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/antu58/paico/packages/canvas"
)

type canvasSpec struct {
	Schema   int      `json:"schema"`
	Kind     string   `json:"kind"`
	Complete bool     `json:"complete"`
	Mode     string   `json:"mode"`
	Assets   []string `json:"assets"`
}

type canvasEdit struct {
	Message string          `json:"message_id"`
	Version int             `json:"version"`
	Base    int64           `json:"base_rev"`
	Edit    string          `json:"edit_id"`
	State   json.RawMessage `json:"state"`
}
type canvasAck struct {
	Message string `json:"message_id"`
	Version int    `json:"version"`
	Edit    string `json:"edit_id"`
	Rev     int64  `json:"state_rev"`
}

var editID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func chatBody(w http.ResponseWriter, r *http.Request) input {
	limit, status := int64(2<<20), 400
	if r.Method == "PUT" {
		limit, status = 16<<10, 422
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	require(err == nil, 413, "TOO_LARGE: request limit")
	i := canvas.Object(b)
	argument(i != nil, status, argInvalidObject, "invalid JSON object")
	return i
}

func parseCanvasEdit(i input, mid string, version int) canvasEdit {
	e := canvasEdit{Message: mid, Version: version}
	require(len(i["state"]) <= 4096, 413, "TOO_LARGE: canvas state")
	require(len(i) == 3 && i["base_rev"] != nil && string(i["base_rev"]) != "null" && json.Unmarshal(i["base_rev"], &e.Base) == nil && e.Base >= 0 && e.Base <= 1<<53-1 && editID.MatchString(i.raw("edit_id")), 422, "invalid canvas edit")
	e.Edit = i.raw("edit_id")
	e.State = json.RawMessage(canvas.State(i["state"]))
	require(len(e.State) > 0, 422, "invalid canvas state")
	return e
}

func parseCanvasBatch(raw json.RawMessage) []canvasEdit {
	var batch []json.RawMessage
	require(len(raw) <= 48<<10, 413, "TOO_LARGE: canvas batch")
	require(json.Unmarshal(raw, &batch) == nil && len(batch) > 0 && len(batch) <= 3, 422, "invalid canvas batch")
	edits := make([]canvasEdit, len(batch))
	seen := map[string]bool{}
	for n, b := range batch {
		i := input(canvas.Object(b))
		mid := i.raw("message_id")
		var version int
		argument(validID.MatchString(mid) && !seen[mid] && json.Unmarshal(i["version"], &version) == nil && version >= 1 && version <= 50, 422, argInvalidReference, "invalid canvas reference")
		seen[mid] = true
		delete(i, "message_id")
		delete(i, "version")
		edits[n] = parseCanvasEdit(i, mid, version)
	}
	return edits
}

func canvasResource(ctx context.Context, q querier, p actor, mid string, v int) resourceRecord {
	rec := loadResource(ctx, q, p, mid)
	require(rec.Card.Kind == "artifact" && v > 0 && v <= len(rec.Card.Versions), 404, "NOT_FOUND: version not found")
	require(v == len(rec.Card.Versions), 409, "CONFLICT: stale version")
	ver := rec.Card.Versions[v-1]
	require(ver.Version == v && ver.MIME == "text/html" && ver.Canvas != nil, 403, "ACCESS_REVOKED: no canvas grant")
	return rec
}

// Both paths hold userLock. The first writer stores the snapshot. A late PUT
// can confirm its original revision but cannot make that revision current.
func (a *app) applyCanvas(ctx context.Context, t *sql.Tx, p actor, session string, e canvasEdit) canvasAck {
	rec := canvasResource(ctx, t, p, e.Message, e.Version)
	deliver := session != ""
	require((!deliver || rec.Session == session) && rec.Card.Versions[e.Version-1].Canvas.Mode == "isolated", 403, "ACCESS_REVOKED: read-only or foreign canvas")
	var current int64
	err := t.QueryRowContext(ctx, `SELECT coalesce((SELECT max(state_rev) FROM canvas_edits WHERE user_id=$1 AND message_id=$2 AND version=$3),0)
	 FROM artifact_versions WHERE user_id=$1 AND message_id=$2 AND version=$3`, p.UserID, e.Message, e.Version).Scan(&current)
	require(err != sql.ErrNoRows, 410, "canvas removed")
	must(err)
	ack := canvasAck{e.Message, e.Version, e.Edit, 0}
	var state string
	var delivered, recent bool
	err = t.QueryRowContext(ctx, `SELECT state_rev,state,delivered,saved_at>=clock_timestamp()-interval '10 minutes' FROM canvas_edits
	 WHERE user_id=$1 AND message_id=$2 AND version=$3 AND edit_id=$4`, p.UserID, e.Message, e.Version, e.Edit).Scan(&ack.Rev, &state, &delivered, &recent)
	if err == sql.ErrNoRows {
		require(e.Base == current, 409, "CONFLICT: stale canvas revision")
		if mask := a.sourceMask(ctx, t, p.UserID); mask != nil {
			require(string(mask.json(e.State)) == string(mustJSON(e.State)), 422, "private canvas data")
		}
		ack.Rev = current + 1
		exec(ctx, t, `INSERT INTO canvas_edits(user_id,session_id,message_id,version,edit_id,state_rev,state,delivered) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, p.UserID, rec.Session, e.Message, e.Version, e.Edit, ack.Rev, string(e.State), deliver)
	} else {
		must(err)
		require(state == string(e.State) && (e.Base == ack.Rev || e.Base == ack.Rev-1), 409, "CONFLICT: canvas edit mismatch")
		if !deliver {
			return ack
		}
		require(recent && current == ack.Rev && !delivered, 409, "CONFLICT: canvas edit no longer pending")
		changed(ctx, t, `UPDATE canvas_edits SET delivered=true WHERE user_id=$1 AND message_id=$2 AND version=$3 AND state_rev=$4`, p.UserID, e.Message, e.Version, ack.Rev)
	}
	exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('canvas.updated',$1,'canvas',$2,$3)`, p.UserID, e.Message, string(mustJSON(map[string]any{"session_id": rec.Session, "message_id": e.Message, "version": e.Version})))
	return ack
}

func (a *app) canvas(w http.ResponseWriter, r *http.Request) {
	resourceSecurity(w.Header())
	a.requireOwner(r)
	ctx, p, mid := r.Context(), who(r), safeID(r.PathValue("id"))
	v, err := strconv.Atoi(r.PathValue("version"))
	require(err == nil && v > 0 && v <= 50, 404, "NOT_FOUND: version not found")
	if r.Method == "PUT" {
		require(!r.URL.Query().Has("reply_id"), 403, "ACCESS_REVOKED: replies are read-only")
		e := parseCanvasEdit(chatBody(w, r), mid, v)
		var ack canvasAck
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			ack = a.applyCanvas(ctx, t, p, "", e)
		})
		jsonOut(w, 200, ack)
		return
	}
	rec := canvasResource(ctx, a.db, p, mid, v)
	ver := rec.Card.Versions[v-1]
	if ids, scoped := r.URL.Query()["reply_id"]; scoped {
		require(len(ids) == 1, 400, "invalid reply ID")
		// A delegated standalone work runs in the viewing answer's scope.
		// No edit, source session or other version is delegated.
		require(ver.Canvas.Mode == "standalone", 403, "ACCESS_REVOKED: read-only work required")
		err := a.db.QueryRowContext(ctx, `SELECT s.id FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
          JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
          WHERE s.user_id=$1 AND m.id=$2 AND m.role='assistant' AND m.status='sent' AND NOT m.interrupted
          AND s.activated_at IS NOT NULL AND s.deleting_at IS NULL AND b.deleting_at IS NULL AND b.deleted_at IS NULL
          AND m.queue_input->'resource_refs'->>$3=$4 AND `+workbenchSession, p.UserID, safeID(ids[0]), mid, strconv.Itoa(v)).Scan(&rec.Session)
		require(err != sql.ErrNoRows, 403, "ACCESS_REVOKED: reply scope")
		must(err)
	}
	var body string
	err = a.db.QueryRowContext(ctx, `SELECT body FROM artifact_versions WHERE user_id=$1 AND message_id=$2 AND version=$3`, p.UserID, mid, v).Scan(&body)
	require(err != sql.ErrNoRows, 410, "canvas removed")
	must(err)
	var surface []canvas.Block
	if ver.Canvas.Mode == "standalone" {
		require(ver.Canvas.Kind == "html" && len(ver.Canvas.Assets) == 0 && canvas.Standalone(body), 410, "invalid HTML")
		surface = []canvas.Block{}
	} else {
		surface = canvas.Compile(body, ver.Canvas.Mode, ver.Canvas.Assets)
	}
	require(surface != nil && int64(len(body)) == ver.Size, 410, "invalid canvas")
	assets := a.canvasAssets(ctx, p, rec.Session, ver.Canvas.Assets)
	var savedAt *time.Time
	var state, edit string
	var rev, delivered int64
	err = a.db.QueryRowContext(ctx, `SELECT e.state,e.edit_id,e.state_rev,e.saved_at,coalesce((SELECT max(state_rev) FROM canvas_edits WHERE user_id=$1 AND message_id=$2 AND version=$3 AND delivered),0)
	 FROM canvas_edits e WHERE user_id=$1 AND message_id=$2 AND version=$3 ORDER BY state_rev DESC LIMIT 1`, p.UserID, mid, v).Scan(&state, &edit, &rev, &savedAt, &delivered)
	if err == sql.ErrNoRows {
		state = "{}"
	} else {
		must(err)
	}
	require(time.Now().Before(p.Expires) && exists(ctx, a.db, `SELECT`+resourceScope+` AND m.queue_input#>>'{resource_card,rev}'=$4`, p.UserID, p.Subject, mid, strconv.Itoa(rec.Card.Rev)), 403, "ACCESS_REVOKED: canvas changed")
	expires := time.Now().Add(5 * time.Minute)
	if p.Expires.Before(expires) {
		expires = p.Expires
	}
	reply := map[string]any{
		"schema": 1, "owner": p.UserID, "session_id": rec.Session, "message_id": mid, "version": v,
		"mode": ver.Canvas.Mode, "expires_at": expires, "sha256": digest(body), "size_bytes": ver.Size,
		"assets": assets, "surface": surface, "state": json.RawMessage(state),
		"state_rev": rev, "edit_id": edit, "saved_at": savedAt, "delivered_rev": delivered,
	}
	if ver.Canvas.Mode == "standalone" {
		reply["html"] = body
	}
	jsonOut(w, 200, reply)
}

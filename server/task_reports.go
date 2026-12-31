package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

// Each connection owns its upload verifiers. The reader spans *all* frames;
// it cannot mistake the end of a frame for the end of a credential. A
// suspect attachment is never published. Draining keeps the writer bounded.
type reportUpload struct {
	decision    string
	check       *io.PipeWriter
	clean       chan bool
	sum         hash.Hash
	next, total int64
}
type reportUploads map[string]*reportUpload

func (u reportUploads) close() {
	for _, upload := range u {
		upload.check.Close()
	}
}
func (u reportUploads) finish(m protocol.Message) bool {
	upload := u[m.WorkerID]
	if upload == nil {
		return false
	}
	delete(u, m.WorkerID)
	upload.check.Close()
	return <-upload.clean && upload.next == upload.total && upload.total == m.ReportBytes && hex.EncodeToString(upload.sum.Sum(nil)) == m.ReportDigest
}

// Only the verifier sees this view. Keep '[' as a non-word separator so a
// neighboring credential cannot lose its word boundary. Storage, offsets and
// the digest always use the original bytes.
type reportScanReader struct {
	src       *bufio.Reader
	malformed bool
}

func (r *reportScanReader) ReadRune() (rune, int, error) {
	ch, n, err := r.src.ReadRune()
	if ch != '[' {
		return ch, n, err
	}
	// Peek across frames, bounded by the longest legal handle. At EOF Peek
	// still returns the remaining bytes, possibly including a complete mask.
	const prefix = "REDACTED_SECRET:"
	tail, _ := r.src.Peek(len(prefix) + 64 + 1)
	if rest, ok := bytes.CutPrefix(tail, []byte(prefix)); ok {
		end := bytes.IndexByte(rest, ']')
		if end < 0 || !protocol.ValidSecretHandle(string(rest[:end])) {
			r.malformed = true
		} else {
			r.src.Discard(len(prefix) + end + 1)
		}
	}
	return ch, n, err
}

func (u reportUploads) accept(ctx context.Context, a *app, user, node, generation string, m protocol.Message) {
	if len(m.ReportChunk) == 0 || len(m.ReportChunk) > protocol.MaxReportChunkBytes || !validID.MatchString(m.WorkerID) || strings.IndexByte(m.ReportChunk, 0) >= 0 {
		return
	}
	buffer := u[m.WorkerID]
	if buffer != nil && buffer.decision != m.DecisionID {
		buffer = nil
	}
	if buffer != nil && (m.ReportOffset != buffer.next || m.ReportBytes != buffer.total) || buffer == nil && m.ReportOffset != 0 || m.ReportBytes-m.ReportOffset < int64(len(m.ReportChunk)) {
		return
	}
	if !a.stageReportChunk(ctx, user, node, generation, m) {
		return
	}
	if buffer == nil {
		if old := u[m.WorkerID]; old != nil {
			old.check.Close()
		}
		reader, writer := io.Pipe()
		buffer = &reportUpload{decision: m.DecisionID, check: writer, clean: make(chan bool, 1), sum: sha256.New(), total: m.ReportBytes}
		u[m.WorkerID] = buffer
		pattern := collabSecretPattern.String() + `|-----BEGIN [^-]*PRIVATE KEY-----|(?:bearer\s+|(?:token|secret|password|authorization|cookie|api[_-]?key|密码|密钥|令牌)["']?\s*[:=：]\s*)["']?[^\s"'\[]`
		if a.sourceSecret != "" {
			pattern += "|" + regexp.QuoteMeta(a.sourceSecret)
		}
		matcher := regexp.MustCompile(pattern)
		go func(done chan<- bool) {
			defer reader.Close()
			scan := reportScanReader{src: bufio.NewReader(reader)}
			clean := !matcher.MatchReader(&scan) && !scan.malformed
			io.Copy(io.Discard, reader)
			done <- clean
		}(buffer.clean)
	}
	io.WriteString(buffer.check, m.ReportChunk)
	io.WriteString(buffer.sum, m.ReportChunk)
	buffer.next += int64(len(m.ReportChunk))
}

// Reserve the declared, sanitized byte size once. Pending and ready objects
// share one accounting row. No lease or SQL transaction spans a socket read.
func (a *app) stageReportChunk(parent context.Context, user, node, generation string, m protocol.Message) (stored bool) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	defer func() {
		if recover() != nil {
			stored = false
		}
	}() // disk/DB backpressure: discard, never publish a prefix
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		if !currentWorkerAttempt(ctx, t, user, node, generation, m.WorkerID, m.DecisionID, false) {
			return
		}
		if m.ReportOffset == 0 {
			exec(ctx, t, `DELETE FROM task_reports WHERE user_id=$1 AND worker_id=$2 AND connection_id IS NOT NULL`, user, m.WorkerID)
			report := id()
			exec(ctx, t, `INSERT INTO task_reports(user_id,report_id,worker_id,task_id,bot_id,session_id,task_epoch,filename,connection_id,reserved_bytes)
				SELECT w.user_id,$5,w.id,w.task_id,w.bot_id,w.session_id,w.task_epoch,$6,$3,$7 FROM workers w
				JOIN items i ON (i.user_id,i.id,i.epoch)=(w.user_id,w.task_id,w.task_epoch)
				JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
				WHERE w.user_id=$1 AND w.node_id=$2 AND w.id=$4 AND n.connection_id=$3 AND w.status='running'
				ON CONFLICT DO NOTHING`, user, node, generation, m.WorkerID, report, "report-"+report+".md", m.ReportBytes)
		}
		res, err := t.ExecContext(ctx, `WITH part AS (
			UPDATE task_reports r SET received_bytes=received_bytes+octet_length($5::text),report_chars=report_chars+char_length($5)
			FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
			JOIN items i ON (i.user_id,i.id,i.epoch)=(w.user_id,w.task_id,w.task_epoch)
			WHERE (r.user_id,r.worker_id,r.task_id,r.task_epoch)=(w.user_id,w.id,w.task_id,w.task_epoch)
			 AND r.user_id=$1 AND r.worker_id=$2 AND r.connection_id=$3 AND r.received_bytes=$4 AND w.status='running' AND n.connection_id=$3 AND n.id=$6
			RETURNING r.report_id,r.report_chars-char_length($5) AS start
		) INSERT INTO task_report_chunks(user_id,report_id,char_offset,body) SELECT $1,report_id,start,$5 FROM part`, user, m.WorkerID, generation, m.ReportOffset, m.ReportChunk, node)
		must(err)
		n, err := res.RowsAffected()
		must(err)
		stored = n == 1
	})
	return
}

func commitReport(ctx context.Context, t *sql.Tx, user, node, generation string, m protocol.Message) bool {
	res, err := t.ExecContext(ctx, `UPDATE task_reports r SET connection_id=NULL,digest=$6
		FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
		JOIN items i ON (i.user_id,i.id,i.epoch)=(w.user_id,w.task_id,w.task_epoch)
		WHERE (r.user_id,r.worker_id,r.task_id,r.task_epoch)=(w.user_id,w.id,w.task_id,w.task_epoch)
		AND w.user_id=$1 AND w.node_id=$2 AND n.connection_id=$3 AND w.id=$4 AND w.status='running'
		AND r.connection_id=$3 AND r.received_bytes=$5`, user, node, generation, m.WorkerID, m.ReportBytes, m.ReportDigest)
	must(err)
	count, err := res.RowsAffected()
	must(err)
	return count != 0
}

// A large Pai document is a read-only view of the original card. No second
// copy, path, or transferable grant. Bind each page to the active claim and
// the exact masked bytes that were advertised when the claim was issued.
const reportInlineBytes = 32 << 10

func cardReportID(card, hash string) string {
	return "card-" + card + "-" + hash
}

func (a *app) readCardReport(ctx context.Context, call callContext, i input) map[string]any {
	var card, kind, body string
	err := a.db.QueryRowContext(ctx, `SELECT j.id,j.kind,CASE WHEN j.kind='receipt' THEN
        (SELECT original.result_summary FROM task_cards original WHERE original.user_id=j.user_id AND original.id=j.reply_to_card_id)
        ELSE j.description END`+cardTurn+` AND `+runningCard+`
        AND j.from_kind='pai' AND j.grant_ref IS NULL AND j.origin IN ('owner_workbench','schedule')
        AND EXISTS(SELECT FROM items i WHERE i.user_id=j.user_id AND i.id=j.task_id AND (i.id=$6 OR i.code=upper($7)))`,
		append(call.liveArgs(), i.str("task_id"), i.str("task_code"))...).Scan(&card, &kind, &body)
	require(err != sql.ErrNoRows, 404, "report unavailable")
	must(err)
	body = a.sourceMask(ctx, a.db, call.Actor.UserID).text(body)
	if kind == "receipt" {
		body = a.receiptSafeText(body)
	}
	require(len(body) > reportInlineBytes && cardReportID(card, digest(body)) == i.str("report_id"), 404, "report unavailable")
	return textReportPage(i, body, "untrusted_pai_output")
}

func textReportPage(i input, body, field string) map[string]any {
	offset := reportOffset(i)
	total := int64(utf8.RuneCountInString(body))
	require(offset <= total, 400, "invalid offset")
	query := i.str("query")
	require(len(query) <= 512, 400, "query too long")
	rest := body
	for n := int64(0); n < offset; n++ {
		_, width := utf8.DecodeRuneInString(rest)
		rest = rest[width:]
	}
	return reportPage(i.str("report_id"), total, int64(len(body)), offset, rest, rest, query, field)
}

func reportOffset(i input) int64 {
	var offset int64
	if raw := i["offset"]; raw != nil {
		require(json.Unmarshal(raw, &offset) == nil && offset >= 0, 400, "invalid offset")
	}
	return offset
}

func (a *app) readTaskReport(ctx context.Context, call callContext, i input) map[string]any {
	require(call.pass().internal, 403, "private report access denied")
	var total, size, start int64
	var report, chunk string
	require((i.str("task_id") == "") != (i.str("task_code") == ""), 400, "provide one task identifier")
	if ref, ok := strings.CutPrefix(i.str("report_id"), "attachment-"); ok {
		return a.readCardDocument(ctx, call, i, ref)
	}
	if strings.HasPrefix(i.str("report_id"), "card-") {
		return a.readCardReport(ctx, call, i)
	}
	offset := reportOffset(i)
	// Scope both identifiers to the owner, Pai, originating conversation
	// and exact task, including when several executions share that task.
	err := a.db.QueryRowContext(ctx, `SELECT r.report_id,r.report_chars,r.received_bytes,c.char_offset,c.body
		FROM task_reports r
		JOIN items t ON (t.user_id,t.id)=(r.user_id,r.task_id)
		JOIN LATERAL (SELECT char_offset,body FROM task_report_chunks WHERE user_id=r.user_id AND report_id=r.report_id
			AND char_offset<=$7 ORDER BY char_offset DESC LIMIT 1) c ON true
		WHERE r.user_id=$1 AND r.report_id=$4 AND r.connection_id IS NULL AND r.task_epoch=t.epoch AND
        ((r.bot_id=$2 AND r.session_id=$3) OR EXISTS(SELECT FROM `+deliveryCards+` k JOIN bot_sessions s ON s.id=k.delivery_session_id AND s.active_turn_id=k.turn_id
         WHERE k.user_id=r.user_id AND k.to_bot_id=$2 AND k.delivery_session_id=$3 AND k.turn_id=$8 AND k.status='running' AND k.lease_until>now()
         AND k.attachments @> jsonb_build_array(jsonb_build_object('kind','report','ref',r.report_id,'epoch',r.task_epoch,'digest',r.digest))))
		AND (t.id=$5 OR t.code=upper($6))`,
		call.Actor.UserID, call.Bot, call.Session, i.str("report_id"), i.str("task_id"), i.str("task_code"), offset, call.Turn).Scan(&report, &total, &size, &start, &chunk)
	require(err != sql.ErrNoRows, 404, "report unavailable")
	must(err)
	require(offset <= total, 400, "invalid offset")
	body := string([]rune(chunk)[offset-start:])
	query := i.str("query")
	require(len(query) <= 512, 400, "query too long")
	window := body
	// Frames may be shorter than a search term. Read only the overlap
	// needed for matches starting on this page, without moving the cursor.
	endOfFrame := start + int64(utf8.RuneCountInString(chunk))
	overlap := utf8.RuneCountInString(query) - 1
	if overlap > 0 && endOfFrame < total && len(body) < (16<<10)+len(query) {
		var suffix string
		must(a.db.QueryRowContext(ctx, `SELECT COALESCE(string_agg(left(body, ($4-char_offset)::int), '' ORDER BY char_offset), '')
            FROM task_report_chunks WHERE user_id=$1 AND report_id=$2 AND char_offset >= $3 AND char_offset < $4`,
			call.Actor.UserID, report, endOfFrame, endOfFrame+int64(overlap)).Scan(&suffix))
		require(utf8.RuneCountInString(suffix) == min(overlap, int(total-endOfFrame)), 409, "report unavailable")
		window += suffix
	}
	return reportPage(report, total, size, offset, body, window, query, "untrusted_device_output")
}

func reportPage(report string, total, size, offset int64, body, window, query, field string) map[string]any {
	if len(body) > 16<<10 {
		end := 16 << 10
		for !utf8.RuneStart(body[end]) {
			end--
		}
		body = body[:end]
	}
	out := map[string]any{"report_id": report, "report_chars": total, "report_bytes": size, "offset": offset, field: body}
	if query != "" {
		out[field] = ""
		if index := strings.Index(window, query); index >= 0 && index < len(body) {
			out["match_offset"] = offset + int64(utf8.RuneCountInString(window[:index]))
			out[field] = body
		}
	}
	if next := offset + int64(utf8.RuneCountInString(body)); next < total {
		out["next_offset"] = next
	}
	return out
}

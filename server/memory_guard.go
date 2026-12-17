package main

import (
	"context"
	"regexp"
	"strings"
)

// High-confidence secrets and managed credential locations must never
// enter an index, topic, revision, backup, or projected project note.
var privateMemoryContent = regexp.MustCompile(`(?i)-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----|\b(?:AKIA|ASIA)[A-Z0-9]{16}\b|\bAIza[A-Za-z0-9_-]{35}\b|\b(?:sk|rk)_live_[A-Za-z0-9]{16,}|\b(?:postgres(?:ql)?|mysql|redis|https?)://[^\s/:@]+:[^\s/@]{6,}@|\b(?:github_pat_|xox[baprs]-|Bearer[ \t]+)[A-Za-z0-9_./+=-]{12,}|["']?\b(?:access[_-]?token|refresh[_-]?token|client[_-]?secret|api[_-]?key|token|password|passwd|secret|authorization|cookie)\b["']?\s*[:=]\s*["']?[^\s,"';{}；，。]{10,}|(?:^|[\s/\\])(?:\.ssh|\.gnupg|\.aws|\.kube|\.env(?:\.[^\s/\\]*)?|\.codex[/\\]auth\.json|\.claude[/\\]\.credentials\.json)(?:$|[\s/\\])|/data/(?:user-cli-homes|user-tool-homes|bot-workspaces)/`)

func (a *app) checkMemoryContent(s, token string) {
	require(!privateMemoryContent.MatchString(s) && !collabSecretPattern.MatchString(s) && a.runtimeLiteralsText(s, token) == s, 400, "记忆不能包含明文凭据或受管路径")
}

// Only a fresh first-party instruction naming the withdrawn fact can restore it.
// This test is deliberately narrower than the normal save evidence policy:
// summaries, assistant replies, receipts and implicit preferences don't qualify.
var restoreInstruction = regexp.MustCompile(`(?i)^(?:请)?(?:重新|再次)?(?:记住|记录|保存|锁定)|^(?:please +)?(?:remember|save|record|pin)\b`)
var lockInstruction = regexp.MustCompile(`(?i)^(?:请)?(?:锁定|永久锁定|禁止修改|不可修改)|^(?:please +)?(?:pin|lock)\b`)

func (s revisionStore) checkWithdrawals(entries []memoryEntry, source, ref string) {
	if len(entries) == 0 {
		return
	}
	// Check new material only. An unrelated patch must not invalidate text that
	// remains in its own current revision. The original evidence is read in the
	// publication transaction, not taken from model parameters.
	var instruction string
	if source == "owner_dialog" || source == "owner_pinned" {
		must(s.t.QueryRowContext(s.ctx, `SELECT coalesce((SELECT m.content FROM session_messages m
  JOIN bot_sessions b ON b.id=m.session_id AND b.user_id=$1 AND b.bot_id=$2 AND b.active_turn_id=m.turn_id
  WHERE m.id=$3 AND m.role='user' AND m.status IN ('sending','sent') AND NOT m.webhook_origin
  AND m.queue_input @> '{"owner_workbench":true}' AND NOT m.queue_input ? 'source'),'')`, s.user, s.bot, ref).Scan(&instruction))
	}
	instruction = strings.TrimSpace(instruction)
	if !restoreInstruction.MatchString(instruction) {
		instruction = ""
	} else {
		instruction = strings.Trim(restoreInstruction.ReplaceAllString(instruction, ""), " ：:，,。.!！")
	}
	require(!exists(s.ctx, s.t, `SELECT 1 FROM jsonb_array_elements($3::jsonb) a
 CROSS JOIN LATERAL (
    SELECT memory_keys(a->>'body') AS k
    UNION SELECT memory_keys(regexp_replace(line,'^#{1,6}[[:space:]]+',''))
      FROM regexp_split_to_table(a->>'body',chr(10)) line WHERE line ~ '^#{1,6}[[:space:]]'
 ) fingerprints
 JOIN memory_tombstones d ON d.user_id=$1 AND d.bot_id=$2 AND d.fingerprint=k
 WHERE a->>'entry_id'<>''
 AND NOT EXISTS (SELECT 1 FROM memory_revisions r WHERE r.user_id=$1 AND r.bot_id=$2
    AND r.entry_id=a->>'entry_id' AND r.revision=(a->>'revision')::bigint-1 AND k IN (SELECT memory_keys(r.body)))
 AND NOT EXISTS (SELECT 1 FROM session_messages m WHERE m.id=$4 AND m.created_at>d.withdrawn_at
    AND k IN (SELECT memory_keys($5)))`, s.user, s.bot, string(mustJSON(entries)), ref, instruction), 409, "MEMORY_WITHDRAWN: 已撤回，仅主人新的明确指示可重新记录")
}

// A restored pre-withdrawal Markdown backup must not bypass revision checks
// on the hot read path. Compare only personal lines, not managed projections.
func verifyWithdrawnIndex(ctx context.Context, q querier, user, bot string, idx personalIndex) {
	var expected string
	must(q.QueryRowContext(ctx, `SELECT CASE WHEN
      EXISTS(SELECT FROM memory_tombstones WHERE user_id=$1 AND bot_id=$2) AND
      EXISTS(SELECT FROM memory_revisions WHERE user_id=$1 AND bot_id=$2 AND topic='')
      THEN (SELECT encode(sha256(convert_to(coalesce(string_agg(body||chr(10),'' ORDER BY position),''),'UTF8')),'hex')
        FROM memory_revisions WHERE user_id=$1 AND bot_id=$2 AND topic='' AND status='current')
      ELSE '' END`, user, bot).Scan(&expected))
	require(expected == "" || expected == idx.personalDigest(), 409, "MEMORY_SNAPSHOT_CHANGED: 记忆快照与版本不一致")
}

func (s revisionStore) pinExisting(body, note, ref string) bool {
	rows := s.current("", body)
	at := -1
	for n, r := range rows {
		if factKey(r.Body) == factKey(note) {
			require(at < 0, 409, "匹配不唯一，请指定 id 和 rev")
			at = n
		}
	}
	if at < 0 || rows[at].Locked {
		return false
	}
	entry := rows[at]
	changed(s.ctx, s.t, `UPDATE memory_revisions SET status='superseded',retract_reason='pinned'
        WHERE user_id=$1 AND bot_id=$2 AND entry_id=$3 AND status='current'`, s.user, s.bot, entry.ID)
	entry.Revision++
	entry.Locked = true
	added := make([]memoryEntry, at+1)
	added[at] = entry
	s.insert(added, "owner_pinned", ref)
	return true
}

func (s revisionStore) withdraw(r memoryEntry, next string) {
	exec(s.ctx, s.t, `INSERT INTO memory_tombstones(user_id,bot_id,entry_id,revision,fingerprint)
 SELECT $1,$2,$3,$4,k FROM memory_keys($5) k WHERE k NOT IN (SELECT memory_keys($6))
 ON CONFLICT DO NOTHING`, s.user, s.bot, r.ID, r.Revision, r.Body, next)
}

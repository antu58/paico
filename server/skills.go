package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
	"github.com/lib/pq"
)

const maxSkill = 1 << 20

func (a *app) skillVersions(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	require(exists(ctx, a.db, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND (NOT builtin OR builtin_mountable)", p.UserID, key), 404, "skill not found")
	if version := r.PathValue("version"); version != "" {
		v, err := strconv.Atoi(version)
		require(err == nil && v > 0, 400, "invalid skill version")
		jsonOut(w, 200, one(ctx, a.db, "SELECT *,references_manifest AS references,jsonb_array_length(references_manifest) AS reference_count FROM skill_versions WHERE user_id=$1 AND skill_id=$2 AND version=$3", p.UserID, key, v))
		return
	}
	jsonOut(w, 200, many(ctx, a.db, "SELECT user_id,skill_id,version,content_hash,source_type,source_ref,created_at,references_manifest AS references,jsonb_array_length(references_manifest) AS reference_count FROM skill_versions WHERE user_id=$1 AND skill_id=$2 ORDER BY version DESC", p.UserID, key))
}

func (a *app) readSkillReference(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	rel := r.URL.Query().Get("path")
	require(skillRelativePath(rel), 400, "invalid skill file path")
	var body []byte
	tx(ctx, a.db, func(t *sql.Tx) {
		// Serialize the latest-version lookup and file read with edits and deletion.
		userLock(ctx, t, p.UserID)
		var version int
		var raw []byte
		err := t.QueryRowContext(ctx, `SELECT v.version,v.references_manifest FROM skill_versions v
			JOIN skills s ON (s.user_id,s.id)=(v.user_id,v.skill_id)
			WHERE s.user_id=$1 AND s.id=$2 AND s.deleted_at IS NULL AND (NOT s.builtin OR s.builtin_mountable)
			ORDER BY v.version DESC LIMIT 1`, p.UserID, key).Scan(&version, &raw)
		require(err != sql.ErrNoRows, 404, "skill not found")
		must(err)
		var manifest []protocol.SkillReference
		must(json.Unmarshal(raw, &manifest))
		body = a.skillReference(p.UserID, key, version, rel, manifest)
	})
	binary := !utf8.Valid(body)
	content := ""
	if !binary {
		content = string(body)
	}
	jsonOut(w, 200, map[string]any{"path": rel, "size": len(body), "content": content, "binary": binary})
}

func (a *app) skillReference(user, key string, version int, rel string, manifest []protocol.SkillReference) []byte {
	for _, ref := range manifest {
		if ref.Path == rel {
			dir := skillDirectoryPath(a.root, false, user, "skill-files", key, strconv.Itoa(version))
			return readSkillFiles(dir, []protocol.SkillReference{ref})[rel]
		}
	}
	fail(404, "skill file not found")
	return nil
}

// The issued index and every subsequent read share the same live mount scope.
const chatSkills = `
 FROM bot_skills bs JOIN skills s ON (s.user_id,s.id)=(bs.user_id,bs.skill_id)
 JOIN LATERAL (SELECT * FROM skill_versions WHERE user_id=s.user_id AND skill_id=s.id ORDER BY version DESC LIMIT 1) v ON true
 WHERE s.user_id=$1 AND bs.bot_id=$2 AND s.scope IN ('bot','both') AND s.deleted_at IS NULL
 AND NOT(s.builtin AND s.name='device-onboarding' AND NOT $3)`

const chatSkillIndex = `SELECT s.id AS skill_id,left(s.name,96) AS name,left(split_part(s.description,chr(10),1),120) AS description,
	v.version,v.content_hash,'skills.read' AS read_action` + chatSkills

// Even 32 maximum-length paths with six-byte JSON escapes fit alongside
// a 16 KiB body page in a 256 KiB frame.
const skillListLimit = 32

func skillPage[T any](items []T, offset int, result map[string]any) []T {
	require(offset >= 0 && offset <= len(items), 400, "invalid list offset")
	end := min(len(items), offset+skillListLimit)
	if end < len(items) {
		result["next_list_offset"] = end
	}
	return items[offset:end]
}

func (x *hostTurn) skillIndex(ctx context.Context, t *sql.Tx, result map[string]any, offset int) {
	c := x.call
	user, business := c.Actor.UserID, c.origin() == originBusinessEvent
	if x.skills == nil {
		index := many(ctx, t, chatSkillIndex+` ORDER BY s.id`, user, c.Bot, business)
		must(json.Unmarshal(index, &x.skills))
		if len(x.skills) <= skillListLimit {
			result["skills"] = index
			return
		}
	}
	// Stable page boundaries, current grants. Remounts and upgrades cannot
	// add new versions to an issued directory.
	page := skillPage(x.skills, offset, result)
	result["skills"] = many(ctx, t, chatSkillIndex+` AND (s.id,v.version) IN
		(SELECT skill_id,version FROM jsonb_to_recordset($4) AS issued(skill_id text,version int)) ORDER BY s.id`,
		user, c.Bot, business, mustJSON(page))
}

func (a *app) readChatSkill(ctx context.Context, c callContext, i input) map[string]any {
	user := c.Actor.UserID
	result := map[string]any{}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		require(c.host != nil && c.host.live(ctx, t), 403, "expired turn")
		offset := intField(i, "list_offset", 0)
		if i["skill_id"] == nil {
			scheduleFields(i, "list_offset")
			c.host.skillIndex(ctx, t, result, offset)
			return
		}
		key, version, rel := safeID(i.str("skill_id")), intField(i, "version", 0), i.str("path")
		require(rel == "" || rel == "SKILL.md" || skillRelativePath(rel), 400, "invalid skill file path")
		list := i["list_offset"] != nil
		if list {
			scheduleFields(i, "list_offset", "skill_id", "version")
		}
		issued := false
		for _, skill := range c.host.skills {
			if skill.ID == key && skill.Version == version {
				issued = true
				break
			}
		}
		require(issued, 403, "skill not available in this turn")
		var body, hash string
		var raw []byte
		err := t.QueryRowContext(ctx, `SELECT v.content,v.content_hash,v.references_manifest`+chatSkills+` AND s.id=$4 AND v.version=$5`, user, c.Bot, c.origin() == originBusinessEvent, key, version).Scan(&body, &hash, &raw)
		require(err != sql.ErrNoRows, 403, "skill no longer available")
		must(err)
		require(digest(body) == hash, 409, "skill integrity check failed")
		var refs []protocol.SkillReference
		must(json.Unmarshal(raw, &refs))
		field := "content"
		if rel != "" && rel != "SKILL.md" {
			data := a.skillReference(user, key, version, rel, refs)
			if utf8.Valid(data) {
				body = string(data)
			} else {
				body, field = base64.StdEncoding.EncodeToString(data), "content_base64"
			}
		}
		if !list {
			result = textReportPage(i, body, field)
			delete(result, "report_id")
		}
		if list || (rel == "" || rel == "SKILL.md") && result["offset"] == int64(0) && len(refs) > 0 {
			refs = skillPage(refs, offset, result)
			paths := make([]string, len(refs))
			for i, ref := range refs {
				paths[i] = ref.Path
			}
			result["references"] = paths
		}
	})
	return result
}

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, prefix := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32", "64:ff9b::/96", "2002::/16", "192.88.99.0/24", "168.63.129.16/32", "2001::/23", "3fff::/20"} {
		if netip.MustParsePrefix(prefix).Contains(ip) {
			return false
		}
	}
	return true
}
func publicAddresses(ctx context.Context, host string) ([]netip.Addr, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 || slices.ContainsFunc(ips, func(ip netip.Addr) bool { return !publicIP(ip) }) {
		return nil, &net.AddrError{Err: "non-public destination", Addr: host}
	}
	return ips, nil
}
func publicTransport() *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := publicAddresses(ctx, host)
		if err != nil {
			return nil, err
		}
		dial := net.Dialer{Timeout: 5 * time.Second}
		for _, ip := range ips {
			c, e := dial.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if e == nil {
				return c, nil
			}
			err = e
		}
		return nil, err
	}, TLSHandshakeTimeout: 5 * time.Second}
}
func fetchSkill(ctx context.Context, ref string) string {
	b := fetchSkillBytes(ctx, ref, maxSkill)
	require(!strings.ContainsRune(string(b), 0), 422, "invalid skill content")
	return string(b)
}

func fetchSkillBytes(ctx context.Context, ref string, limit int64) []byte {
	u, err := url.Parse(ref)
	require(err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && (u.Port() == "" || u.Port() == "443") && u.Fragment == "", 400, "public HTTPS URL required")
	transport := publicTransport()
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: 12 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", ref, nil)
	require(err == nil, 400, "invalid external URL")
	resp, err := client.Do(req)
	require(err == nil, 422, "external skill fetch failed")
	defer resp.Body.Close()
	require(resp.StatusCode == 200, 422, "external skill fetch did not return 200")
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	require(err == nil && int64(len(b)) <= limit && len(b) > 0, 422, "invalid or oversized skill content")
	return b
}
func skillContent(ctx context.Context, i input) (string, string, string) {
	ref := i.str("source_ref")
	body := i.raw("content")
	if ref != "" {
		require(body == "", 400, "provide content or external source_ref, not both")
		return fetchSkill(ctx, ref), "external", ref
	}
	require(body != "" && len(body) <= maxSkill && !strings.ContainsRune(body, 0), 400, "valid skill content required")
	return body, "manual", ""
}
func (a *app) createSkill(ctx context.Context, p actor, key string, i input) string {
	body, source, ref := skillContent(ctx, i)
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		if saved := toolIntent(ctx).lookup(ctx, t); saved != "" {
			key = saved
			return
		}
		exec(ctx, t, "INSERT INTO skills(user_id,id,name,description,scope,recommended_roles,tags) VALUES($1,$2,$3,$4,$5,$6,$7)", p.UserID, key, required(i.str("name")), i.raw("description"), i.def("scope", "both"), pq.Array(metadataList(i, "recommended_roles")), pq.Array(metadataList(i, "tags")))
		exec(ctx, t, "INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,source_ref,content) VALUES($1,$2,1,$3,$4,$5,$6)", p.UserID, key, digest(body), source, ref, body)
		toolIntent(ctx).save(ctx, t, key)
	})
	return key
}
func (a *app) updateSkill(ctx context.Context, p actor, key string, i input) {
	require(exists(ctx, a.db, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND NOT builtin", p.UserID, key), 404, "skill not found")
	var body, source, ref string
	_, hasBody := i["content"]
	_, hasRef := i["source_ref"]
	if hasBody || hasRef {
		body, source, ref = skillContent(ctx, i)
	}
	var retired int
	var cleanup func()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		retired, cleanup = a.updateSkillTx(ctx, t, p, key, i, body, source, ref, hasBody, hasRef)
	})
	a.finishSkillUpdate(p.UserID, key, retired, cleanup)
}

// The account lock is shared with mounting, proposal creation and confirmation.
func (a *app) updateSkillTx(ctx context.Context, t *sql.Tx, p actor, key string, i input, body, source, ref string, hasBody, hasRef bool) (retired int, cleanup func()) {
	require(exists(ctx, t, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND NOT builtin", p.UserID, key), 404, "skill not found")
	for _, f := range []string{"name", "description", "scope"} {
		if _, ok := i[f]; ok {
			val := i.raw(f)
			if f == "name" {
				val = required(val)
			}
			exec(ctx, t, "UPDATE skills SET "+f+"=$3 WHERE user_id=$1 AND id=$2", p.UserID, key, val)
		}
	}
	for _, f := range []string{"recommended_roles", "tags"} {
		if _, ok := i[f]; ok {
			exec(ctx, t, "UPDATE skills SET "+f+"=$3 WHERE user_id=$1 AND id=$2", p.UserID, key, pq.Array(metadataList(i, f)))
		}
	}
	if hasBody || hasRef {
		var raw []byte
		var oldSource, oldRef string
		must(t.QueryRowContext(ctx, "SELECT version,references_manifest,source_type,source_ref FROM skill_versions WHERE user_id=$1 AND skill_id=$2 ORDER BY version DESC LIMIT 1", p.UserID, key).Scan(&retired, &raw, &oldSource, &oldRef))
		var manifest []protocol.SkillReference
		must(json.Unmarshal(raw, &manifest))
		if oldSource == "recommended" && !hasRef {
			source, ref = oldSource, oldRef
		}
		if len(manifest) > 0 {
			parent := skillDirectory(a.root, p.UserID, "skill-files", key)
			files := readSkillFiles(skillDirectory(parent, strconv.Itoa(retired)), manifest)
			cleanup = replaceSkillFiles(t, parent, strconv.Itoa(retired+1), files)
		}
		exec(ctx, t, "INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,source_ref,content,references_manifest) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", p.UserID, key, retired+1, digest(body), source, ref, body, string(raw))
	}
	return
}
func (a *app) finishSkillUpdate(user, key string, retired int, cleanup func()) {
	if cleanup != nil {
		cleanup()
	}
	if retired > 0 {
		a.retireSkill(user, key, retired)
	}
}
func (a *app) removeSkill(w http.ResponseWriter, r *http.Request, key string) {
	p, ctx := who(r), r.Context()
	require(exists(ctx, a.db, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2 AND NOT builtin AND deleted_at IS NULL", p.UserID, key), 404, "skill not found")
	confirmed := r.URL.Query().Get("confirm") == "true"
	refs := []byte("[]")
	blocked := false
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		require(exists(ctx, t, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND NOT builtin", p.UserID, key), 404, "skill not found")
		refs = many(ctx, t, "SELECT b.id,b.name FROM bots b JOIN bot_skills bs ON (bs.user_id,bs.bot_id)=(b.user_id,b.id) WHERE bs.user_id=$1 AND bs.skill_id=$2", p.UserID, key)
		if string(refs) != "[]" && !confirmed {
			blocked = true
			return
		}
		exec(ctx, t, "DELETE FROM bot_skills WHERE user_id=$1 AND skill_id=$2", p.UserID, key)
		exec(ctx, t, "UPDATE skills SET deleted_at=now() WHERE user_id=$1 AND id=$2", p.UserID, key)
	})
	if blocked {
		jsonOut(w, 409, map[string]any{"error": "skill is mounted; retry with confirm=true", "bots": json.RawMessage(refs)})
		return
	}
	a.cleanupDeletedSkills(context.WithoutCancel(ctx), p.UserID)
	w.WriteHeader(204)
}

// A soft-deleted skill stays pinned until its last active Worker terminates.
// The user's transaction lock serializes this with dispatch, editing and
// downloads. Cleanup runs only after the tombstone has committed, so a
// crash after filesystem removal can safely retry the database reclamation.
func (a *app) collectDeletedSkills(ctx context.Context, t *sql.Tx, user string) []string {
	rows, err := t.QueryContext(ctx, `SELECT s.id FROM skills s
        WHERE s.user_id=$1 AND NOT s.builtin AND s.deleted_at IS NOT NULL AND s.retired_at IS NULL
        AND NOT EXISTS(SELECT 1 FROM worker_skills ws JOIN workers w ON (w.user_id,w.id)=(ws.user_id,ws.worker_id)
            WHERE (ws.user_id,ws.skill_id)=(s.user_id,s.id) AND w.status IN ('queued','running','waiting_user'))`, user)
	must(err)
	var ids []string
	for rows.Next() {
		var key string
		must(rows.Scan(&key))
		ids = append(ids, key)
	}
	err = rows.Err()
	rows.Close()
	must(err)
	for _, key := range ids {
		target := filepath.Join(skillDirectory(a.root, user, "skill-files"), key)
		info, err := os.Lstat(target)
		if err == nil {
			require(info.IsDir() && info.Mode()&os.ModeSymlink == 0, 409, "unsafe skill package")
			must(os.RemoveAll(target))
		} else if !os.IsNotExist(err) {
			must(err)
		}
		// Only terminal worker pins remain. Release their version FK before
		// reclaiming the immutable contents; retain the skill tombstone.
		exec(ctx, t, "DELETE FROM worker_skills WHERE user_id=$1 AND skill_id=$2", user, key)
		exec(ctx, t, "DELETE FROM skill_versions WHERE user_id=$1 AND skill_id=$2", user, key)
		exec(ctx, t, "UPDATE skills SET retired_at=now() WHERE user_id=$1 AND id=$2", user, key)
	}
	return ids
}
func (a *app) finishSkillRetirements(user string, retired []string) {
	for _, key := range retired {
		a.retireSkill(user, key, 0)
	}
}
func (a *app) cleanupDeletedSkills(ctx context.Context, user string) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("deleted skill cleanup failed: %T", v)
		}
	}()
	var retired []string
	tx(ctx, a.db, func(t *sql.Tx) { userLock(ctx, t, user); retired = a.collectDeletedSkills(ctx, t, user) })
	a.finishSkillRetirements(user, retired)
}
func (a *app) recoverDeletedSkills(ctx context.Context) {
	rows, err := a.db.QueryContext(ctx, "SELECT DISTINCT user_id FROM skills WHERE deleted_at IS NOT NULL AND retired_at IS NULL AND NOT builtin")
	must(err)
	var users []string
	for rows.Next() {
		var user string
		must(rows.Scan(&user))
		users = append(users, user)
	}
	err = rows.Err()
	rows.Close()
	must(err)
	for _, user := range users {
		a.cleanupDeletedSkills(ctx, user)
	}
}

func (a *app) botSkills(w http.ResponseWriter, r *http.Request) {
	p, ctx, bot := who(r), r.Context(), safeID(r.PathValue("id"))
	if r.Method == "GET" {
		require(a.botAccess(ctx, a.db, p, bot), 403, "Pai access denied")
		jsonOut(w, 200, many(ctx, a.db, skillSelect+" AND EXISTS(SELECT 1 FROM bot_skills bs WHERE bs.user_id=s.user_id AND bs.skill_id=s.id AND bs.bot_id=$2)"+skillSearch("$3"), p.UserID, bot, r.URL.Query().Get("query")))
		return
	}
	a.requireOwner(r)
	skill := r.PathValue("skill")
	if r.Method == "POST" {
		skill = readInput(w, r).str("skill_id")
	}
	a.setBotSkill(ctx, p, bot, safeID(skill), r.Method == "POST")
	w.WriteHeader(204)
}

func (a *app) setBotSkill(ctx context.Context, p actor, bot, skill string, mount bool) {
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		require(exists(ctx, t, "SELECT FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL", p.UserID, bot), 403, "Pai access denied")
		require(exists(ctx, t, "SELECT FROM skills WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND (NOT builtin OR builtin_mountable)", p.UserID, skill), 404, "skill not found")
		if mount {
			exec(ctx, t, "INSERT INTO bot_skills VALUES($1,$2,$3) ON CONFLICT DO NOTHING", p.UserID, bot, skill)
		} else {
			changed(ctx, t, "DELETE FROM bot_skills WHERE user_id=$1 AND bot_id=$2 AND skill_id=$3", p.UserID, bot, skill)
		}
	})
}

func (a *app) skillAction(ctx context.Context, c callContext, tool string, i input) (int, any) {
	p, bot := c.Actor, safeID(i.def("bot_id", c.Bot))
	switch tool {
	case "list_skills":
		require(a.botAccess(ctx, a.db, p, bot), 403, "Pai access denied")
		return 200, map[string]any{"items": many(ctx, a.db, `SELECT s.id AS skill_id,s.name,s.description,CASE s.scope WHEN 'bot' THEN 'pai' WHEN 'worker' THEN 'device' ELSE s.scope END AS scope,s.tags,s.builtin,s.recommended_skill_id,
          EXISTS(SELECT FROM bot_skills b WHERE (b.user_id,b.bot_id,b.skill_id)=(s.user_id,$2,s.id)) AS mounted
          FROM skills s WHERE s.user_id=$1 AND s.deleted_at IS NULL AND (NOT s.builtin OR s.builtin_mountable)`+skillSearch("$3")+" ORDER BY s.name,s.id", p.UserID, bot, i.str("query"))}
	case "list_recommended_skills":
		return 200, map[string]any{"items": a.recommendedList(ctx, p.UserID, i.str("query"), "", false)}
	case "install_recommended_skill":
		result, status := a.copyRecommended(ctx, p, safeID(i.str("recommended_skill_id")), nil)
		var skill input
		must(json.Unmarshal(result, &skill))
		return status, map[string]string{"skill_id": skill.str("skill_id")}
	case "mount_skill", "unmount_skill":
		key := safeID(i.str("skill_id"))
		a.setBotSkill(ctx, p, bot, key, tool == "mount_skill")
		return 200, map[string]any{"pai_id": bot, "skill_id": key, "mounted": tool == "mount_skill"}
	}
	texts := []string{i.str("name"), i.raw("description"), i.raw("content"), i.str("source_ref")}
	for _, field := range []string{"tags", "recommended_roles"} {
		texts = append(texts, metadataList(i, field)...)
	}
	for _, text := range texts {
		require(a.safeMemoryContent(text), 400, "记忆不能包含明文凭据或受管路径")
	}
	a.checkSourceText(ctx, a.db, p.UserID, texts...)
	if tool == "create_skill" {
		return 201, map[string]string{"skill_id": a.createSkill(ctx, p, id(), i)}
	}
	key := safeID(i.str("skill_id"))
	a.updateSkill(ctx, p, key, i)
	return 200, map[string]string{"skill_id": key}
}

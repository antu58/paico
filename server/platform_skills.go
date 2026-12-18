package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/internal/region"
	"github.com/lib/pq"
)

const maxSkillFiles = 128
const maxSkillPackage = 12 << 20

type skillFileInput struct {
	Path          string `json:"path"`
	Content       string `json:"content"`
	ContentBase64 string `json:"content_base64"`
	Delete        bool   `json:"delete"`
}

var platformSlug = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,95}$")

func skillRelativePath(p string) bool {
	return protocol.ValidSkillReferencePath(p)
}

func skillFileManifest(files map[string][]byte) []protocol.SkillReference {
	require(len(files) <= maxSkillFiles, 400, "too many skill files")
	out := make([]protocol.SkillReference, 0, len(files))
	var total int
	for name, body := range files {
		require(skillRelativePath(name), 400, "invalid skill file path")
		total += len(body)
		require(total <= maxSkillPackage && len(body) <= maxSkill, 400, "skill files too large")
		out = append(out, protocol.SkillReference{Path: name, Size: int64(len(body)), Hash: digest(string(body))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	for i, item := range out {
		for _, other := range out[i+1:] {
			require(!strings.EqualFold(item.Path, other.Path) && !strings.HasPrefix(strings.ToLower(other.Path), strings.ToLower(item.Path)+"/") && !strings.HasPrefix(strings.ToLower(item.Path), strings.ToLower(other.Path)+"/"), 400, "conflicting skill file paths")
		}
	}
	return out
}

func skillFilesInput(i input, files map[string][]byte) map[string][]byte {
	if files == nil {
		files = map[string][]byte{}
	}
	if boolField(i, "replace_files", false) {
		files = map[string][]byte{}
	}
	if raw, ok := i["delete_paths"]; ok {
		var paths []string
		require(json.Unmarshal(raw, &paths) == nil && len(paths) <= maxSkillFiles, 400, "invalid deleted file paths")
		for _, p := range paths {
			require(skillRelativePath(p), 400, "invalid skill file path")
			delete(files, p)
		}
	}
	if raw, ok := i["files"]; ok {
		var items []skillFileInput
		require(json.Unmarshal(raw, &items) == nil && len(items) <= maxSkillFiles, 400, "invalid skill files")
		seen := map[string]bool{}
		for _, item := range items {
			require(skillRelativePath(item.Path) && !seen[item.Path], 400, "invalid or duplicate skill file path")
			seen[item.Path] = true
			if item.Delete {
				delete(files, item.Path)
				continue
			}
			body := []byte(item.Content)
			if item.ContentBase64 != "" {
				require(item.Content == "", 400, "provide content or content_base64")
				var err error
				body, err = base64.StdEncoding.DecodeString(item.ContentBase64)
				require(err == nil, 400, "invalid base64 skill file")
			}
			files[item.Path] = body
		}
	}
	skillFileManifest(files)
	return files
}

func skillDirectory(root string, parts ...string) string {
	return skillDirectoryPath(root, true, parts...)
}

func skillDirectoryPath(root string, create bool, parts ...string) string {
	// All components outside a manifest are generated or validated IDs. Refuse
	// symlinked parents as well as using os.Root for contained file access.
	dir := root
	if create {
		must(os.MkdirAll(root, 0700))
	}
	for _, part := range parts {
		require(fs.ValidPath(part) && part != "." && !strings.Contains(part, "/"), 400, "invalid directory")
		dir = filepath.Join(dir, part)
		if create {
			if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				must(err)
			}
		}
		info, err := os.Lstat(dir)
		must(err)
		require(info.IsDir() && info.Mode()&os.ModeSymlink == 0, 409, "unsafe skill directory")
	}
	return dir
}

func readSkillFiles(dir string, manifest []protocol.SkillReference) map[string][]byte {
	files := map[string][]byte{}
	if len(manifest) == 0 {
		return files
	}
	require(len(manifest) <= maxSkillFiles, 500, "invalid stored skill manifest")
	root, err := os.OpenRoot(dir)
	must(err)
	defer root.Close()
	var total int64
	for _, ref := range manifest {
		require(skillRelativePath(ref.Path) && ref.Size >= 0 && ref.Size <= maxSkill, 500, "invalid stored skill manifest")
		total += ref.Size
		require(total <= maxSkillPackage, 500, "invalid stored skill manifest")
		parts := strings.Split(ref.Path, "/")
		for j := range parts {
			info, err := root.Lstat(strings.Join(parts[:j+1], "/"))
			must(err)
			require(info.Mode()&os.ModeSymlink == 0, 409, "unsafe skill file")
			if j == len(parts)-1 {
				require(info.Mode().IsRegular() && info.Size() == ref.Size, 409, "unsafe skill file")
			}
		}
		f, err := root.Open(ref.Path)
		must(err)
		b, err := io.ReadAll(io.LimitReader(f, maxSkill+1))
		_ = f.Close()
		must(err)
		require(int64(len(b)) == ref.Size && digest(string(b)) == ref.Hash, 409, "skill file integrity check failed")
		files[ref.Path] = b
	}
	skillFileManifest(files)
	return files
}

// Replace a complete package inside a transaction, restoring the previous
// package on rollback. Callers serialize platform edits and user copies.
func replaceSkillFiles(t *sql.Tx, parent, leaf string, files map[string][]byte) func() {
	target := filepath.Join(parent, leaf)
	stage, err := os.MkdirTemp(parent, ".skill-package-")
	must(err)
	defer os.RemoveAll(stage)
	root, err := os.OpenRoot(stage)
	must(err)
	func() {
		defer root.Close()
		for _, ref := range skillFileManifest(files) {
			if d := path.Dir(ref.Path); d != "." {
				must(root.MkdirAll(d, 0700))
			}
			must(root.WriteFile(ref.Path, files[ref.Path], 0600))
		}
	}()
	backup := ""
	if info, err := os.Lstat(target); err == nil {
		require(info.IsDir() && info.Mode()&os.ModeSymlink == 0, 409, "unsafe skill package")
		backup = filepath.Join(parent, ".previous-"+id())
		must(os.Rename(target, backup))
	} else {
		require(os.IsNotExist(err), 500, "cannot inspect skill package")
	}
	onTransactionRollback(t, func() {
		_ = os.RemoveAll(target)
		if backup != "" {
			_ = os.Rename(backup, target)
		}
	})
	must(os.Rename(stage, target))
	return func() {
		if backup != "" {
			_ = os.RemoveAll(backup)
		}
	}
}

func detachSkillFiles(t *sql.Tx, parent, leaf string) func() {
	target := filepath.Join(parent, leaf)
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		return func() {}
	}
	must(err)
	require(info.IsDir() && info.Mode()&os.ModeSymlink == 0, 409, "unsafe skill package")
	backup := filepath.Join(parent, ".removed-"+id())
	must(os.Rename(target, backup))
	onTransactionRollback(t, func() { _ = os.Rename(backup, target) })
	return func() { must(os.RemoveAll(backup)) }
}

type recommendedSkill struct {
	ID          string                    `json:"id"`
	Slug        string                    `json:"slug"`
	Name        string                    `json:"name"`
	Description string                    `json:"description"`
	Scope       string                    `json:"scope"`
	Tags        []string                  `json:"tags"`
	Roles       []string                  `json:"recommended_roles"`
	Content     string                    `json:"content"`
	References  []protocol.SkillReference `json:"references"`
}

const recommendedColumns = `r.id,r.slug,r.name,r.description,r.scope,r.tags,r.recommended_roles,r.content_hash,r.references_manifest AS references,jsonb_array_length(r.references_manifest) AS reference_count`
const installedRecommended = `COALESCE((SELECT s.id FROM skills s WHERE s.user_id=$1 AND NOT s.builtin AND s.deleted_at IS NULL AND s.recommended_skill_id=r.id ORDER BY s.id LIMIT 1),'')`

func (a *app) recommendedList(ctx context.Context, user, query, key string, detail bool) json.RawMessage {
	columns := recommendedColumns
	if detail {
		columns += ",r.content"
	}
	q := `SELECT z.*,z.installed_skill_id<>'' AS installed FROM (SELECT ` + columns + ", " + installedRecommended + ` AS installed_skill_id FROM recommended_skills r WHERE r.enabled AND ($2='' OR r.id=$2) AND ($3='' OR strpos(lower(concat_ws(' ',r.slug,r.name,r.description,array_to_string(r.tags,' '),array_to_string(r.recommended_roles,' '))),lower($3))>0) ORDER BY r.sort_order,r.name,r.slug) z`
	if detail {
		return one(ctx, a.db, q, user, key, query)
	}
	return many(ctx, a.db, q, user, key, query)
}

func (a *app) recommendedToolList(ctx context.Context, user, query string, publicOnly bool) any {
	if publicOnly {
		return many(ctx, a.db, "SELECT "+recommendedColumns+` FROM recommended_skills r WHERE r.enabled AND ($1='' OR strpos(lower(concat_ws(' ',r.slug,r.name,r.description,array_to_string(r.tags,' '),array_to_string(r.recommended_roles,' '))),lower($1))>0) ORDER BY r.sort_order,r.name,r.slug`, query)
	}
	// The authenticated planning tool needs a compact installation indicator.
	var items []struct {
		ID             string   `json:"id"`
		Slug           string   `json:"slug"`
		Name           string   `json:"name"`
		Description    string   `json:"description"`
		Tags           []string `json:"tags"`
		Roles          []string `json:"recommended_roles"`
		ReferenceCount int      `json:"reference_count"`
		Installed      bool     `json:"installed"`
	}
	must(json.Unmarshal(a.recommendedList(ctx, user, query, "", false), &items))
	return items
}

func (a *app) listRecommendedSkills(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	jsonOut(w, 200, a.recommendedList(r.Context(), who(r).UserID, r.URL.Query().Get("query"), "", false))
}
func (a *app) getRecommendedSkill(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	jsonOut(w, 200, a.recommendedList(r.Context(), who(r).UserID, "", safeID(r.PathValue("id")), true))
}
func (a *app) installRecommendedSkill(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	i := input{}
	if r.Body != http.NoBody && r.ContentLength != 0 {
		i = readInput(w, r)
	}
	defer a.quotaWriteLock(r.Context(), who(r).UserID)()
	result, status := a.copyRecommended(r.Context(), who(r), safeID(r.PathValue("id")), "", i, "")
	jsonOut(w, status, result)
}

func (a *app) copyRecommended(ctx context.Context, p actor, key, slug string, i input, bot string) (json.RawMessage, int) {
	a.platformSkillMu.Lock()
	defer a.platformSkillMu.Unlock()
	var newID string
	status := 201
	var result json.RawMessage
	var cleanup func()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		require(a.owner(ctx, t, p), 403, "owner access required")
		recheckWorkspaceTurn(ctx, t)
		var spec recommendedSkill
		must(json.Unmarshal(one(ctx, t, "SELECT "+recommendedColumns+",r.content FROM recommended_skills r WHERE enabled AND (($1<>'' AND id=$1) OR ($1='' AND slug=$2)) FOR SHARE", key, slug), &spec))
		if bot != "" {
			require(a.botAccess(ctx, t, p, safeID(bot)), 404, "Pai not found")
		}
		err := t.QueryRowContext(ctx, "SELECT id FROM skills WHERE user_id=$1 AND recommended_skill_id=$2 AND deleted_at IS NULL", p.UserID, spec.ID).Scan(&newID)
		if err == nil {
			if bot != "" {
				exec(ctx, t, "INSERT INTO bot_skills(user_id,bot_id,skill_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", p.UserID, bot, newID)
			}
			status = 200
			result = one(ctx, t, skillSelect+" AND s.id=$2", p.UserID, newID)
			return
		}
		if err != sql.ErrNoRows {
			must(err)
		}
		newID = id()
		name := i.def("name", spec.Name)
		scope := i.def("scope", spec.Scope)
		require(scope == "bot" || scope == "worker" || scope == "both", 400, "invalid scope")
		files := readSkillFiles(skillDirectory(a.root, "_platform", "recommended-skills", spec.ID, "files"), spec.References)
		incoming := int64(len(spec.Content))
		for _, b := range files {
			incoming += int64(len(b))
		}
		a.checkQuota(ctx, t, p.UserID, incoming)
		exec(ctx, t, "INSERT INTO skills(user_id,id,name,description,scope,tags,recommended_roles,recommended_skill_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", p.UserID, newID, required(name), spec.Description, scope, pq.Array(spec.Tags), pq.Array(spec.Roles), spec.ID)
		exec(ctx, t, "INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,source_ref,content,references_manifest) VALUES($1,$2,1,$3,'recommended',$4,$5,$6)", p.UserID, newID, digest(spec.Content), "recommended:"+spec.Slug, spec.Content, string(mustJSON(skillFileManifest(files))))
		parent := skillDirectory(a.root, p.UserID, "skill-files", newID)
		onTransactionRollback(t, func() { _ = os.RemoveAll(parent) })
		cleanup = replaceSkillFiles(t, parent, "1", files)
		if bot != "" {
			exec(ctx, t, "INSERT INTO bot_skills(user_id,bot_id,skill_id) VALUES($1,$2,$3)", p.UserID, bot, newID)
		}
		result = one(ctx, t, skillSelect+" AND s.id=$2", p.UserID, newID)
	})
	if cleanup != nil {
		cleanup()
	}
	return result, status
}

func boolField(i input, k string, fallback bool) bool {
	if raw, ok := i[k]; ok {
		var b bool
		require(string(raw) != "null" && json.Unmarshal(raw, &b) == nil, 400, "invalid "+k)
		return b
	}
	return fallback
}
func intField(i input, k string, fallback int) int {
	if _, ok := i[k]; ok {
		v := i.integer(k)
		require(v >= -2147483648 && v <= 2147483647, 400, "invalid "+k)
		return int(v)
	}
	return fallback
}

func (a *app) saveRecommended(ctx context.Context, t *sql.Tx, key string, i input, files map[string][]byte, source, ref string, create bool) func() {
	if create {
		slug := i.str("slug")
		require(platformSlug.MatchString(slug), 400, "invalid slug")
		body := i.raw("content")
		require(len(body) > 0 && len(body) <= maxSkill && utf8.ValidString(body) && !strings.ContainsRune(body, 0), 400, "invalid skill content")
		scope := i.def("scope", "both")
		require(scope == "bot" || scope == "worker" || scope == "both", 400, "invalid skill scope")
		exec(ctx, t, `INSERT INTO recommended_skills(id,slug,name,description,scope,tags,recommended_roles,content,content_hash,references_manifest,enabled,sort_order,source_type,source_ref)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, key, slug, required(i.def("name", slug)), i.raw("description"), scope, pq.Array(metadataList(i, "tags")), pq.Array(metadataList(i, "recommended_roles")), body, digest(body), string(mustJSON(skillFileManifest(files))), boolField(i, "enabled", true), intField(i, "sort_order", 100), source, ref)
	} else {
		require(exists(ctx, t, "SELECT 1 FROM recommended_skills WHERE id=$1", key), 404, "recommended skill not found")
		if _, ok := i["slug"]; ok {
			require(exists(ctx, t, "SELECT 1 FROM recommended_skills WHERE id=$1 AND slug=$2", key, i.str("slug")), 400, "skill slug is immutable")
		}
		for _, f := range []string{"name", "description", "scope"} {
			if _, ok := i[f]; ok {
				v := i.raw(f)
				if f == "name" {
					v = required(v)
				}
				if f == "scope" {
					require(v == "bot" || v == "worker" || v == "both", 400, "invalid skill scope")
				}
				exec(ctx, t, "UPDATE recommended_skills SET "+f+"=$2 WHERE id=$1", key, v)
			}
		}
		for _, f := range []string{"tags", "recommended_roles"} {
			if _, ok := i[f]; ok {
				exec(ctx, t, "UPDATE recommended_skills SET "+f+"=$2 WHERE id=$1", key, pq.Array(metadataList(i, f)))
			}
		}
		if _, ok := i["enabled"]; ok {
			exec(ctx, t, "UPDATE recommended_skills SET enabled=$2 WHERE id=$1", key, boolField(i, "enabled", true))
		}
		if _, ok := i["sort_order"]; ok {
			exec(ctx, t, "UPDATE recommended_skills SET sort_order=$2 WHERE id=$1", key, intField(i, "sort_order", 100))
		}
		if _, ok := i["content"]; ok {
			body := i.raw("content")
			require(len(body) > 0 && len(body) <= maxSkill && utf8.ValidString(body) && !strings.ContainsRune(body, 0), 400, "invalid skill content")
			exec(ctx, t, "UPDATE recommended_skills SET content=$2,content_hash=$3 WHERE id=$1", key, body, digest(body))
			if source != "" {
				exec(ctx, t, "UPDATE recommended_skills SET source_type=$2,source_ref=$3 WHERE id=$1", key, source, ref)
			}
		}
		exec(ctx, t, "UPDATE recommended_skills SET updated_at=now(),references_manifest=$2 WHERE id=$1", key, string(mustJSON(skillFileManifest(files))))
	}
	return replaceSkillFiles(t, skillDirectory(a.root, "_platform", "recommended-skills", key), "files", files)
}

func readSkillArchive(data []byte) (string, map[string][]byte) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require(err == nil && len(z.File) <= maxSkillFiles+32, 400, "invalid skill archive")
	files := map[string][]byte{}
	total := 0
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		require(fs.ValidPath(name) && name != "." && !strings.ContainsAny(name, "\\:\x00\r\n") && f.Mode()&os.ModeSymlink == 0, 400, "unsafe archive path")
		for _, part := range strings.Split(name, "/") {
			require(!strings.HasPrefix(part, "."), 400, "hidden archive path")
		}
		if f.FileInfo().IsDir() {
			continue
		}
		require(f.Mode().IsRegular() && f.UncompressedSize64 <= maxSkill, 400, "invalid archive file")
		require(files[name] == nil, 400, "duplicate archive file")
		r, err := f.Open()
		require(err == nil, 400, "invalid archive file")
		b, err := io.ReadAll(io.LimitReader(r, maxSkill+1))
		r.Close()
		require(err == nil && len(b) <= maxSkill, 400, "oversized archive file")
		total += len(b)
		require(total <= maxSkillPackage, 400, "oversized skill package")
		files[name] = b
	}
	skillPath := ""
	for name := range files {
		if path.Base(name) == "SKILL.md" {
			require(skillPath == "", 400, "multiple SKILL.md files")
			skillPath = name
		}
	}
	require(skillPath != "", 400, "archive must contain SKILL.md")
	body := string(files[skillPath])
	delete(files, skillPath)
	prefix := strings.TrimSuffix(skillPath, "SKILL.md")
	out := map[string][]byte{}
	for name, b := range files {
		require(strings.HasPrefix(name, prefix), 400, "file outside skill directory")
		out[strings.TrimPrefix(name, prefix)] = b
	}
	skillFileManifest(out)
	return body, out
}

func (a *app) recommendedAdmin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a.platformSkillMu.Lock()
	defer a.platformSkillMu.Unlock()
	q := "SELECT " + recommendedColumns + ",r.content,r.enabled,r.sort_order,r.source_type,r.source_ref,r.created_at,r.updated_at FROM recommended_skills r"
	if r.Method == "GET" {
		if key := r.PathValue("id"); key != "" {
			var row map[string]any
			var skill recommendedSkill
			raw := one(ctx, a.db, q+" WHERE r.id=$1", safeID(key))
			must(json.Unmarshal(raw, &row))
			must(json.Unmarshal(raw, &skill))
			files := readSkillFiles(skillDirectory(a.root, "_platform", "recommended-skills", key, "files"), skill.References)
			out := make([]map[string]any, 0, len(files))
			for _, ref := range skill.References {
				b := files[ref.Path]
				item := map[string]any{"path": ref.Path}
				if utf8.Valid(b) && !bytes.Contains(b, []byte{0}) {
					item["content"] = string(b)
				} else {
					item["content_base64"] = base64.StdEncoding.EncodeToString(b)
				}
				out = append(out, item)
			}
			row["files"] = out
			jsonOut(w, 200, row)
			return
		}
		jsonOut(w, 200, many(ctx, a.db, q+" WHERE ($1='' OR strpos(lower(concat_ws(' ',r.slug,r.name,r.description,array_to_string(r.tags,' '),array_to_string(r.recommended_roles,' '))),lower($1))>0) ORDER BY r.sort_order,r.name,r.slug", r.URL.Query().Get("query")))
		return
	}
	key := r.PathValue("id")
	if r.Method == "DELETE" {
		safeID(key)
		var cleanup func()
		tx(ctx, a.db, func(t *sql.Tx) {
			changed(ctx, t, "DELETE FROM recommended_skills WHERE id=$1", key)
			cleanup = detachSkillFiles(t, skillDirectory(a.root, "_platform", "recommended-skills"), key)
		})
		cleanup()
		w.WriteHeader(204)
		return
	}
	create := r.Method == "POST"
	if create {
		key = id()
	} else {
		safeID(key)
	}
	var i input
	var files map[string][]byte
	source, ref := "", ""
	replaceFromSource := false
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		require(create && strings.HasSuffix(r.URL.Path, "/import"), 400, "multipart upload requires import")
		r.Body = http.MaxBytesReader(w, r.Body, maxSkillPackage+maxSkill)
		require(r.ParseMultipartForm(maxSkillPackage+maxSkill) == nil, 400, "invalid multipart skill")
		defer r.MultipartForm.RemoveAll()
		f, header, err := r.FormFile("file")
		require(err == nil, 400, "skill file required")
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, maxSkillPackage+1))
		require(err == nil && len(b) <= maxSkillPackage, 400, "invalid upload")
		i = input{}
		for _, field := range []string{"slug", "name", "description", "scope"} {
			if v := r.FormValue(field); v != "" {
				i[field] = mustJSON(v)
			}
		}
		for _, field := range []string{"enabled", "sort_order", "tags", "recommended_roles"} {
			if v := r.FormValue(field); v != "" {
				require(json.Valid([]byte(v)), 400, "invalid "+field)
				i[field] = json.RawMessage(v)
			}
		}
		if i.str("slug") == "" {
			i["slug"] = mustJSON(strings.ToLower(strings.TrimSuffix(filepath.Base(header.Filename), filepath.Ext(header.Filename))))
		}
		var body string
		switch strings.ToLower(filepath.Ext(header.Filename)) {
		case ".md":
			body = string(b)
		case ".zip":
			body, files = readSkillArchive(b)
		default:
			fail(400, "upload a .md or .zip skill")
		}
		require(utf8.ValidString(body) && !strings.ContainsRune(body, 0), 400, "invalid UTF-8 skill body")
		i["content"] = mustJSON(body)
		source = "upload"
		ref = filepath.Base(header.Filename)
	} else {
		i = readInputLimit(w, r, 20<<20)
		if ref = i.str("source_ref"); ref != "" {
			require(i.raw("content") == "", 400, "provide content or external source_ref, not both")
			data := fetchSkillBytes(ctx, ref, maxSkillPackage)
			body := string(data)
			if bytes.HasPrefix(data, []byte("PK\x03\x04")) {
				body, files = readSkillArchive(data)
				replaceFromSource = true
			}
			require(utf8.ValidString(body) && len(body) <= maxSkill && !strings.ContainsRune(body, 0), 422, "invalid external skill content")
			i["content"] = mustJSON(body)
			source = "external"
			if create && i.str("slug") == "" {
				u, err := url.Parse(ref)
				must(err)
				name := path.Base(u.Path)
				i["slug"] = mustJSON(strings.ToLower(strings.TrimSuffix(name, path.Ext(name))))
			}
		}
	}
	if create && source == "" {
		source = "manual"
	}
	var cleanup func()
	tx(ctx, a.db, func(t *sql.Tx) {
		if !create {
			var manifest []protocol.SkillReference
			var raw []byte
			must(t.QueryRowContext(ctx, "SELECT references_manifest FROM recommended_skills WHERE id=$1 FOR UPDATE", key).Scan(&raw))
			must(json.Unmarshal(raw, &manifest))
			if !replaceFromSource {
				files = readSkillFiles(skillDirectory(a.root, "_platform", "recommended-skills", key, "files"), manifest)
			}
		}
		files = skillFilesInput(i, files)
		cleanup = a.saveRecommended(ctx, t, key, i, files, source, ref, create)
	})
	if cleanup != nil {
		cleanup()
	}
	status := 200
	if create {
		status = 201
	}
	jsonOut(w, status, one(ctx, a.db, q+" WHERE r.id=$1", key))
}

func (a *app) initRecommendedSkills(ctx context.Context) {
	seeds := []struct {
		slug, name, description, role string
		tags                          []string
	}{
		{paicoDesignSeedSlug, "派派协作设计规范", "面向 Web、Electron、iOS／iPadOS 和 Android 的跨端界面设计规范", "design", []string{"设计", "UI", "通用"}},
		{"okf-generate", "OKF 文档生成", "生成与维护 OKF 知识文档", "developer", []string{"文档", "开发", "通用"}},
		{"okf-consume", "OKF 文档消费", "查询与理解 OKF 知识文档", "general", []string{"文档", "通用"}},
		{"okf-audit", "OKF 文档审查", "检查文档质量与代码一致性", "developer", []string{"文档", "审查", "开发"}},
		{"ui-auto-test", "UI 自动化测试", "跨平台界面自动化测试", "qa", []string{"测试", "自动化", "UI"}},
		{"flow-closure-audit", "业务逻辑闭环审查", "审查业务流程闭环与跨端一致性", "qa", []string{"测试", "审查", "通用"}},
		{"video-shotcraft", "产品宣传视频制作（Video Shotcraft）", "用真实页面、Remotion、镜头卡与 Ink Press 模板制作产品宣传片，支持配乐与音效对齐。", "design", []string{"视频", "宣传片", "设计"}},
	}
	// Only localize metadata on first import. The packaged documents and any
	// later edits belong to the catalog, not the interface.
	if region.Language("") == region.English {
		labels := map[string]struct {
			name, description string
			tags              []string
		}{
			paicoDesignSeedSlug:  {"PaiCo design", "Interface guidelines for Web, Electron, iOS, iPadOS and Android", []string{"Design", "UI", "General"}},
			"okf-generate":       {"Write OKF docs", "Create and maintain OKF knowledge bundles", []string{"Docs", "Development", "General"}},
			"okf-consume":        {"Read OKF docs", "Find and understand OKF knowledge", []string{"Docs", "General"}},
			"okf-audit":          {"Audit OKF docs", "Check document quality and consistency with code", []string{"Docs", "Review", "Development"}},
			"ui-auto-test":       {"UI automation", "Cross-platform UI testing and visual review", []string{"Testing", "Automation", "UI"}},
			"flow-closure-audit": {"Workflow audit", "Review workflows and cross-platform consistency", []string{"Testing", "Review", "General"}},
			"video-shotcraft":    {"Video Shotcraft", "Make product videos from real pages with Remotion, shot cards, music and sound effects", []string{"Video", "Marketing", "Design"}},
		}
		for i, seed := range seeds {
			if copy, ok := labels[seed.slug]; ok {
				seeds[i].name, seeds[i].description, seeds[i].tags = copy.name, copy.description, copy.tags
			}
		}
	}
	a.platformSkillMu.Lock()
	defer a.platformSkillMu.Unlock()
	for idx, seed := range seeds {
		var cleanup func()
		tx(ctx, a.db, func(t *sql.Tx) {
			res, err := t.ExecContext(ctx, "INSERT INTO platform_settings(key,value) VALUES('recommended_skill_seed:'||$1,'true') ON CONFLICT DO NOTHING", seed.slug)
			must(err)
			n, err := res.RowsAffected()
			must(err)
			skipImport := n == 0 || exists(ctx, t, "SELECT 1 FROM recommended_skills WHERE slug=$1", seed.slug)
			if !skipImport && seed.slug == paicoDesignSeedSlug && exists(ctx, t, "SELECT 1 FROM platform_settings WHERE key='recommended_skill_seed:'||$1", previousDesignSeedSlug) {
				cleanup = a.upgradeDesignSeed(ctx, t, seed.description)
				skipImport = true
			}
			if skipImport {
				exec(ctx, t, "UPDATE recommended_skills SET tags=$2,updated_at=now() WHERE source_type='builtin_seed' AND slug=$1 AND COALESCE(array_length(tags,1),0)=0", seed.slug, pq.Array(seed.tags))
				return
			}
			body, files := loadRecommendedSeed(seed.slug)
			i := input{"slug": mustJSON(seed.slug), "name": mustJSON(seed.name), "description": mustJSON(seed.description), "content": mustJSON(body), "recommended_roles": mustJSON([]string{seed.role}), "tags": mustJSON(seed.tags), "sort_order": mustJSON((idx + 1) * 10)}
			cleanup = a.saveRecommended(ctx, t, id(), i, files, "builtin_seed", seed.slug, true)
		})
		if cleanup != nil {
			cleanup()
		}
	}
	exec(ctx, a.db, `UPDATE skills s SET tags=r.tags FROM recommended_skills r
		WHERE s.recommended_skill_id=r.id AND s.deleted_at IS NULL
		AND COALESCE(array_length(s.tags,1),0)=0 AND COALESCE(array_length(r.tags,1),0)>0`)
}

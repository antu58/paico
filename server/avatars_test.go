package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func testAvatarCatalog(t testing.TB) map[string]avatarAsset {
	t.Helper()
	catalog := map[string]avatarAsset{}
	for _, slug := range mascotIDs {
		content, err := avatarSeeds.ReadFile("assets/flat-bot-avatars/" + slug + ".png")
		if err != nil {
			t.Fatal(err)
		}
		hash := digest(string(content))
		key := avatarPrefix + slug
		catalog[key] = avatarAsset{ID: key, FileID: id(), Filename: slug + "-" + hash + ".png", Protected: true, Hash: hash}
	}
	return catalog
}

func TestNormalizeBotAvatarID(t *testing.T) {
	slugs := strings.Fields("cloudlet scallop shroom crescent bellflower snowpuff flutter cactus visual-orange narwhal dino axolotl starling sproutling ember wisp seraph cat jellyfish rabbit octopus lion hamster panda ella")
	if !reflect.DeepEqual(mascotIDs, slugs) {
		t.Fatalf("catalog order: %v", mascotIDs)
	}
	legacy := map[string]string{
		"A1": "cloudlet", "B1": "seraph", "D1": "scallop", "E1": "lion",
		"F1": "starling", "G1": "shroom", "H1": "cat", "H2": "narwhal",
		"I1": "snowpuff", "J1": "jellyfish", "K2": "ember", "L2": "crescent",
		"M1": "cactus", "N1": "bellflower", "O1": "rabbit", "P3": "octopus",
		"Q1": "hamster", "R3": "flutter", "S2": "sproutling", "T1": "panda",
	}
	if len(legacyAvatarIDs) != len(legacy) {
		t.Fatal("unexpected old ID count")
	}
	seen := map[string]bool{}
	for old, want := range legacy {
		got, ok := NormalizeBotAvatarID(avatarPrefix + old)
		if !ok || got != avatarPrefix+want || seen[got] {
			t.Fatalf("old alias %s -> %s; want %s", old, got, want)
		}
		seen[got] = true
	}
	for _, slug := range slugs {
		key := avatarPrefix + slug
		if got, ok := NormalizeBotAvatarID(key); !ok || got != key {
			t.Fatalf("canonical %s -> %s", key, got)
		}
	}
	for _, raw := range []string{"", "mascot:", "mascot:unknown", "mascot:a1", "../unsafe", "cloudlet"} {
		if _, ok := NormalizeBotAvatarID(raw); ok || ResolveBotAvatarID(raw) != "mascot:cloudlet" {
			t.Fatalf("accepted invalid ID %q or wrong fallback", raw)
		}
	}
}

func TestAvatarCatalogReadinessAndPool(t *testing.T) {
	a := &app{avatars: newAvatarStore()}
	if a.avatarReady() {
		t.Fatal("empty catalog is ready")
	}
	catalog := testAvatarCatalog(t)
	a.avatars.catalog = catalog
	for _, slug := range mascotIDs {
		content, err := avatarSeeds.ReadFile("assets/flat-bot-avatars/" + slug + ".png")
		if err != nil {
			t.Fatal(err)
		}
		image, err := png.Decode(bytes.NewReader(content))
		if err != nil || image.Bounds().Dx() != 256 || image.Bounds().Dy() != 256 {
			t.Fatalf("invalid PNG seed %s: %v", slug, err)
		}
	}
	seeds, err := avatarSeeds.ReadDir("assets/flat-bot-avatars")
	if err != nil || len(seeds) != 25 {
		t.Fatalf("seed count is %d: %v", len(seeds), err)
	}
	asset := catalog[defaultBotAvatarID]
	delete(catalog, defaultBotAvatarID)
	catalog["mascot:A1"] = asset
	if a.avatarReady() {
		t.Fatal("catalog with a missing canonical key is ready")
	}
	delete(catalog, "mascot:A1")
	catalog[defaultBotAvatarID] = asset
	if !a.avatarReady() {
		t.Fatal("complete catalog was not ready")
	}
	// Historical reads must not affect readiness or the picker.
	a.avatars.legacyFiles["old"] = avatarAsset{ID: "mascot:A1", FileID: "old"}
	w := httptest.NewRecorder()
	a.avatarPool(w, httptest.NewRequest(http.MethodGet, "/api/v1/bot-avatars", nil))
	var pool []map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &pool) != nil || len(pool) != 25 {
		t.Fatalf("invalid pool: %d %s", w.Code, w.Body.String())
	}
	for i, row := range pool {
		expected := catalog[canonicalAvatarIDs[i]]
		fields := 4
		if expected.ID == ellaAvatarID {
			fields++
			if row["exclusive_to"] != "ella" {
				t.Fatalf("exclusive metadata: %v", row)
			}
		}
		if len(row) != fields || row["id"] != expected.ID || row["file_id"] != expected.FileID ||
			row["filename"] != expected.Filename || row["protected"] != true {
			t.Fatalf("invalid pool entry: %v", row)
		}
	}
}

// A single transparent pixel, not an Orca image.
func legacyWebP(t testing.TB) []byte {
	t.Helper()
	content, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func TestAvatarContentPNGAndHistoricalWebP(t *testing.T) {
	pngBytes, err := avatarSeeds.ReadFile("assets/flat-bot-avatars/cloudlet.png")
	if err != nil {
		t.Fatal(err)
	}
	// Confirm that valid PNGs above the former 64 KiB limit also work.
	var largePNG []byte
	for _, dir := range []string{"../packages/soft-avatars/avatars-512"} {
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			content, err := os.ReadFile(dir + "/" + file.Name())
			if err != nil {
				t.Fatal(err)
			}
			if len(content) > 65536 {
				largePNG = content
				break
			}
		}
	}
	if len(largePNG) <= 65536 {
		t.Fatal("no PNG larger than the former limit")
	}
	webp := legacyWebP(t)
	oversized := append(append([]byte{}, pngBytes...), make([]byte, maxAvatarBytes)...)
	files := map[string][]byte{"png": pngBytes, "big": largePNG, "legacy": webp, "oversized": oversized, "mismatch": pngBytes, "corrupt": pngBytes}
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/read-credentials") {
			jsonOut(w, 200, map[string]any{"token": "read", "expiresAt": time.Now().Add(time.Minute)})
			return
		}
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer read" {
			http.Error(w, "invalid request", 400)
			return
		}
		key := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/files/"), "/content")
		if content, ok := files[key]; ok {
			_, _ = w.Write(content)
		} else {
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()
	t.Setenv("FILE_CONTROL_URL", remote.URL)
	t.Setenv("FILE_DATA_URL", remote.URL)
	a := &app{avatars: newAvatarStore()}
	a.avatars.token, a.avatars.expires = "seed", time.Now().Add(time.Hour)
	hash := digest(string(webp))
	oldPNG, err := os.ReadFile("assets/bot-avatars/cloudlet.png")
	if err != nil {
		t.Fatal(err)
	}
	oldHash := digest(string(oldPNG))
	a.avatars.legacyFiles = historicalAvatarFiles([]avatarFile{
		{ID: "legacy", ItemKey: "A1", SHA256: hash, Status: "COMPLETED", OriginalName: "A1-" + hash + ".webp"},
		{ID: "old-png", ItemKey: "cloudlet", SHA256: oldHash, Status: "COMPLETED", OriginalName: "cloudlet-" + oldHash + ".png"},
		{ID: "untrusted", ItemKey: "not-a-preset", SHA256: hash, Status: "COMPLETED", OriginalName: "not-a-preset-" + hash + ".webp"},
	})
	if len(a.avatars.legacyFiles) != 2 || a.avatars.legacyFiles["old-png"].Hash != oldHash {
		t.Fatal("unexpected historical files")
	}
	grant := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/bot-avatar-files/legacy/download", nil)
	r.SetPathValue("id", "legacy")
	recoverHTTP(http.HandlerFunc(a.avatarDownload)).ServeHTTP(grant, r)
	if grant.Code != 200 {
		t.Fatalf("legacy read grant: %d %s", grant.Code, grant.Body.String())
	}
	var response struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(grant.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	check := func(key, mime string, expected []byte, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/bot-avatar-content/"+key, nil)
		r.SetPathValue("id", key)
		recoverHTTP(http.HandlerFunc(a.avatarContent)).ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got %d, want %d", key, w.Code, status)
		}
		if status == 200 && (w.Header().Get("Content-Type") != mime || w.Header().Get("X-Content-Type-Options") != "nosniff" || !bytes.Equal(w.Body.Bytes(), expected)) {
			t.Fatalf("%s: invalid image response", key)
		}
	}
	check(strings.TrimPrefix(response.URL, "/api/v1/bot-avatar-content/"), "image/webp", webp, 200)
	for _, tc := range []struct {
		key, ext, mime string
		status         int
	}{
		{"png", ".png", "image/png", 200},
		{"big", ".png", "image/png", 200},
		{"oversized", ".png", "", 503},
		{"mismatch", ".webp", "", 503},
		{"corrupt", ".png", "", 503},
	} {
		content := files[tc.key]
		hash := digest(string(content))
		if tc.key == "corrupt" {
			hash = strings.Repeat("a", 64)
		}
		a.avatars.tickets[tc.key] = avatarTicket{Asset: avatarAsset{FileID: tc.key, Filename: "cloudlet-" + hash + tc.ext, Hash: hash}, Token: "read", Until: time.Now().Add(time.Minute)}
		check(tc.key, tc.mime, content, tc.status)
	}
	check("missing", "", nil, 403)
}

func TestAvatarSeedBackfillAndIdempotence(t *testing.T) {
	db := connectorTestDB(t)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a := &app{db: db, avatars: newAvatarStore()}
	catalog := testAvatarCatalog(t)
	user := id()
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", user, "avatar-backfill")
	type botFixture struct {
		raw, canonical, file, filename string
		deleted                        bool
	}
	bots := []botFixture{
		{"mascot:A1", "mascot:cloudlet", "old-ella", "A1-old.webp", false},
		{"mascot:H1", "mascot:cat", "", "", false},
		{"mascot:J1", "mascot:jellyfish", "old-design", "J1-old.webp", true},
		{"mascot:unknown", "mascot:cloudlet", "unknown", "old.webp", false},
		{"", "mascot:cloudlet", "", "", false},
		{"mascot:ember", "mascot:ember", "old-ember", "K2-old.webp", false},
		{"mascot:dino", "mascot:dino", catalog["mascot:dino"].FileID, catalog["mascot:dino"].Filename, false},
	}
	ids := make([]string, len(bots))
	nonAvatar := make([]string, len(bots))
	for i, bot := range bots {
		ids[i] = id()
		exec(ctx, db, `INSERT INTO bots(user_id,id,name,summary,persona,avatar,avatar_file_id,avatar_filename,deleted_at)
			VALUES($1,$2,$3,'profile','persona',$4,$5,$6,CASE WHEN $7 THEN now() ELSE NULL END)`, user, ids[i], fmt.Sprintf("Member %d", i), bot.raw, bot.file, bot.filename, bot.deleted)
		must(db.QueryRowContext(ctx, "SELECT (to_jsonb(b)-'avatar'-'avatar_file_id'-'avatar_filename')::text FROM bots b WHERE id=$1", ids[i]).Scan(&nonAvatar[i]))
	}
	// Fake the File Platform control and data plane. All but one PNG already
	// exist; the last requires a verified upload before retain.
	listed := map[string]avatarFile{}
	for _, asset := range catalog {
		slug := strings.TrimPrefix(asset.ID, avatarPrefix)
		if slug != "panda" {
			listed[asset.FileID] = avatarFile{ID: asset.FileID, ItemKey: slug, Status: "COMPLETED", SHA256: asset.Hash, OriginalName: asset.Filename, BatchID: slug}
		}
	}
	panda := catalog["mascot:panda"]
	legacyHash := digest(string(legacyWebP(t)))
	listed["old-ella"] = avatarFile{ID: "old-ella", ItemKey: "A1", Status: "COMPLETED", SHA256: legacyHash, OriginalName: "A1-" + legacyHash + ".webp"}
	var mu sync.Mutex
	failRetain, uploads := true, 0
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/oauth2/token":
			jsonOut(w, 200, map[string]any{"access_token": "seed", "expires_in": 3600})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/files":
			items := make([]avatarFile, 0, len(listed))
			for _, file := range listed {
				items = append(items, file)
			}
			jsonOut(w, 200, map[string]any{"items": items})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/batches":
			var request struct {
				Files []struct{ ItemKey, OriginalName, MimeType string }
			}
			if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Files) != 1 || request.Files[0].ItemKey != "panda" ||
				request.Files[0].OriginalName != panda.Filename || request.Files[0].MimeType != "image/png" {
				http.Error(w, "bad seed declaration", 400)
				return
			}
			file := avatarFile{ID: panda.FileID, ItemKey: "panda", OriginalName: panda.Filename, SHA256: panda.Hash, Status: "OPEN", BatchID: "panda"}
			listed[file.ID] = file
			jsonOut(w, 200, map[string]any{"files": []any{map[string]any{"file": file, "upload": map[string]string{"id": "panda", "status": "OPEN"}, "uploadCredential": map[string]string{"token": "upload"}}}})
		case r.Method == http.MethodPut && r.URL.Path == "/v1/uploads/panda/chunks/0":
			content, err := io.ReadAll(r.Body)
			if err != nil || digest(string(content)) != panda.Hash || r.Header.Get("X-Chunk-SHA256") != panda.Hash || avatarMIME(panda.Filename, content) != "image/png" {
				http.Error(w, "bad seed upload", 400)
				return
			}
			uploads++
			w.WriteHeader(204)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/uploads/panda/complete":
			file := listed[panda.FileID]
			file.Status = "COMPLETED"
			listed[file.ID] = file
			w.WriteHeader(204)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/files/"):
			jsonOut(w, 200, listed[strings.TrimPrefix(r.URL.Path, "/v1/files/")])
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/retain"):
			if r.URL.Path == "/v1/files/"+panda.FileID+"/retain" && failRetain {
				http.Error(w, "retain failed", 503)
				return
			}
			w.WriteHeader(204)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/batches/") && strings.HasSuffix(r.URL.Path, "/complete"):
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected File Platform request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()
	t.Setenv("FILE_IDENTITY_URL", remote.URL)
	t.Setenv("FILE_CONTROL_URL", remote.URL)
	t.Setenv("FILE_DATA_URL", remote.URL)
	if err := a.seedAvatars(ctx); err == nil || a.avatarReady() {
		t.Fatal("partially retained catalog published")
	}
	read := func(i int) (string, string, string) {
		var raw, file, filename string
		must(db.QueryRowContext(ctx, "SELECT avatar,avatar_file_id,avatar_filename FROM bots WHERE id=$1", ids[i]).Scan(&raw, &file, &filename))
		return raw, file, filename
	}
	for i, bot := range bots {
		if raw, file, name := read(i); raw != bot.raw || file != bot.file || name != bot.filename {
			t.Fatalf("partial backfill before seed complete: %s %s %s", raw, file, name)
		}
	}
	mu.Lock()
	failRetain = false
	mu.Unlock()
	if err := a.seedAvatars(ctx); err != nil || !a.avatarReady() {
		t.Fatalf("seed failed: %v", err)
	}
	for i, bot := range bots {
		asset := catalog[bot.canonical]
		if raw, file, name := read(i); raw != asset.ID || file != asset.FileID || name != asset.Filename {
			t.Fatalf("backfill %s: %s %s %s want %+v", bot.raw, raw, file, name, asset)
		}
		var other string
		must(db.QueryRowContext(ctx, "SELECT (to_jsonb(b)-'avatar'-'avatar_file_id'-'avatar_filename')::text FROM bots b WHERE id=$1", ids[i]).Scan(&other))
		if other != nonAvatar[i] {
			t.Fatalf("non-avatar fields changed for %s", ids[i])
		}
	}
	var before, after int
	must(db.QueryRowContext(ctx, "SELECT count(*) FROM event_outbox WHERE user_id=$1", user).Scan(&before))
	if err := a.seedAvatars(ctx); err != nil {
		t.Fatal(err)
	}
	must(db.QueryRowContext(ctx, "SELECT count(*) FROM event_outbox WHERE user_id=$1", user).Scan(&after))
	mu.Lock()
	uploadCount := uploads
	mu.Unlock()
	if before != after || uploadCount != 1 {
		t.Fatalf("reseed changed rows or uploaded again: outbox %d -> %d, %d uploads", before, after, uploadCount)
	}
	if _, ok := a.avatarByFile("old-ella"); !ok {
		t.Fatal("retained historical file no longer readable")
	}
}

func TestEllaAvatarDefaultBackfillPreservesChoices(t *testing.T) {
	db := connectorTestDB(t)
	must(migrate(db))
	ctx := context.Background()
	a := &app{db: db}
	catalog := testAvatarCatalog(t)
	for _, raw := range []string{"mascot:A1", "mascot:cloudlet", "", "mascot:unknown", "mascot:H1", "mascot:ember"} {
		user, bot := id(), id()
		exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", user, user)
		exec(ctx, db, "INSERT INTO bots(user_id,id,name,kind,avatar,avatar_file_id,avatar_filename) VALUES($1,$2,'Ella','secretary',$3,'','')", user, bot, raw)
	}
	must(a.backfillBotAvatars(ctx, catalog))
	if !exists(ctx, db, "SELECT 1 FROM platform_settings WHERE key='ella_avatar_v1' AND value='true'") {
		t.Fatal("missing upgrade marker")
	}
	var count int
	must(db.QueryRow("SELECT count(*) FROM bots WHERE kind='secretary' AND avatar=$1 AND avatar_file_id=$2 AND avatar_filename=$3", ellaAvatarID, catalog[ellaAvatarID].FileID, catalog[ellaAvatarID].Filename).Scan(&count))
	if count != 4 {
		t.Fatalf("upgraded %d default avatars, want 4", count)
	}
	for _, choice := range []string{"mascot:cat", "mascot:ember"} {
		if !exists(ctx, db, "SELECT 1 FROM bots WHERE kind='secretary' AND avatar=$1", choice) {
			t.Fatalf("user selection lost: %s", choice)
		}
	}
	exec(ctx, db, "UPDATE bots SET avatar='mascot:cloudlet' WHERE kind='secretary' AND avatar=$1", ellaAvatarID)
	must(a.backfillBotAvatars(ctx, catalog))
	must(db.QueryRow("SELECT count(*) FROM bots WHERE kind='secretary' AND avatar='mascot:cloudlet'").Scan(&count))
	if count != 4 {
		t.Fatalf("explicit later cloudlet choice changed: %d", count)
	}
}

func TestBotAvatarWritesAndSequentialAllocation(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	user := a.initUser(ctx, "platform-owner")
	catalog := a.avatars.catalog
	assertAsset := func(row map[string]any, key string) {
		t.Helper()
		asset := catalog[key]
		if row["avatar"] != key || row["avatar_file_id"] != asset.FileID || row["avatar_filename"] != asset.Filename {
			t.Fatalf("avatar fields: %v, want %+v", row, asset)
		}
	}
	bots := platformArray(t, callPlatform(t, a, "GET", "/api/v1/bots", "list_bots", "", false, 200))
	assertAsset(bots[0], ellaAvatarID)
	ellaPath := "/api/v1/bots/" + bots[0]["id"].(string)
	assertAsset(platformObject(t, callPlatform(t, a, "PATCH", ellaPath, "update_bots", `{"avatar":"mascot:cat"}`, false, 200)), "mascot:cat")
	assertAsset(platformObject(t, callPlatform(t, a, "PATCH", ellaPath, "update_bots", `{"avatar":"mascot:ella"}`, false, 200)), ellaAvatarID)
	for i := 1; i < 27; i++ {
		row := platformObject(t, callPlatform(t, a, "POST", "/api/v1/bots", "create_bots", fmt.Sprintf(`{"name":"Member %d"}`, i), false, 201))
		index := i - 1
		if index >= len(ordinaryAvatarIDs) {
			index = i % len(ordinaryAvatarIDs)
		}
		assertAsset(row, ordinaryAvatarIDs[index])
	}
	// A deleted member does not prevent reuse; a legacy alias still counts as
	// its canonical ID on a pre-backfill account.
	newUser := id()
	exec(ctx, a.db, "INSERT INTO users(id,subject) VALUES($1,$2)", newUser, "avatar-alias-owner")
	exec(ctx, a.db, "INSERT INTO bots(user_id,id,name,avatar,avatar_file_id,avatar_filename) VALUES($1,$2,'old','mascot:A1','','')", newUser, id())
	exec(ctx, a.db, "INSERT INTO bots(user_id,id,name,avatar,avatar_file_id,avatar_filename,deleted_at) VALUES($1,$2,'deleted','mascot:D1','','',now())", newUser, id())
	if got := a.projectAvatar(ctx, a.db, newUser, "", ""); got != "mascot:scallop" {
		t.Fatalf("alias and deleted allocation: %s", got)
	}
	row := platformObject(t, callPlatform(t, a, "POST", "/api/v1/bots", "create_bots", `{"name":"Alias","avatar":"mascot:H1"}`, false, 201))
	assertAsset(row, "mascot:cat")
	path := "/api/v1/bots/" + row["id"].(string)
	assertAsset(platformObject(t, callPlatform(t, a, "PATCH", path, "update_bots", `{"avatar":"mascot:J1"}`, false, 200)), "mascot:jellyfish")
	assertAsset(platformObject(t, callPlatform(t, a, "PATCH", path, "update_bots", `{"avatar":"mascot:ember"}`, false, 200)), "mascot:ember")
	for _, raw := range []string{`"mascot:unknown"`, `"mascot:ella"`, `""`, `null`, `123`} {
		callPlatform(t, a, "POST", "/api/v1/bots", "create_bots", `{"name":"Invalid","avatar":`+raw+"}", false, 400)
		callPlatform(t, a, "PATCH", path, "update_bots", `{"avatar":`+raw+"}", false, 400)
	}
	assertAsset(platformObject(t, callPlatform(t, a, "GET", path, "get_bots", "", false, 200)), "mascot:ember")
	if !exists(ctx, a.db, "SELECT 1 FROM bots WHERE id=$1 AND user_id=$2 AND avatar='mascot:ember'", row["id"], user) {
		t.Fatal("avatar write was not persisted")
	}
}

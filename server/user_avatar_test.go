package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

func avatarImage(t *testing.T, asJPEG bool, col color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 512, 320))
	for y := 0; y < 320; y++ {
		for x := 0; x < 512; x++ {
			if x < 96 || x >= 416 {
				img.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
			} else {
				img.SetNRGBA(x, y, col)
			}
		}
	}
	var out bytes.Buffer
	if asJPEG {
		must(jpeg.Encode(&out, img, &jpeg.Options{Quality: 95}))
	} else {
		must(png.Encode(&out, img))
	}
	return out.Bytes()
}

func TestNormalizeUserAvatar(t *testing.T) {
	for _, asJPEG := range []bool{false, true} {
		raw := avatarImage(t, asJPEG, color.NRGBA{G: 255, A: 255})
		if asJPEG {
			// Real JPEG APP1/EXIF segment inserted into an otherwise valid image.
			exif := []byte("Exif\x00\x00PRIVATE METADATA")
			var segment bytes.Buffer
			segment.Write([]byte{0xff, 0xe1})
			must(binary.Write(&segment, binary.BigEndian, uint16(len(exif)+2)))
			segment.Write(exif)
			raw = append(append(append([]byte{}, raw[:2]...), segment.Bytes()...), raw[2:]...)
		}
		raw = append(raw, []byte("PRIVATE METADATA")...)
		clean, err := normalizeUserAvatar(context.Background(), raw)
		if err != nil || len(clean) > userAvatarLimit || bytes.Contains(clean, []byte("PRIVATE METADATA")) {
			t.Fatal("unsafe normalization", err)
		}
		img, err := png.Decode(bytes.NewReader(clean))
		if err != nil || img.Bounds() != image.Rect(0, 0, 256, 256) {
			t.Fatal("wrong cropped image", err)
		}
		for _, point := range []image.Point{{4, 4}, {128, 128}, {250, 250}} {
			r, g, b, _ := img.At(point.X, point.Y).RGBA()
			if g < 60000 || r > 10000 || b > 10000 {
				t.Fatalf("center crop incorrect at %v: %v %v %v", point, r, g, b)
			}
		}
	}
	// Lossless WebP fixture, generated locally from a 5x3 solid-color image.
	webp, err := base64.StdEncoding.DecodeString("UklGRh4AAABXRUJQVlA4TBEAAAAvBIAAAAdQ5FIUqv+BiOh/AAA=")
	must(err)
	clean, err := normalizeUserAvatar(context.Background(), webp)
	must(err)
	decoded, err := png.Decode(bytes.NewReader(clean))
	if err != nil || decoded.Bounds() != image.Rect(0, 0, 3, 3) {
		t.Fatal("WebP normalization or unwanted upscaling", err)
	}

	// Small compressed payload but excessive decoded size.
	var oversized bytes.Buffer
	must(png.Encode(&oversized, image.NewNRGBA(image.Rect(0, 0, 4097, 1))))
	for _, raw := range [][]byte{[]byte("<svg><script/></svg>"), []byte("<html>not an image</html>"), []byte("GIF89a"), oversized.Bytes(), make([]byte, userAvatarInputLimit+1)} {
		if _, err := normalizeUserAvatar(context.Background(), raw); err == nil {
			t.Fatal("invalid input accepted")
		}
	}
}

func avatarMultipart(t *testing.T, content []byte) ([]byte, string) {
	t.Helper()
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	p, err := m.CreateFormFile("file", "photo.jpg")
	must(err)
	_, err = p.Write(content)
	must(err)
	must(m.Close())
	return b.Bytes(), m.FormDataContentType()
}

func avatarFixture(t *testing.T, a *app) *attachmentFileFixture {
	t.Helper()
	fixture := &attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}, avatar: true}
	server := httptest.NewServer(fixture)
	t.Cleanup(server.Close)
	for _, key := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(key, server.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	return fixture
}

func avatarRequest(t *testing.T, a *app, subject, method, path, op, ctype, ifNone string, body []byte, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.RemoteAddr = a.gatewayIP + ":1234"
	for k, v := range map[string]string{
		"X-Gateway-Authenticated": "true", "X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op,
		"X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-Gateway-Issuer": a.issuer,
		"X-User-Subject": subject, "X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339Nano),
		"Content-Type": ctype, "If-None-Match": ifNone,
	} {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	a.handler().ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w
}

func readAvatarProfile(t *testing.T, w *httptest.ResponseRecorder) userProfile {
	t.Helper()
	var result userProfile
	must(json.Unmarshal(w.Body.Bytes(), &result))
	var fields map[string]any
	must(json.Unmarshal(w.Body.Bytes(), &fields))
	if len(fields) != 8 || result.UserID == "" || result.DefaultLocale == "" || result.DefaultTimezone == "" {
		t.Fatalf("unexpected profile fields: %s", w.Body.String())
	}
	return result
}

func TestUserAvatarPostgres(t *testing.T) {
	a := platformTestApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	p := a.initUser(ctx, "avatar-owner")
	other := a.initUser(ctx, "avatar-other")
	f := avatarFixture(t, a)
	call := func(method, path, op, ctype, tag string, body []byte, want int) *httptest.ResponseRecorder {
		return avatarRequest(t, a, "avatar-owner", method, path, op, ctype, tag, body, want)
	}
	getProfile := func() userProfile {
		return readAvatarProfile(t, call("GET", "/api/v1/me/profile", "getUserProfile", "", "", nil, 200))
	}
	if current := getProfile(); current.UserID != p || current.AvatarURL != nil || current.AvatarSHA256 != nil || current.AvatarUpdatedAt != nil {
		t.Fatal(current)
	}
	snap := platformObject(t, call("GET", "/api/v1/workspace", "workspaceSnapshot", "", "", nil, 200))
	if profile := snap["profile"].(map[string]any); profile["user_id"] != p || profile["avatar_url"] != nil {
		t.Fatal(profile)
	}
	cursor := snap["cursor"].(string)
	exec(ctx, a.db, "DELETE FROM event_outbox")
	var bus eventbus.Bus = &eventbus.Memory{}
	if addr := os.Getenv("SKIFF_TEST_REDIS_ADDR"); addr != "" {
		bus = eventbus.Redis{Addr: addr, Password: os.Getenv("SKIFF_TEST_REDIS_PASSWORD"), Channel: "skiff:test-user-avatar:" + id()}
	}
	hub := &notification.Hub{}
	go hub.Run(ctx, bus)
	for !hub.Ready() {
		select {
		case <-ctx.Done():
			t.Fatal("SSE hub timed out")
		case <-time.After(10 * time.Millisecond):
		}
	}
	service := notification.Service{Hub: hub, Authenticate: func(*http.Request) (string, time.Time, bool) { return p, time.Now().Add(time.Hour), true }}
	sse := httptest.NewServer(service.Handler())
	defer sse.Close()
	readers := make([]*bufio.Scanner, 2)
	for i := range readers {
		req, err := http.NewRequestWithContext(ctx, "GET", sse.URL+"/notifications/stream", nil)
		must(err)
		response, err := sse.Client().Do(req)
		must(err)
		defer response.Body.Close()
		readers[i] = bufio.NewScanner(response.Body)
		if response.StatusCode != 200 || !readers[i].Scan() || readers[i].Text() != "event: ready" {
			t.Fatal("SSE not ready")
		}
	}
	assertEvent := func() {
		t.Helper()
		_, err := eventbus.DispatchBatch(ctx, a.db, bus)
		must(err)
		for _, reader := range readers {
			seen := false
			for reader.Scan() {
				line := reader.Text()
				if !strings.HasPrefix(line, "data: ") {
					continue
				}
				var event eventbus.Event
				must(json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event))
				if event.Type == "profile.updated" {
					if event.UserID != p || event.ResourceType != "profile" || event.ResourceID != p || bytes.Contains(event.Payload, []byte("avatar_file_id")) {
						t.Fatal(event)
					}
					seen = true
					break
				}
			}
			if !seen {
				t.Fatal("missing profile SSE", reader.Err())
			}
		}
	}
	raw := avatarImage(t, false, color.NRGBA{G: 255, A: 255})
	jpegRaw := avatarImage(t, true, color.NRGBA{B: 255, A: 255})
	call("PUT", "/api/v1/me/avatar", "putUserAvatar", "image/png", "", []byte("<svg/>"), 400)
	call("PUT", "/api/v1/me/avatar", "putUserAvatar", "image/png", "", make([]byte, userAvatarInputLimit+1), 413)
	rawOversize, oversizeType := avatarMultipart(t, make([]byte, userAvatarInputLimit+1))
	call("PUT", "/api/v1/me/avatar", "putUserAvatar", oversizeType, "", rawOversize, 413)
	f.check(t, 0)
	b, ctype := avatarMultipart(t, raw)
	first := readAvatarProfile(t, call("PUT", "/api/v1/me/avatar", "putUserAvatar", ctype, "", b, 200))
	if first.AvatarSHA256 == nil || first.AvatarUpdatedAt == nil || first.AvatarURL == nil || *first.AvatarURL != "/api/v1/users/"+p+"/avatar/"+*first.AvatarSHA256 {
		t.Fatal(first)
	}
	f.check(t, 1)
	dupe := readAvatarProfile(t, call("PUT", "/api/v1/me/avatar", "putUserAvatar", "image/png", "", raw, 200))
	if *dupe.AvatarSHA256 != *first.AvatarSHA256 || !dupe.AvatarUpdatedAt.Equal(*first.AvatarUpdatedAt) {
		t.Fatal("idempotency failed")
	}
	f.mu.Lock()
	if f.declarations != 1 {
		t.Fatal("duplicate upload")
	}
	f.mu.Unlock()
	assertEvent()
	delta := platformObject(t, call("GET", "/api/v1/workspace/delta?since="+url.QueryEscape(cursor), "workspaceDelta", "", "", nil, 200))
	if delta["resync_required"] != false || delta["profile"].(map[string]any)["avatar_sha256"] != *first.AvatarSHA256 || delta["default_upload_node_id"] != "cloud" || len(delta) != 5 || delta["host_schema_version"] != float64(1) {
		t.Fatal(delta)
	}
	cursor = delta["cursor"].(string)

	avatarURL := *first.AvatarURL
	tag := "\"" + *first.AvatarSHA256 + "\""
	w := call("GET", avatarURL, "readUserAvatar", "", "", nil, 200)
	if digest(w.Body.String()) != *first.AvatarSHA256 || w.Header().Get("Content-Type") != "image/png" ||
		w.Header().Get("Cache-Control") != "private, max-age=31536000, immutable" ||
		w.Header().Get("ETag") != tag || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Security-Policy") != "sandbox" || w.Header().Get("Vary") != "Authorization" {
		t.Fatal(w.Header())
	}
	if img, err := png.Decode(bytes.NewReader(w.Body.Bytes())); err != nil || img.Bounds().Dx() != 256 || img.Bounds().Dy() != 256 {
		t.Fatal("expected normalized PNG", err)
	}
	call("GET", avatarURL, "readUserAvatar", "", "", nil, 200)
	if w = call("GET", avatarURL, "readUserAvatar", "", "W/"+tag, nil, 304); w.Body.Len() != 0 {
		t.Fatal("304 body")
	}
	if w = call("HEAD", avatarURL, "headUserAvatar", "", "", nil, 200); w.Body.Len() != 0 || w.Header().Get("Content-Length") == "" {
		t.Fatal("HEAD response")
	}
	avatarRequest(t, a, "avatar-other", "GET", avatarURL, "readUserAvatar", "", "", nil, 404)
	avatarRequest(t, a, "avatar-other", "HEAD", avatarURL, "headUserAvatar", "", tag, nil, 404)
	call("GET", "/api/v1/users/"+p+"/avatar/"+strings.Repeat("a", 64), "readUserAvatar", "", "", nil, 404)
	call("GET", "/api/v1/users/"+other+"/avatar/"+*first.AvatarSHA256, "readUserAvatar", "", "", nil, 404)
	f.mu.Lock()
	if f.reads != 1 {
		t.Fatal("cache or auth bypassed", f.reads)
	}
	f.mu.Unlock()
	// Reject a transaction after remote retention and verify compensation.
	exec(ctx, a.db, `CREATE FUNCTION reject_avatar() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test rollback'; END $$;
		CREATE TRIGGER reject_avatar BEFORE UPDATE OF avatar_file_id ON users FOR EACH ROW EXECUTE FUNCTION reject_avatar()`)
	call("PUT", "/api/v1/me/avatar", "putUserAvatar", "image/jpeg", "", jpegRaw, 500)
	exec(ctx, a.db, "DROP TRIGGER reject_avatar ON users; DROP FUNCTION reject_avatar()")
	f.check(t, 1)
	if !getProfile().AvatarUpdatedAt.Equal(*first.AvatarUpdatedAt) || exists(ctx, a.db, "SELECT 1 FROM user_avatar_cleanup") {
		t.Fatal("rollback altered profile or left pending cleanup")
	}
	old := readUserProfile(ctx, a.db, p)
	second := readAvatarProfile(t, call("PUT", "/api/v1/me/avatar", "putUserAvatar", "image/jpeg", "", jpegRaw, 200))
	if *second.AvatarSHA256 == *first.AvatarSHA256 || !second.AvatarUpdatedAt.After(*first.AvatarUpdatedAt) {
		t.Fatal(second)
	}
	f.check(t, 1)
	f.mu.Lock()
	_, oldExists := f.objects[old.object.ID]
	deletes, releases := f.deletes, f.releases
	f.mu.Unlock()
	if oldExists || deletes != 2 || releases != 2 {
		t.Fatal("old and rolled-back objects must be released/deleted", deletes, releases)
	}
	if _, ok := a.userAvatarCache.get(p + ":" + *first.AvatarSHA256); ok {
		t.Fatal("old cache not invalidated")
	}
	call("GET", avatarURL, "readUserAvatar", "", tag, nil, 404)
	assertEvent()
	delta = platformObject(t, call("GET", "/api/v1/workspace/delta?since="+url.QueryEscape(cursor), "workspaceDelta", "", "", nil, 200))
	if delta["profile"].(map[string]any)["avatar_sha256"] != *second.AvatarSHA256 {
		t.Fatal(delta)
	}

	// A remote cleanup failure cannot resurrect an old fingerprint. Durable
	// retry restores retention on failure and removes the object later.
	obj := readUserProfile(ctx, a.db, p).object
	f.mu.Lock()
	f.failDeleteID = obj.ID
	f.mu.Unlock()
	deleted := readAvatarProfile(t, call("DELETE", "/api/v1/me/avatar", "deleteUserAvatar", "", "", nil, 200))
	if deleted.AvatarURL != nil || deleted.AvatarSHA256 != nil || deleted.AvatarUpdatedAt != nil {
		t.Fatal(deleted)
	}
	call("GET", *second.AvatarURL, "readUserAvatar", "", "", nil, 404)
	call("DELETE", "/api/v1/me/avatar", "deleteUserAvatar", "", "", nil, 200)
	f.check(t, 1)
	if !exists(ctx, a.db, "SELECT 1 FROM user_avatar_cleanup WHERE file_id=$1", obj.ID) {
		t.Fatal("missing durable cleanup")
	}
	call("PUT", "/api/v1/me/avatar", "putUserAvatar", "image/png", "", raw, 503)
	f.mu.Lock()
	f.failDeleteID = ""
	f.mu.Unlock()
	exec(ctx, a.db, "UPDATE user_avatar_cleanup SET next_attempt_at=now()")
	must(a.sweepUserAvatarCleanup(ctx))
	f.check(t, 0)
	assertEvent()
	if getProfile().AvatarURL != nil {
		t.Fatal("default profile not restored")
	}

	// SQL account deletion cascades the profile and preserves cleanup intent.
	bare := id()
	exec(ctx, a.db, "INSERT INTO users(id,subject) VALUES($1,'bare-account')", bare)
	avatarRequest(t, a, "bare-account", "PUT", "/api/v1/me/avatar", "putUserAvatar", "image/png", "", raw, 200)
	exec(ctx, a.db, "DELETE FROM users WHERE id=$1", bare)
	if exists(ctx, a.db, "SELECT 1 FROM users WHERE id=$1", bare) || !exists(ctx, a.db, "SELECT 1 FROM user_avatar_cleanup WHERE user_id=$1", bare) {
		t.Fatal("account cascade cleanup missing")
	}
	must(a.sweepUserAvatarCleanup(ctx))
	f.check(t, 0)
}

func TestUserAvatarDirectoryReconciliation(t *testing.T) {
	a := platformTestApp(t)
	p := a.initUser(context.Background(), "avatar-owner")
	f := avatarFixture(t, a)
	raw := avatarImage(t, false, color.NRGBA{G: 255, A: 255})
	avatarRequest(t, a, "avatar-owner", "PUT", "/api/v1/me/avatar", "putUserAvatar", "image/png", "", raw, 200)
	var status atomic.Int32
	var plain404 atomic.Bool
	directory := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/token" {
			client, secret, ok := r.BasicAuth()
			if !ok || client != userAvatarDirectoryClient || secret != "directory-fixture" || r.FormValue("resource") != a.issuer+"/api/directory" || r.FormValue("scope") != "identity.directory.read" {
				t.Error("incorrect read-only directory token")
				w.WriteHeader(400)
				return
			}
			jsonOut(w, 200, map[string]any{"access_token": "directory-token", "expires_in": 3600})
			return
		}
		if r.URL.Path != "/api/directory/users" || r.URL.Query().Get("sub") != "avatar-owner" || r.Header.Get("Authorization") != "Bearer directory-token" {
			t.Error("incorrect directory check")
			w.WriteHeader(403)
			return
		}
		if plain404.Load() {
			http.NotFound(w, r)
			return
		}
		if status.Load() == 200 {
			jsonOut(w, 200, map[string]any{"issuer": a.issuer, "sub": "avatar-owner", "disabled": true})
			return
		}
		if status.Load() == 404 {
			jsonOut(w, 404, map[string]string{"error": "user_not_found"})
			return
		}
		jsonOut(w, int(status.Load()), map[string]string{"error": "directory_unavailable"})
	}))
	defer directory.Close()
	t.Setenv("FILE_IDENTITY_URL", directory.URL)
	t.Setenv("IDENTITY_INTERNAL_URL", directory.URL)
	t.Setenv("USER_AVATAR_DIRECTORY_CLIENT_SECRET", "directory-fixture")
	ctx := context.Background()
	for _, code := range []int{200, 503, 401, 403} {
		status.Store(int32(code))
		_, err := a.reconcileDeletedUserAvatars(ctx, "")
		if (code == 200) != (err == nil) || readUserProfile(ctx, a.db, p).object.ID == "" {
			t.Fatal("disabled/transient account incorrectly removed", code, err)
		}
	}
	status.Store(404)
	plain404.Store(true)
	if _, err := a.reconcileDeletedUserAvatars(ctx, ""); err == nil || readUserProfile(ctx, a.db, p).object.ID == "" {
		t.Fatal("proxy 404 accepted as deletion")
	}
	plain404.Store(false)
	_, err := a.reconcileDeletedUserAvatars(ctx, "")
	must(err)
	if readUserProfile(ctx, a.db, p).object.ID != "" {
		t.Fatal("deleted Identity owner still has avatar")
	}
	must(a.sweepUserAvatarCleanup(ctx))
	f.check(t, 0)
	if !exists(ctx, a.db, "SELECT 1 FROM users WHERE id=$1", p) {
		t.Fatal("unrelated Core account deletion")
	}
}

func TestUserAvatarLRUBounds(t *testing.T) {
	var c userAvatarLRU
	for i := range 65 {
		c.put(userAvatarCacheEntry{key: string(rune(i)), mime: "image/png", body: []byte{42}})
	}
	if _, ok := c.get(string(rune(0))); ok || len(c.items) != 64 {
		t.Fatal("entry capacity")
	}
	for i := range 33 {
		c.put(userAvatarCacheEntry{key: string(rune(100 + i)), mime: "image/png", body: make([]byte, 512<<10)})
	}
	if c.bytes > userAvatarCacheBytes || len(c.items) > 32 {
		t.Fatal("byte capacity")
	}
	if _, ok := c.get(string(rune(100))); ok {
		t.Fatal("oldest entry not evicted")
	}
}

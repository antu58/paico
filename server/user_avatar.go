package main

import (
	"bytes"
	"container/list"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/server/internal/region"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	userAvatarNamespace    = "skiff-user-avatars"
	userAvatarWorkload     = "workload:wld_skiff_user_avatars"
	userAvatarClient       = "skiff-user-avatars"
	userAvatarInputLimit   = 2 << 20
	userAvatarLimit        = 512 << 10
	userAvatarDimension    = 256
	userAvatarMaxPixels    = 16 << 20
	userAvatarCacheEntries = 64
	userAvatarCacheBytes   = 16 << 20
)

// Bound the aggregate allocation from compressed images, not only the HTTP
// payload. Reject oversized dimensions before the full decoder allocates.
// One 16-megapixel decode can allocate up to 128 MiB for 16-bit PNG.
// Keep this bounded inside the Core container's 512 MiB memory limit.
var userAvatarDecoders = make(chan struct{}, 1)

func avatarBody(w http.ResponseWriter, r *http.Request) []byte {
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.Header.Get("Content-Type") != "" {
		require(err == nil, 400, "invalid content type")
	}
	read := func(reader io.Reader) []byte {
		b, err := io.ReadAll(io.LimitReader(reader, userAvatarInputLimit+1))
		var over *http.MaxBytesError
		require(!errors.As(err, &over) && len(b) <= userAvatarInputLimit, 413, "avatar input too large")
		require(err == nil, 400, "invalid avatar body")
		return b
	}
	if media != "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, userAvatarInputLimit)
		return read(r.Body)
	}
	// A modest envelope allowance preserves the same per-image limit. No
	// temporary multipart files, arbitrary fields or duplicate uploads.
	r.Body = http.MaxBytesReader(w, r.Body, userAvatarInputLimit+(64<<10))
	reader := multipart.NewReader(r.Body, params["boundary"])
	part, err := reader.NextPart()
	var over *http.MaxBytesError
	require(!errors.As(err, &over), 413, "avatar request too large")
	require(err == nil && part.FormName() == "file", 400, "avatar file required")
	b := read(part)
	_, err = reader.NextPart()
	require(!errors.As(err, &over), 413, "avatar request too large")
	require(err == io.EOF, 400, "exactly one avatar file required")
	return b
}

func normalizeUserAvatar(ctx context.Context, b []byte) ([]byte, error) {
	select {
	case userAvatarDecoders <- struct{}{}:
		defer func() { <-userAvatarDecoders }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if len(b) == 0 || len(b) > userAvatarInputLimit {
		return nil, fmt.Errorf("invalid avatar input size")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || (format != "png" && format != "jpeg" && format != "webp") ||
		cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 ||
		int64(cfg.Width)*int64(cfg.Height) > userAvatarMaxPixels {
		return nil, fmt.Errorf("invalid or oversized raster image")
	}
	src, decoded, err := image.Decode(bytes.NewReader(b))
	if err != nil || decoded != format || src.Bounds().Dx() != cfg.Width || src.Bounds().Dy() != cfg.Height {
		return nil, fmt.Errorf("invalid raster image")
	}
	bounds := src.Bounds()
	side := min(bounds.Dx(), bounds.Dy())
	x, y := bounds.Min.X+(bounds.Dx()-side)/2, bounds.Min.Y+(bounds.Dy()-side)/2
	crop := image.Rect(x, y, x+side, y+side)
	size := min(side, userAvatarDimension)
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, draw.Src, nil)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, dst); err != nil || encoded.Len() > userAvatarLimit {
		return nil, fmt.Errorf("avatar encoding failed")
	}
	// Only pixels survive: no client filenames, EXIF, color profiles or
	// appended non-image data enter File Platform.
	return encoded.Bytes(), nil
}

type userProfile struct {
	PreferredLocale   *string    `json:"preferred_locale"`
	PreferredTimezone *string    `json:"preferred_timezone"`
	DefaultLocale     string     `json:"default_locale"`
	DefaultTimezone   string     `json:"default_timezone"`
	UserID            string     `json:"user_id"`
	AvatarURL         *string    `json:"avatar_url"`
	AvatarSHA256      *string    `json:"avatar_sha256"`
	AvatarUpdatedAt   *time.Time `json:"avatar_updated_at"`
}

type userAvatarRecord struct {
	profile userProfile
	object  attachmentObject
	mime    string
}

func readUserProfile(ctx context.Context, q querier, user string) userAvatarRecord {
	record := userAvatarRecord{profile: userProfile{UserID: user, DefaultLocale: region.DefaultLocale(), DefaultTimezone: region.DefaultZone().String()}}
	var updated sql.NullTime
	var hash string
	err := q.QueryRowContext(ctx, `SELECT coalesce(avatar_file_id,''),coalesce(avatar_sha256,''),coalesce(avatar_mime,''),avatar_updated_at,
		coalesce(avatar_batch_id,''),coalesce(avatar_upload_id,''),preferred_locale,preferred_timezone FROM user_profiles WHERE user_id=$1`, user).
		Scan(&record.object.ID, &hash, &record.mime, &updated, &record.object.BatchID, &record.object.UploadID, &record.profile.PreferredLocale, &record.profile.PreferredTimezone)
	if err == sql.ErrNoRows {
		return record
	}
	must(err)
	if record.object.ID != "" {
		record.object.SHA256 = hash
		url := "/api/v1/users/" + user + "/avatar/" + hash
		record.profile.AvatarURL, record.profile.AvatarSHA256, record.profile.AvatarUpdatedAt = &url, &hash, &updated.Time
	}
	return record
}

func (a *app) getUserProfile(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	jsonOut(w, http.StatusOK, readUserProfile(r.Context(), a.db, who(r).UserID).profile)
}

func userAvatarHolder(user, hash string) string { return "user-avatar:" + user + ":" + hash }

func (a *app) userAvatarToken(ctx context.Context) (string, error) {
	return a.userAvatarIdentity.workloadToken(ctx, userAvatarClient, a.issuer+"/api/files", "file.seed", os.Getenv("FILE_SEED_CLIENT_SECRET"))
}

func (a *app) putUserAvatar(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	content, err := normalizeUserAvatar(ctx, avatarBody(w, r))
	require(err == nil, 400, "invalid or oversized raster image")
	hash := digest(string(content))
	// Use the existing account advisory lock on a dedicated connection so
	// the upload intent can commit independently before remote retention.
	conn, unlock := a.attachmentDeletionConn(ctx, p.UserID)
	defer unlock()
	require(a.owner(ctx, conn, p), 403, "user access denied")
	old := readUserProfile(ctx, conn, p.UserID)
	if old.object.SHA256 == hash {
		jsonOut(w, 200, old.profile)
		return
	}
	// A profile has a separate fixed 512 KiB allowance. Do not accumulate
	// retired retained objects if the remote service is failing cleanup.
	require(!exists(ctx, conn, "SELECT 1 FROM user_avatar_cleanup WHERE user_id=$1", p.UserID), 503, "avatar storage cleanup pending")
	token, err := a.userAvatarToken(ctx)
	require(err == nil, 503, "avatar storage unavailable")
	key := id()
	var object attachmentObject
	var committed bool
	defer func() {
		if !committed && object.valid() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			// If COMMIT's reply was lost, the intent was removed atomically
			// with the new profile; never delete a referenced object.
			a.tryUserAvatarCleanup(cleanupCtx, conn, object.ID)
		}
	}()
	err = storeManagedFile(ctx, token, managedFileSpec{
		namespace: userAvatarNamespace, reference: "skiff:user-avatar:" + p.UserID,
		key: key, role: "avatar", filename: hash + ".png", mime: "image/png",
		idempotencyKey: "skiff-user-avatar-" + key, holder: userAvatarHolder(p.UserID, hash),
	}, content, func(f attachmentObject) error {
		object = f
		_, err := conn.ExecContext(ctx, `INSERT INTO user_avatar_cleanup(file_id,user_id,batch_id,upload_id,sha256) VALUES($1,$2,$3,$4,$5)`, f.ID, p.UserID, f.BatchID, f.UploadID, hash)
		if err != nil {
			// No permanent retain has occurred yet; compensate immediately.
			clean, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			if deleteManagedFile(clean, token, f, userAvatarHolder(p.UserID, hash), userAvatarNamespace, "skiff uncommitted avatar") != nil {
				log.Print("avatar declaration compensation deferred to File Platform expiry")
			}
		}
		return err
	})
	require(err == nil, 503, "avatar storage unavailable")
	var profile userProfile
	tx(ctx, conn, func(t *sql.Tx) {
		// Fence a direct SQL account deletion as well as Core account writes.
		var subject string
		must(t.QueryRowContext(ctx, "SELECT subject FROM users WHERE id=$1 FOR UPDATE", p.UserID).Scan(&subject))
		require(subject == p.Subject, 403, "user access denied")
		exec(ctx, t, `INSERT INTO user_profiles(user_id,avatar_file_id,avatar_sha256,avatar_mime,avatar_updated_at,avatar_batch_id,avatar_upload_id)
			VALUES($1,$2,$3,'image/png',clock_timestamp(),$4,$5)
			ON CONFLICT(user_id) DO UPDATE SET avatar_file_id=excluded.avatar_file_id,avatar_sha256=excluded.avatar_sha256,
			avatar_mime=excluded.avatar_mime,avatar_updated_at=excluded.avatar_updated_at,avatar_batch_id=excluded.avatar_batch_id,
			avatar_upload_id=excluded.avatar_upload_id,updated_at=clock_timestamp()`, p.UserID, object.ID, hash, object.BatchID, object.UploadID)
		exec(ctx, t, "DELETE FROM user_avatar_cleanup WHERE file_id=$1", object.ID)
		profile = readUserProfile(ctx, t, p.UserID).profile
	})
	committed = true
	a.retireUserAvatar(conn, p.UserID, old)
	jsonOut(w, 200, profile)
}

func (a *app) deleteUserAvatar(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	conn, unlock := a.attachmentDeletionConn(ctx, p.UserID)
	defer unlock()
	var old userAvatarRecord
	var profile userProfile
	tx(ctx, conn, func(t *sql.Tx) {
		require(a.owner(ctx, t, p), 403, "user access denied")
		old = readUserProfile(ctx, t, p.UserID)
		if old.object.ID != "" {
			exec(ctx, t, `UPDATE user_profiles SET avatar_file_id=NULL,avatar_sha256=NULL,avatar_mime=NULL,
				avatar_updated_at=NULL,avatar_batch_id=NULL,avatar_upload_id=NULL,updated_at=clock_timestamp() WHERE user_id=$1`, p.UserID)
		}
		profile = readUserProfile(ctx, t, p.UserID).profile
	})
	a.retireUserAvatar(conn, p.UserID, old)
	jsonOut(w, 200, profile)
}

func (a *app) retireUserAvatar(conn *sql.Conn, user string, old userAvatarRecord) {
	if old.object.ID == "" {
		return
	}
	a.userAvatarCache.remove(user + ":" + old.object.SHA256)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	a.tryUserAvatarCleanup(ctx, conn, old.object.ID)
}

// Called under the account lock. Failure leaves a durable intent for the
// background worker; no file object is ever deleted before the DB stops
// referencing it. Exact producer/namespace/batch/upload conditions are
// enforced by the shared File Platform deletion mechanism.
func (a *app) cleanUserAvatar(ctx context.Context, q querier, fileID string) error {
	var user, hash string
	object := attachmentObject{ID: fileID}
	err := q.QueryRowContext(ctx, `SELECT user_id,batch_id,upload_id,sha256 FROM user_avatar_cleanup c WHERE file_id=$1
		AND NOT EXISTS (SELECT 1 FROM user_profiles p WHERE p.avatar_file_id=c.file_id)`, fileID).Scan(&user, &object.BatchID, &object.UploadID, &hash)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	a.userAvatarCache.remove(user + ":" + hash)
	token, err := a.userAvatarToken(ctx)
	if err != nil {
		return err
	}
	if err = deleteManagedFile(ctx, token, object, userAvatarHolder(user, hash), userAvatarNamespace, "skiff user avatar removed"); err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, "DELETE FROM user_avatar_cleanup WHERE file_id=$1", fileID)
	return err
}

func (a *app) tryUserAvatarCleanup(ctx context.Context, q querier, fileID string) {
	if err := a.cleanUserAvatar(ctx, q, fileID); err != nil {
		log.Print("user avatar cleanup deferred")
		_, _ = q.ExecContext(ctx, "UPDATE user_avatar_cleanup SET next_attempt_at=now()+interval '30 seconds' WHERE file_id=$1", fileID)
	}
}

func (a *app) sweepUserAvatarCleanup(ctx context.Context) error {
	rows, err := a.db.QueryContext(ctx, "SELECT user_id,file_id FROM user_avatar_cleanup WHERE next_attempt_at<=now() ORDER BY next_attempt_at,file_id LIMIT 16")
	if err != nil {
		return err
	}
	var candidates [][2]string
	for rows.Next() {
		var item [2]string
		if err = rows.Scan(&item[0], &item[1]); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, item := range candidates {
		if err = ctx.Err(); err != nil {
			return err
		}
		func() {
			work, cancel := context.WithTimeout(ctx, 45*time.Second)
			defer cancel()
			t, err := a.db.BeginTx(work, nil)
			if err != nil {
				return
			}
			defer t.Rollback()
			var acquired bool
			if t.QueryRowContext(work, "SELECT pg_try_advisory_xact_lock(hashtextextended($1,1))", item[0]).Scan(&acquired) != nil || !acquired {
				return
			}
			a.tryUserAvatarCleanup(work, t, item[1])
			_ = t.Commit()
		}()
	}
	return nil
}

func (a *app) runUserAvatarCleanup(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		if err := a.sweepUserAvatarCleanup(ctx); err != nil && ctx.Err() == nil {
			log.Print("user avatar cleanup sweep deferred")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type userAvatarCacheEntry struct {
	key, mime string
	body      []byte
}
type userAvatarLRU struct {
	mu    sync.Mutex
	items map[string]*list.Element
	order list.List
	bytes int
}

func (c *userAvatarLRU) get(key string) (userAvatarCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item := c.items[key]
	if item == nil {
		return userAvatarCacheEntry{}, false
	}
	c.order.MoveToFront(item)
	return item.Value.(userAvatarCacheEntry), true
}
func (c *userAvatarLRU) removeLocked(item *list.Element) {
	if item == nil {
		return
	}
	entry := item.Value.(userAvatarCacheEntry)
	delete(c.items, entry.key)
	c.bytes -= len(entry.body)
	c.order.Remove(item)
}
func (c *userAvatarLRU) remove(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removeLocked(c.items[key])
}
func (c *userAvatarLRU) put(entry userAvatarCacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = map[string]*list.Element{}
	}
	c.removeLocked(c.items[entry.key])
	c.items[entry.key] = c.order.PushFront(entry)
	c.bytes += len(entry.body)
	for c.order.Len() > userAvatarCacheEntries || c.bytes > userAvatarCacheBytes {
		c.removeLocked(c.order.Back())
	}
}

// Keep the authorization boundary explicit for a future shared-group policy.
// In stage 1 only the authenticated owning account may read/cache its avatar.
func (a *app) canReadUserAvatar(ctx context.Context, q querier, p actor, user string) bool {
	return user == p.UserID && a.owner(ctx, q, p)
}

func (a *app) userAvatarContent(w http.ResponseWriter, r *http.Request) {
	p, ctx := who(r), r.Context()
	user, hash := r.PathValue("userId"), r.PathValue("sha256")
	require(validID.MatchString(user), 404, "avatar not found")
	require(validAvatarHash(hash), 404, "avatar not found")
	require(a.canReadUserAvatar(ctx, a.db, p, user), 404, "avatar not found")
	var entry userAvatarCacheEntry
	// Authorize and compare the current DB fingerprint even on a cache hit.
	// The account lock also serializes misses with replacement/deletion.
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		require(a.canReadUserAvatar(ctx, t, p, user), 404, "avatar not found")
		record := readUserProfile(ctx, t, user)
		require(record.object.ID != "" && record.object.SHA256 == hash, 404, "avatar not found")
		key := user + ":" + hash
		var ok bool
		entry, ok = a.userAvatarCache.get(key)
		if ok {
			return
		}
		token, err := a.userAvatarToken(ctx)
		require(err == nil, 503, "avatar storage unavailable")
		body, err := readManagedFile(ctx, token, record.object.ID, userAvatarLimit)
		require(err == nil && len(body) > 0 && digest(string(body)) == hash && http.DetectContentType(body) == record.mime, 503, "avatar content unavailable")
		entry = userAvatarCacheEntry{key: key, mime: record.mime, body: body}
		a.userAvatarCache.put(entry)
	})
	header := w.Header()
	etag := "\"" + hash + "\""
	header.Set("Cache-Control", "private, max-age=31536000, immutable")
	header.Set("Vary", "Authorization")
	header.Set("ETag", etag)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "sandbox")
	header.Set("Content-Type", entry.mime)
	for _, value := range r.Header.Values("If-None-Match") {
		for _, tag := range strings.Split(value, ",") {
			tag = strings.TrimSpace(tag)
			if tag == "*" || strings.TrimPrefix(tag, "W/") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
	}
	header.Set("Content-Length", strconv.Itoa(len(entry.body)))
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		_, _ = w.Write(entry.body)
	}
}

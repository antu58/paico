package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

//go:embed assets/flat-bot-avatars/*.png
var avatarSeeds embed.FS

const maxAvatarBytes = 256 * 1024

type avatarAsset struct {
	ID          string `json:"id"`
	FileID      string `json:"file_id"`
	Filename    string `json:"filename"`
	Protected   bool   `json:"protected"`
	Hash        string `json:"-"`
	ExclusiveTo string `json:"exclusive_to,omitempty"`
}
type avatarFile struct {
	ID           string `json:"id"`
	ItemKey      string `json:"itemKey"`
	BatchID      string `json:"batchId"`
	SHA256       string `json:"sha256"`
	Status       string `json:"status"`
	OriginalName string `json:"originalName"`
}
type avatarTicket struct {
	Asset avatarAsset
	Token string
	Until time.Time
}
type avatarStore struct {
	mu          sync.Mutex
	catalog     map[string]avatarAsset
	legacyFiles map[string]avatarAsset // historical retained WebP and PNG, by file ID; never in the selectable pool
	tickets     map[string]avatarTicket
	token       string
	expires     time.Time
}

func newAvatarStore() *avatarStore {
	return &avatarStore{catalog: map[string]avatarAsset{}, legacyFiles: map[string]avatarAsset{}, tickets: map[string]avatarTicket{}}
}

func avatarCatalogComplete(catalog map[string]avatarAsset) bool {
	if len(catalog) != len(canonicalAvatarIDs) {
		return false
	}
	files := map[string]bool{}
	for _, id := range canonicalAvatarIDs {
		asset, ok := catalog[id]
		if !ok || asset.ID != id || asset.FileID == "" || files[asset.FileID] ||
			!asset.Protected || !validAvatarHash(asset.Hash) ||
			asset.Filename != strings.TrimPrefix(id, avatarPrefix)+"-"+asset.Hash+".png" {
			return false
		}
		files[asset.FileID] = true
	}
	return true
}
func (a *app) avatarReady() bool {
	if a.avatars == nil {
		return false
	}
	a.avatars.mu.Lock()
	defer a.avatars.mu.Unlock()
	return avatarCatalogComplete(a.avatars.catalog)
}
func (a *app) avatarAsset(id string) avatarAsset {
	require(a.avatars != nil, 503, "avatar catalog unavailable")
	a.avatars.mu.Lock()
	defer a.avatars.mu.Unlock()
	asset, ok := a.avatars.catalog[id]
	require(ok, 503, "avatar catalog unavailable")
	return asset
}
func (a *app) avatarByFile(file string) (avatarAsset, bool) {
	if a.avatars == nil {
		return avatarAsset{}, false
	}
	a.avatars.mu.Lock()
	defer a.avatars.mu.Unlock()
	for _, asset := range a.avatars.catalog {
		if asset.FileID == file {
			return asset, true
		}
	}
	asset, ok := a.avatars.legacyFiles[file]
	return asset, ok
}

func validAvatarHash(hash string) bool {
	_, err := hex.DecodeString(hash)
	return len(hash) == 64 && err == nil && hash == strings.ToLower(hash)
}

func avatarMIME(filename string, body []byte) string {
	if len(body) > maxAvatarBytes {
		return ""
	}
	mime := http.DetectContentType(body)
	if (strings.HasSuffix(filename, ".png") && mime == "image/png") ||
		(strings.HasSuffix(filename, ".webp") && mime == "image/webp") {
		return mime
	}
	return ""
}

// Only previously completed system presets are eligible for historical reads.
// Keep this separate from the new flat catalog so an old download link does
// not make an old artwork version visible in the picker.
func historicalAvatarFiles(files []avatarFile) map[string]avatarAsset {
	legacy := map[string]avatarAsset{}
	for _, file := range files {
		id := avatarPrefix + file.ItemKey
		_, alias := legacyAvatarIDs[id]
		_, canonical := NormalizeBotAvatarID(id)
		legacyWebP := alias && file.OriginalName == file.ItemKey+"-"+file.SHA256+".webp"
		historicalPNG := canonical && !alias && file.OriginalName == file.ItemKey+"-"+file.SHA256+".png"
		if (!legacyWebP && !historicalPNG) || file.ID == "" || file.Status != "COMPLETED" || !validAvatarHash(file.SHA256) {
			continue
		}
		legacy[file.ID] = avatarAsset{ID: id, FileID: file.ID, Filename: file.OriginalName, Protected: true, Hash: file.SHA256}
	}
	return legacy
}

var fileHTTP = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func fileCall(ctx context.Context, method, target, token string, body []byte, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := fileHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("file platform HTTP %d for %s", resp.StatusCode, method)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
}
func (a *app) seedToken(ctx context.Context) (string, error) {
	a.avatars.mu.Lock()
	defer a.avatars.mu.Unlock()
	if a.avatars.token != "" && time.Until(a.avatars.expires) > 30*time.Second {
		return a.avatars.token, nil
	}
	form := url.Values{"grant_type": {"client_credentials"}, "resource": {a.issuer + "/api/files"}, "scope": {"file.seed"}}
	req, err := http.NewRequestWithContext(ctx, "POST", os.Getenv("FILE_IDENTITY_URL")+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth("skiff-avatar-seed", os.Getenv("FILE_SEED_CLIENT_SECRET"))
	resp, err := fileHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("file workload token HTTP %d", resp.StatusCode)
	}
	var data struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&data); err != nil || data.AccessToken == "" {
		return "", fmt.Errorf("invalid file token response")
	}
	a.avatars.token = data.AccessToken
	a.avatars.expires = time.Now().Add(time.Duration(data.ExpiresIn) * time.Second)
	return data.AccessToken, nil
}
func fileJSON(ctx context.Context, method, path, token string, value any, extra map[string]string) ([]byte, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{"Content-Type": "application/json"}
	for k, v := range extra {
		headers[k] = v
	}
	return fileCall(ctx, method, os.Getenv("FILE_CONTROL_URL")+path, token, b, headers)
}
func (a *app) seedAvatars(ctx context.Context) error {
	token, err := a.seedToken(ctx)
	if err != nil {
		return err
	}
	b, err := fileJSON(ctx, "GET", "/v1/files?namespace=skiff-system-avatars&limit=100", token, nil, nil)
	if err != nil {
		return err
	}
	var listed struct {
		Items []avatarFile `json:"items"`
	}
	if err = json.Unmarshal(b, &listed); err != nil {
		return err
	}
	catalog := map[string]avatarAsset{}
	for _, id := range mascotIDs {
		content, err := avatarSeeds.ReadFile("assets/flat-bot-avatars/" + id + ".png")
		if err != nil {
			return err
		}
		sum := digest(string(content))
		filename := id + "-" + sum + ".png"
		if avatarMIME(filename, content) != "image/png" {
			return fmt.Errorf("invalid PNG seed for avatar %s", id)
		}
		var file avatarFile
		for _, f := range listed.Items {
			if f.ItemKey == id && f.Status == "COMPLETED" && f.SHA256 == sum && f.OriginalName == filename {
				file = f
				break
			}
		}
		if file.ID == "" {
			declaration := map[string]any{"namespace": "skiff-system-avatars", "originalSource": map[string]string{"reference": "skiff:system-avatars"}, "files": []any{map[string]any{"itemKey": id, "role": "avatar", "originalName": filename, "mimeType": "image/png", "sizeBytes": len(content), "expectedChecksum": map[string]string{"algorithm": "sha256", "value": sum}}}}
			b, err := fileJSON(ctx, "POST", "/v1/batches", token, declaration, map[string]string{"Idempotency-Key": "skiff-avatar-" + id + "-" + sum})
			if err != nil {
				return err
			}
			var created struct {
				Files []struct {
					File   avatarFile `json:"file"`
					Upload struct {
						ID     string `json:"id"`
						Status string `json:"status"`
					} `json:"upload"`
					Credential struct {
						Token string `json:"token"`
					} `json:"uploadCredential"`
				} `json:"files"`
			}
			if err = json.Unmarshal(b, &created); err != nil || len(created.Files) != 1 {
				return fmt.Errorf("invalid file batch response")
			}
			f := created.Files[0]
			file = f.File
			if file.Status != "COMPLETED" {
				if f.Upload.Status == "OPEN" {
					if _, err = fileCall(ctx, "PUT", os.Getenv("FILE_DATA_URL")+"/v1/uploads/"+f.Upload.ID+"/chunks/0", f.Credential.Token, content, map[string]string{"Content-Type": "application/octet-stream", "X-Chunk-SHA256": sum}); err != nil {
						return err
					}
					if _, err = fileCall(ctx, "POST", os.Getenv("FILE_DATA_URL")+"/v1/uploads/"+f.Upload.ID+"/complete", f.Credential.Token, nil, nil); err != nil {
						return err
					}
				}
				for attempt := 0; attempt < 100; attempt++ {
					b, err = fileJSON(ctx, "GET", "/v1/files/"+file.ID, token, nil, nil)
					if err != nil {
						return err
					}
					if err = json.Unmarshal(b, &file); err != nil {
						return err
					}
					if file.Status == "COMPLETED" {
						break
					}
					if file.Status == "FAILED" || file.Status == "DELETED" {
						return fmt.Errorf("avatar file failed verification")
					}
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(100 * time.Millisecond):
					}
				}
			}
		}
		if file.ID == "" || file.BatchID == "" || file.Status != "COMPLETED" || file.SHA256 != sum {
			return fmt.Errorf("avatar file not complete")
		}
		if _, err = fileJSON(ctx, "POST", "/v1/batches/"+file.BatchID+"/complete", token, map[string]any{}, nil); err != nil {
			return err
		}
		if _, err = fileJSON(ctx, "POST", "/v1/files/"+file.ID+"/retain", token, map[string]any{"permanent": true, "holder": "skiff-system-avatar:" + id}, nil); err != nil {
			return err
		}
		asset := avatarAsset{ID: avatarPrefix + id, FileID: file.ID, Filename: filename, Protected: true, Hash: sum}
		if asset.ID == ellaAvatarID {
			asset.ExclusiveTo = "ella"
		}
		catalog[asset.ID] = asset
	}
	// All presets must be retained before updating any Bot reference or exposing
	// the catalog. The original migration remains immutable.
	if err = a.backfillBotAvatars(ctx, catalog); err != nil {
		return err
	}
	a.avatars.mu.Lock()
	a.avatars.catalog = catalog
	a.avatars.legacyFiles = historicalAvatarFiles(listed.Items)
	a.avatars.mu.Unlock()
	return nil
}

// Canonical IDs win over stale file pointers. Legacy aliases map one-to-one;
// unknown stored IDs resolve to the appropriate default. Include soft-deleted Bots
// and avoid no-op UPDATEs (which would otherwise emit workspace events).
func (a *app) backfillBotAvatars(ctx context.Context, catalog map[string]avatarAsset) error {
	if !avatarCatalogComplete(catalog) {
		return fmt.Errorf("cannot backfill an incomplete avatar catalog")
	}
	assets := make([]avatarAsset, 0, len(canonicalAvatarIDs))
	for _, id := range canonicalAvatarIDs {
		assets = append(assets, catalog[id])
	}
	encodedAssets, err := json.Marshal(assets)
	if err != nil {
		return err
	}
	encodedAliases, err := json.Marshal(avatarAliases)
	if err != nil {
		return err
	}
	t, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	// Record the one-time legacy default upgrade in existing platform settings.
	// Subsequent restarts must not overwrite an Ella who explicitly chose cloudlet.
	marker, err := t.ExecContext(ctx, "INSERT INTO platform_settings(key,value) VALUES('ella_avatar_v1','true') ON CONFLICT DO NOTHING")
	if err != nil {
		return err
	}
	inserted, err := marker.RowsAffected()
	if err != nil {
		return err
	}
	_, err = t.ExecContext(ctx, `
		UPDATE bots AS b
		SET avatar=c.id, avatar_file_id=c.file_id, avatar_filename=c.filename
		FROM jsonb_to_recordset($1::jsonb) AS c(id text, file_id text, filename text)
		WHERE c.id=CASE
		    WHEN b.is_protected AND ($2::jsonb ->> b.avatar IS NULL
		        OR ($5::boolean AND $2::jsonb ->> b.avatar = $3::text)) THEN $4::text
		    WHEN NOT b.is_protected AND b.avatar=$4::text THEN $3::text
		    ELSE COALESCE($2::jsonb ->> b.avatar, $3::text)
		  END
		  AND (b.avatar,b.avatar_file_id,b.avatar_filename)
		      IS DISTINCT FROM (c.id,c.file_id,c.filename)
	`, string(encodedAssets), string(encodedAliases), defaultBotAvatarID, ellaAvatarID, inserted == 1)
	if err != nil {
		return err
	}
	return t.Commit()
}
func (a *app) runAvatarSeed() {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		err := a.seedAvatars(ctx)
		cancel()
		if err == nil {
			log.Printf("system avatar catalog ready (%d retained files)", len(mascotIDs))
			return
		}
		log.Printf("system avatar initialization: %v", err)
		time.Sleep(3 * time.Second)
	}
}
func (a *app) fileAuthorization(w http.ResponseWriter, r *http.Request) {
	secret := os.Getenv("FILE_AUTH_TOKEN")
	require(len(secret) >= 32 && subtle.ConstantTimeCompare([]byte(secret), []byte(r.Header.Get("X-Organization-Internal-Token"))) == 1 && r.Header.Get("X-Internal-Service") == "file-service", 401, "private file authorization required")
	var body struct {
		Principal struct {
			Issuer string `json:"issuer"`
			Sub    string `json:"sub"`
		} `json:"principal"`
		Service     string   `json:"service"`
		Permissions []string `json:"permissions"`
	}
	require(json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) == nil, 400, "invalid authorization request")
	allowed := false
	if body.Principal.Issuer == a.issuer && body.Service == "file" && len(body.Permissions) == 1 {
		switch body.Principal.Sub {
		case "workload:wld_skiff_avatar_seed":
			allowed = body.Permissions[0] == "file.file.upload" || body.Permissions[0] == "file.file.retain"
		case attachmentWorkload, userAvatarWorkload:
			allowed = body.Permissions[0] == "file.file.upload" || body.Permissions[0] == "file.file.retain" || body.Permissions[0] == "file.file.manage"
		}
	}
	permission := ""
	if len(body.Permissions) > 0 {
		permission = body.Permissions[0]
	}
	jsonOut(w, 200, map[string]any{"allowed": allowed, "checks": []any{map[string]any{"permission": permission, "allowed": allowed}}})
}
func (a *app) avatarPool(w http.ResponseWriter, r *http.Request) {
	assets := []avatarAsset{}
	for _, id := range canonicalAvatarIDs {
		asset := a.avatarAsset(id)
		if id == ellaAvatarID {
			asset.ExclusiveTo = "ella"
		}
		assets = append(assets, asset)
	}
	jsonOut(w, 200, assets)
}
func (a *app) avatarDownload(w http.ResponseWriter, r *http.Request) {
	asset, ok := a.avatarByFile(r.PathValue("id"))
	require(ok, 404, "avatar file not found")
	token, err := a.seedToken(r.Context())
	require(err == nil, 503, "file platform unavailable")
	b, err := fileJSON(r.Context(), "POST", "/v1/files/"+asset.FileID+"/read-credentials", token, map[string]any{}, nil)
	require(err == nil, 503, "file credential unavailable")
	var grant struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	require(json.Unmarshal(b, &grant) == nil && grant.Token != "" && grant.ExpiresAt.After(time.Now()), 503, "invalid file credential")
	key := id() + id()
	a.avatars.mu.Lock()
	for k, t := range a.avatars.tickets {
		if !t.Until.After(time.Now()) {
			delete(a.avatars.tickets, k)
		}
	}
	a.avatars.tickets[key] = avatarTicket{asset, grant.Token, grant.ExpiresAt}
	a.avatars.mu.Unlock()
	jsonOut(w, 200, map[string]any{"url": "/api/v1/bot-avatar-content/" + key, "expires_at": grant.ExpiresAt, "filename": asset.Filename})
}
func (a *app) avatarContent(w http.ResponseWriter, r *http.Request) {
	require(a.avatars != nil, 503, "avatar catalog unavailable")
	a.avatars.mu.Lock()
	ticket, ok := a.avatars.tickets[r.PathValue("id")]
	a.avatars.mu.Unlock()
	require(ok && ticket.Until.After(time.Now()), 403, "avatar download ticket expired or invalid")
	body, err := fileCall(r.Context(), "GET", os.Getenv("FILE_DATA_URL")+"/v1/files/"+ticket.Asset.FileID+"/content", ticket.Token, nil, nil)
	mime := avatarMIME(ticket.Asset.Filename, body)
	require(err == nil && mime != "" && digest(string(body)) == ticket.Asset.Hash, 503, "avatar file unavailable")
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("ETag", "\""+ticket.Asset.Hash+"\"")
	_, _ = w.Write(body)
}
func (a *app) protectedAvatar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", "GET")
	jsonOut(w, 405, map[string]string{"error": "system avatar is protected", "code": "AVATAR_PROTECTED"})
}

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

// Both writers hold userLock. A disconnect is not a deletion: only reset a
// preference that still names the removed registration. Invalidate the profile
// projection in the same transaction, including for other signed-in clients.
func setUploadTarget(ctx context.Context, t *sql.Tx, user, target, removed string) {
	exec(ctx, t, `WITH updated AS (
		UPDATE users SET default_upload_node_id=$2 WHERE id=$1 AND default_upload_node_id<>$2
		AND ($3='' OR default_upload_node_id=$3) RETURNING id
	) INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
	SELECT 'profile.updated',id,'profile',id,'{"operation":"update"}' FROM updated`, user, target, removed)
}

func (a *app) updateUploadTarget(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	i := readInput(w, r)
	node := i.raw("node_id")
	require(len(i) == 1 && validNode.MatchString(node) && !strings.HasPrefix(node, "browser-"), 400, "invalid upload target")
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if node != "cloud" {
			require(exists(ctx, t, `SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3
				AND supports_file_transfer AND device_type IN ('desktop','server') FOR SHARE`, p.UserID, node, p.Subject), 404, "upload target not found")
		}
		setUploadTarget(ctx, t, p.UserID, node, "")
	})
	jsonOut(w, 200, map[string]string{"default_upload_node_id": node})
}

// Internal service traffic must never follow a redirect or a system proxy.
var cloudUploadClient = http.Client{Transport: &http.Transport{}, Timeout: 90 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (a *app) uploadCloudFile(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	f := singleUpload(w, r)
	defer r.MultipartForm.RemoveAll()
	// multipart.FileHeader.Filename has already been reduced to its basename.
	// Reject paths in the original field instead of silently accepting them.
	_, params, err := mime.ParseMediaType(f.Header.Get("Content-Disposition"))
	require(err == nil && params["filename"] == f.Filename && protocol.ValidUploadName(f.Filename), 400, "invalid upload filename")
	session := safeID(r.PostForm.Get("session_id"))
	bot := r.PostForm.Get("bot_id")
	if bot != "" {
		safeID(bot)
	}
	require(localFileText(r.PostForm.Get("client_upload_id"), 128), 400, "invalid client upload ID")
	secret := os.Getenv("CLOUD_NODE_SECRET")
	file, err := f.Open()
	must(err)
	defer file.Close()
	defer a.releaseWriter(a.storageLease(ctx, p.UserID))
	ownerBot := a.chatSessionBot(ctx, a.db, p, session)
	require(bot == "" || bot == ownerBot, 404, "session not found")
	a.checkQuota(ctx, a.db, p.UserID, f.Size)
	require(len(secret) >= 32, 503, "cloud upload unavailable")

	endpoint := a.cloudUploadURL
	if endpoint == "" {
		endpoint = "http://skiff-cloud-node:8091/internal/cloud-uploads"
	}
	query := url.Values{"user_id": {p.UserID}, "session_id": {session}, "filename": {f.Filename}}
	// After admission, keep the lease until the node finishes reporting, even
	// if the browser goes away. No database transaction spans this request.
	req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), "POST", endpoint+"?"+query.Encode(), io.NopCloser(file))
	must(err)
	req.ContentLength = f.Size
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := cloudUploadClient.Do(req)
	require(err == nil, 503, "cloud upload unavailable")
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 413:
		fail(413, "ATTACHMENT_TOO_LARGE: File exceeds 20 MiB")
	case 429:
		fail(429, "cloud workspace busy")
	case 507:
		fail(507, "cloud storage full")
	}
	require(resp.StatusCode == 201, 503, "cloud upload unavailable")
	var result protocol.CloudUpload
	require(json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result) == nil && result.SizeBytes == f.Size &&
		protocol.ValidUploadName(result.Filename) && result.VirtualPath == "/uploads/"+session+"/"+result.Filename, 503, "invalid cloud upload receipt")
	jsonOut(w, 201, localFileRef{NodeID: "cloud", DeviceName: "云电脑", Name: result.Filename, Path: result.VirtualPath, SizeBytes: result.SizeBytes})
}

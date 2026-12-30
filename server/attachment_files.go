package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const (
	attachmentNamespace = "skiff-chat-attachments"
	attachmentWorkload  = "workload:wld_skiff_chat_attachments"
	maxAttachmentBytes  = protocol.MaxCloudUploadBytes
)

// Each producer keeps its own workload token cache. System avatar seeding
// never gains deletion authority; managed-file DELETE verifies the precise
// producer and namespace tuple in addition to Core's ownership checks.
type attachmentIdentity struct {
	mu      sync.Mutex
	token   string
	expires time.Time
}

func (a *app) attachmentToken(ctx context.Context) (string, error) {
	return a.attachmentIdentity.workloadToken(ctx, "skiff-chat-attachments", a.issuer+"/api/files", "file.seed", os.Getenv("FILE_SEED_CLIENT_SECRET"))
}

func (i *attachmentIdentity) workloadToken(ctx context.Context, client, resource, scope, secret string) (string, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.token != "" && time.Until(i.expires) > 30*time.Second {
		return i.token, nil
	}
	form := url.Values{"grant_type": {"client_credentials"}, "resource": {resource}, "scope": {scope}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, os.Getenv("FILE_IDENTITY_URL")+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(client, secret)
	resp, err := fileHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("attachment workload token HTTP %d", resp.StatusCode)
	}
	var data struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&data); err != nil || data.AccessToken == "" || data.ExpiresIn <= 0 {
		return "", fmt.Errorf("invalid attachment workload token")
	}
	i.token, i.expires = data.AccessToken, time.Now().Add(time.Duration(data.ExpiresIn)*time.Second)
	return i.token, nil
}

type attachmentFileError struct{ status int }

func (e attachmentFileError) Error() string {
	return fmt.Sprintf("attachment file platform HTTP %d", e.status)
}

func attachmentMissing(err error) bool { return err == (attachmentFileError{http.StatusNotFound}) }

// Files may exceed fileCall's small control-response limit. Do not follow any
// returned URL: only the deployment-owned control/data origins are contacted.
func openAttachmentFile(ctx context.Context, method, target, token string, body []byte, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := fileHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, attachmentFileError{resp.StatusCode}
	}
	return resp, nil
}

func attachmentFileCall(ctx context.Context, method, target, token string, body []byte, headers map[string]string, limit int64) ([]byte, error) {
	resp, err := openAttachmentFile(ctx, method, target, token, body, headers)
	if err != nil {
		return nil, err
	}
	return boundedContent(resp, limit)
}

func boundedContent(resp *http.Response, limit int64) ([]byte, error) {
	defer resp.Body.Close()
	result, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && int64(len(result)) > limit {
		err = fmt.Errorf("attachment file response too large")
	}
	return result, err
}

func attachmentControl(ctx context.Context, method, path, token string, value any, headers map[string]string) ([]byte, error) {
	var body []byte
	if value != nil {
		var err error
		body, err = json.Marshal(value)
		if err != nil {
			return nil, err
		}
	}
	if headers == nil {
		headers = map[string]string{}
	}
	headers["Content-Type"] = "application/json"
	return attachmentFileCall(ctx, method, os.Getenv("FILE_CONTROL_URL")+path, token, body, headers, 2<<20)
}

var fileObjectIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

type attachmentObject struct {
	ID       string `json:"id"`
	BatchID  string `json:"batchId"`
	UploadID string `json:"uploadId"`
	ItemKey  string `json:"itemKey"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"sizeBytes"`
	Status   string `json:"status"`
}

func (f attachmentObject) valid() bool {
	return fileObjectIDPattern.MatchString(f.ID) && fileObjectIDPattern.MatchString(f.BatchID) && fileObjectIDPattern.MatchString(f.UploadID)
}

func attachmentHolder(key string) string { return "skiff-chat-attachment:" + key }

func retainManagedFile(ctx context.Context, token string, object attachmentObject, holder string) error {
	_, err := attachmentControl(ctx, http.MethodPost, "/v1/files/"+object.ID+"/retain", token, map[string]any{"permanent": true, "holder": holder}, nil)
	return err
}

func deleteAttachmentObject(ctx context.Context, token string, object attachmentObject, key string) error {
	return deleteManagedFile(ctx, token, object, attachmentHolder(key), attachmentNamespace, "skiff attachment removed")
}

func deleteManagedFile(ctx context.Context, token string, object attachmentObject, holder, namespace, reason string) error {
	if !object.valid() {
		return fmt.Errorf("invalid attachment file identity")
	}
	path := "/v1/files/" + object.ID
	_, err := attachmentControl(ctx, http.MethodPost, path+"/release", token, map[string]any{"holder": holder}, nil)
	if err != nil && !attachmentMissing(err) {
		return err
	}
	query := url.Values{"reason": {reason}, "expectedBatchId": {object.BatchID}, "expectedUploadId": {object.UploadID}, "expectedNamespace": {namespace}}
	_, err = attachmentControl(ctx, http.MethodDelete, path+"?"+query.Encode(), token, nil, nil)
	if attachmentMissing(err) {
		return nil
	}
	if err != nil {
		// If deletion fails after release, restore the durable retention where
		// possible. A retry will release it again before idempotent deletion.
		restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		_ = retainManagedFile(restoreCtx, token, object, holder)
	}
	return err
}

func (a *app) storeAttachment(ctx context.Context, meta *chatAttachment, content []byte) (err error) {
	token, err := a.attachmentToken(ctx)
	if err != nil {
		return err
	}
	return storeManagedFile(ctx, token, managedFileSpec{
		namespace: attachmentNamespace, reference: "skiff:chat-attachment:" + meta.ID,
		key: meta.ID, role: "attachment", filename: meta.Filename, mime: meta.MimeType,
		idempotencyKey: "skiff-chat-" + meta.ID, holder: attachmentHolder(meta.ID),
	}, content, func(object attachmentObject) error { meta.Object = object; return nil })
}

type managedFileSpec struct {
	namespace, reference, key, role, filename, mime, idempotencyKey, holder string
}

// Both private producers use the same checked batch/chunk/verify/retain flow.
// declared records the exact remote identity before any permanent retain.
func storeManagedFile(ctx context.Context, token string, spec managedFileSpec, content []byte, declared func(attachmentObject) error) (err error) {
	sum := digest(string(content))
	declaration := map[string]any{"namespace": spec.namespace, "originalSource": map[string]string{"reference": spec.reference}, "files": []any{map[string]any{"itemKey": spec.key, "role": spec.role, "originalName": spec.filename, "mimeType": spec.mime, "sizeBytes": len(content), "expectedChecksum": map[string]string{"algorithm": "sha256", "value": sum}}}}
	var created struct {
		Files []struct {
			File   attachmentObject `json:"file"`
			Upload struct {
				ID        string `json:"id"`
				ChunkSize int64  `json:"chunkSizeBytes"`
				Status    string `json:"status"`
			} `json:"upload"`
			Credential struct {
				Token string `json:"token"`
			} `json:"uploadCredential"`
		} `json:"files"`
	}
	b, err := attachmentControl(ctx, http.MethodPost, "/v1/batches", token, declaration, map[string]string{"Idempotency-Key": spec.idempotencyKey})
	if err != nil {
		return err
	}
	if err = json.Unmarshal(b, &created); err != nil || len(created.Files) != 1 {
		return fmt.Errorf("invalid attachment declaration response")
	}
	f := created.Files[0]
	if !f.File.valid() || f.File.ItemKey != spec.key || f.File.UploadID != f.Upload.ID || f.File.Size != int64(len(content)) {
		return fmt.Errorf("invalid attachment declaration identity")
	}
	// Return the exact identity even when a subsequent step fails, enabling the
	// caller's deferred compensating delete after a DB rollback or cancellation.
	if err = declared(f.File); err != nil {
		return err
	}
	if f.File.Status != "COMPLETED" {
		if f.Upload.Status == "OPEN" {
			if f.Upload.ChunkSize <= 0 || f.Upload.ChunkSize > maxAttachmentBytes || f.Credential.Token == "" {
				return fmt.Errorf("invalid attachment upload session")
			}
			chunkSize := int(f.Upload.ChunkSize)
			path := os.Getenv("FILE_DATA_URL") + "/v1/uploads/" + f.Upload.ID
			for index, offset := 0, 0; offset < len(content); index, offset = index+1, offset+chunkSize {
				chunk := content[offset:min(offset+chunkSize, len(content))]
				if _, err = attachmentFileCall(ctx, http.MethodPut, fmt.Sprintf("%s/chunks/%d", path, index), f.Credential.Token, chunk, map[string]string{"Content-Type": "application/octet-stream", "X-Chunk-SHA256": digest(string(chunk))}, 2<<20); err != nil {
					return err
				}
			}
			if _, err = attachmentFileCall(ctx, http.MethodPost, path+"/complete", f.Credential.Token, nil, nil, 2<<20); err != nil {
				return err
			}
		}
		waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		for {
			b, err = attachmentControl(waitCtx, http.MethodGet, "/v1/files/"+f.File.ID, token, nil, nil)
			if err != nil {
				return err
			}
			var verified attachmentObject
			if json.Unmarshal(b, &verified) != nil || verified.ID != f.File.ID || verified.BatchID != f.File.BatchID || verified.UploadID != f.File.UploadID || verified.ItemKey != spec.key || verified.Size != f.File.Size {
				return fmt.Errorf("attachment file identity mismatch")
			}
			if verified.Status == "COMPLETED" {
				f.File = verified
				break
			}
			if verified.Status == "FAILED" || verified.Status == "DELETED" {
				return fmt.Errorf("attachment file verification failed")
			}
			select {
			case <-waitCtx.Done():
				return waitCtx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	if f.File.SHA256 != sum {
		return fmt.Errorf("attachment checksum mismatch")
	}
	if _, err = attachmentControl(ctx, http.MethodPost, "/v1/batches/"+f.File.BatchID+"/complete", token, map[string]any{}, nil); err != nil {
		return err
	}
	// Private user files must stay until an explicit removal.
	return retainManagedFile(ctx, token, f.File, spec.holder)
}

func (a *app) readAttachmentObject(ctx context.Context, meta chatAttachment) ([]byte, error) {
	if !meta.Object.valid() || meta.Size <= 0 || meta.Size > maxAttachmentBytes {
		return nil, fmt.Errorf("invalid attachment metadata")
	}
	token, err := a.attachmentToken(ctx)
	if err != nil {
		return nil, err
	}
	content, err := readManagedFile(ctx, token, meta.Object.ID, meta.Size)
	if err == nil && int64(len(content)) != meta.Size {
		err = fmt.Errorf("attachment content size mismatch")
	}
	return content, err
}

func readManagedFile(ctx context.Context, token, fileID string, limit int64) ([]byte, error) {
	resp, err := openManagedFile(ctx, token, fileID, "")
	if err != nil {
		return nil, err
	}
	return boundedContent(resp, limit)
}

func openManagedFile(ctx context.Context, token, fileID, interval string) (*http.Response, error) {
	if !fileObjectIDPattern.MatchString(fileID) {
		return nil, fmt.Errorf("invalid managed file identity")
	}
	path := "/v1/files/" + fileID
	b, err := attachmentControl(ctx, http.MethodPost, path+"/read-credentials", token, map[string]any{}, nil)
	if err != nil {
		return nil, err
	}
	var grant struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if json.Unmarshal(b, &grant) != nil || grant.Token == "" || !grant.ExpiresAt.After(time.Now()) {
		return nil, fmt.Errorf("invalid attachment read credential")
	}
	headers := map[string]string{"Accept-Encoding": "identity"}
	if interval != "" {
		headers["Range"] = interval
	}
	return openAttachmentFile(ctx, http.MethodGet, os.Getenv("FILE_DATA_URL")+path+"/content", grant.Token, nil, headers)
}

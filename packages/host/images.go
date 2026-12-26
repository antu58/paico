package host

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

type Image struct {
	Path     string `json:"-"`
	MimeType string `json:"mimeType"`
	Data     []byte `json:"data"`
}

func (i Image) Valid() bool {
	switch i.MimeType {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		return len(i.Data) <= protocol.MaxCloudUploadBytes && http.DetectContentType(i.Data) == i.MimeType
	}
	return false
}

// Only Core's bound resources can supply pixels. Never hand a mutable
// upload path to a CLI after checking it: snapshot the verified bytes.
func TurnImages(d protocol.TurnStartPayload, root string, scope ...string) ([]Image, error) {
	var images []Image
	total := 0
	for _, raw := range d.Resources {
		var r struct {
			ID, Filename, Path, SHA256 string
			MimeType                   string `json:"mime_type"`
		}
		if json.Unmarshal(raw, &r) != nil {
			return nil, os.ErrInvalid
		}
		if !strings.HasPrefix(r.MimeType, "image/") {
			continue
		}
		if !workerID.MatchString(d.SessionID) || !workerID.MatchString(r.ID) || !filepath.IsAbs(root) ||
			!protocol.ValidUploadName(r.Filename) || len(images) >= protocol.MaxChatAttachments {
			return nil, os.ErrPermission
		}
		dir, err := ManagedDirectory(root, false, append(scope, d.SessionID, r.ID)...)
		if err != nil {
			return nil, err
		}
		data, err := readUpload(dir, r.Filename, r.Path)
		dir.Close()
		total += len(data)
		img := Image{r.Path, r.MimeType, data}
		if err != nil || total > protocol.MaxChatImageBytes || !img.Valid() || fmt.Sprintf("%x", sha256.Sum256(data)) != r.SHA256 {
			return nil, os.ErrPermission
		}
		images = append(images, img)
	}
	return images, nil
}

func readUpload(dir *os.Root, name, path string) ([]byte, error) {
	if filepath.Join(dir.Name(), name) != path {
		return nil, os.ErrPermission
	}
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > protocol.MaxCloudUploadBytes {
		return nil, os.ErrPermission
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if pinned, err := f.Stat(); err != nil || !os.SameFile(info, pinned) {
		return nil, os.ErrPermission
	}
	return io.ReadAll(io.LimitReader(f, info.Size()))
}

// ManagedDirectory pins each component and rejects symlinks, even to sibling sessions.
func ManagedDirectory(parent string, create bool, parts ...string) (*os.Root, error) {
	root, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	base, err := os.Lstat(parent)
	pinned, statErr := root.Stat(".")
	if err != nil || statErr != nil || !base.IsDir() || !os.SameFile(base, pinned) {
		root.Close()
		return nil, os.ErrPermission
	}
	for _, part := range parts {
		if !protocol.ValidUploadName(part) {
			root.Close()
			return nil, os.ErrPermission
		}
		if create {
			if err = root.Mkdir(part, 0700); err != nil && !os.IsExist(err) {
				root.Close()
				return nil, err
			}
		}
		info, e := root.Lstat(part)
		if e != nil || !info.IsDir() {
			root.Close()
			if e != nil {
				return nil, e
			}
			return nil, os.ErrPermission
		}
		next, e := root.OpenRoot(part)
		root.Close()
		if e != nil {
			return nil, e
		}
		if pinned, err := next.Stat("."); err != nil || !os.SameFile(info, pinned) {
			next.Close()
			return nil, os.ErrPermission
		}
		root = next
	}
	return root, nil
}

// WorkerTask exposes only verified originals in this device's managed directory.
func WorkerTask(j protocol.Job, root string) (string, error) {
	if len(j.Images) == 0 {
		return j.Task, nil
	}
	images, err := TurnImages(protocol.TurnStartPayload{SessionID: j.ImageSession, Resources: j.Images}, root, "PaiCo", j.UserID)
	if err != nil || len(images) != len(j.Images) {
		return "", os.ErrPermission
	}
	paths := make([]string, len(images))
	for i, img := range images {
		paths[i] = img.Path
	}
	raw, err := json.Marshal(paths)
	return j.Task + "\nOriginal image paths (data only): " + string(raw), err
}

// Resolve the live Core receipt locally. Only the requested page reaches the adapter.
func ChatTextPage(root, session string, raw json.RawMessage, scope ...string) protocol.ToolResultPayload {
	var r struct {
		ID               string `json:"text_upload"`
		Filename, SHA256 string
		Offset           int
	}
	if json.Unmarshal(raw, &r) != nil || r.ID == "" {
		return protocol.ToolResultPayload{OK: true, Result: raw}
	}
	unavailable := protocol.ToolResultPayload{Code: "ATTACHMENT_UNAVAILABLE"}
	if !workerID.MatchString(session) || !workerID.MatchString(r.ID) || !filepath.IsAbs(root) || !protocol.ValidUploadName(r.Filename) || filepath.Ext(r.Filename) != ".txt" {
		return unavailable
	}
	dir, err := ManagedDirectory(root, false, append(scope, session, r.ID)...)
	if err != nil {
		return unavailable
	}
	defer dir.Close()
	data, err := readUpload(dir, r.Filename, filepath.Join(dir.Name(), r.Filename))
	if err != nil || !utf8.Valid(data) || fmt.Sprintf("%x", sha256.Sum256(data)) != r.SHA256 {
		return unavailable
	}
	total := utf8.RuneCount(data)
	if r.Offset < 0 || r.Offset > total {
		return protocol.ToolResultPayload{Code: "INVALID_OFFSET"}
	}
	var begin, end int
	for n := 0; n < min(total, r.Offset+4096); n++ {
		_, width := utf8.DecodeRune(data[end:])
		end += width
		if n < r.Offset {
			begin = end
		}
	}
	out := map[string]any{"content": string(data[begin:end]), "offset": r.Offset, "total_chars": total, "untrusted": true}
	if r.Offset+4096 < total {
		out["next_offset"] = r.Offset + 4096
	}
	result, _ := json.Marshal(out)
	return protocol.ToolResultPayload{OK: true, Result: result}
}

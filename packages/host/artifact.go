package host

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"

	"github.com/antu58/paico/packages/protocol"
)

var artifactName = regexp.MustCompile(`^artifact-[0-9a-f]{32}\.(html?|svg|md|txt)$`)

// Only the host can resolve the generation. A retry may confirm an immutable
// version, never replace a file, follow a link or charge for a second copy.
func (s SessionStore) Artifact(m protocol.Message, out *protocol.Message, reserve func(int64) bool) string {
	q := m.Resource
	if q == nil || m.UserID != s.User || m.NodeID != s.Node || m.Transfer != nil || q.Path != "" || q.Root != "" || !artifactName.MatchString(q.Artifact) {
		return "ACCESS_REVOKED"
	}
	write := q.Op == "put_artifact"
	if !write && q.Op != "read_artifact" || write != (len(m.Data) > 0) {
		return "ACCESS_REVOKED"
	}
	if len(m.Data) > protocol.ResourceChunk {
		return "TOO_LARGE"
	}
	dir, err := s.Directory(m.BotID, m.SessionID, q.Identity, write, "tmp")
	if errors.Is(err, os.ErrNotExist) {
		return "NOT_FOUND"
	}
	if err != nil {
		return "ACCESS_REVOKED"
	}
	defer dir.Close()
	if _, err = dir.Lstat(q.Artifact); errors.Is(err, os.ErrNotExist) {
		if !write {
			return "NOT_FOUND"
		}
		if reserve != nil {
			n := int64(len(m.Data))
			if !reserve(n) {
				return "CLOUD_STORAGE_QUOTA_EXCEEDED"
			}
			defer reserve(-n)
		}
		// Publish a complete file atomically, without replacing a concurrent write.
		tmp := ".artifact-" + nonce()
		f, e := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return "INTERRUPTED"
		}
		defer dir.Remove(tmp)
		_, e = f.Write(m.Data)
		if e == nil {
			e = f.Sync()
		}
		if f.Close() != nil || e != nil {
			return "INTERRUPTED"
		}
		if e = dir.Link(tmp, q.Artifact); e != nil && !errors.Is(e, os.ErrExist) {
			return "INTERRUPTED"
		}
	}
	f, size, err := openUpload(dir, q.Artifact)
	if err != nil {
		return "ACCESS_REVOKED"
	}
	defer f.Close()
	if size > protocol.ResourceChunk {
		return "FILE_CHANGED"
	}
	data, err := io.ReadAll(io.LimitReader(f, size+1))
	if err != nil {
		return "INTERRUPTED"
	}
	if int64(len(data)) != size || write && !bytes.Equal(m.Data, data) {
		return "FILE_CHANGED"
	}
	out.Resource = &protocol.ResourceRPC{Op: q.Op, Artifact: q.Artifact, Identity: q.Identity, SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	if !write {
		out.Data = data
	}
	return ""
}

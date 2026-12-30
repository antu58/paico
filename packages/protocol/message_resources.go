package protocol

import (
	"path"
	"strings"
)

const (
	SessionFiles       = "session_files"
	SessionFilesResult = "session_files_result"
	ResourceRequest    = "resource_request"
	ResourceResult     = "resource_result"
	ResourceChunk      = 64 << 10
)

// Only the authenticated desktop connection may manage its own directories.
type SessionFileInfo struct {
	Size    int64  `json:"size_bytes"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Only seekable file references can exceed the transfer and upload limit.
func ResourceMedia(name string) (kind, mime string) {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp4", ".m4v":
		return "video", "video/mp4"
	case ".mov":
		return "video", "video/quicktime"
	case ".webm":
		return "video", "video/webm"
	case ".pdf":
		return "pdf", "application/pdf"
	}
	return "", ""
}

func ResourceFileLimit(name string) int64 {
	if kind, _ := ResourceMedia(name); kind != "" {
		return 512 << 20
	}
	return MaxCloudUploadBytes
}

// Only on the authenticated, account-bound runner connection. Root is a
// directory admitted by Core, never an HTTP parameter. No bytes on inspect.
type ResourceRPC struct {
	Artifact  string   `json:"artifact,omitempty"`
	SHA256    string   `json:"sha256,omitempty"`
	SizeBytes int64    `json:"size_bytes,omitempty"`
	Op        string   `json:"op"`
	Activity  string   `json:"activity_id,omitempty"`
	Root      string   `json:"root,omitempty"`
	Path      string   `json:"path,omitempty"`
	Identity  string   `json:"identity,omitempty"`
	Offset    int64    `json:"offset,omitempty"`
	Chunks    []string `json:"chunks,omitempty"`
	Deadline  int64    `json:"deadline,omitempty"`
}

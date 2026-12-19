package protocol

const (
	ResourceRequest = "resource_request"
	ResourceResult  = "resource_result"
	ResourceChunk   = 64 << 10
)

// Only on the authenticated, account-bound runner connection. Root is a
// directory admitted by Core, never an HTTP parameter. No bytes on inspect.
type ResourceRPC struct {
	Op       string   `json:"op"`
	Root     string   `json:"root,omitempty"`
	Path     string   `json:"path,omitempty"`
	Identity string   `json:"identity,omitempty"`
	Offset   int64    `json:"offset,omitempty"`
	Chunks   []string `json:"chunks,omitempty"`
	Deadline int64    `json:"deadline,omitempty"`
}

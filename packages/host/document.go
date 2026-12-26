package host

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"github.com/antu58/paico/packages/protocol"
)

// WorkerDocument projects only this invocation's instructions, never a
// caller-supplied path. The durable copy remains with the authorized job.
func WorkerDocument(body string) (string, func(), error) {
	if len(body) <= protocol.MaxInlineInstructionBytes {
		return body, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "paico-instruction-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	path := filepath.Join(dir, "instruction.txt")
	if err = os.WriteFile(path, []byte(body), 0400); err != nil {
		cleanup()
		return "", nil, err
	}
	return fmt.Sprintf("\nRead-only instructions (%d UTF-8 bytes, SHA256 %x): %q", len(body), sha256.Sum256([]byte(body)), path), cleanup, nil
}

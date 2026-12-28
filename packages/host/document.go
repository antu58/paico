package host

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"github.com/antu58/paico/packages/protocol"
)

// WorkerDocument projects only this invocation's instructions, never a
// caller-supplied path. The durable copy remains with the authorized job.
func WorkerDocument(body string, temp *os.Root) (string, func(), error) {
	if len(body) <= protocol.MaxInlineInstructionBytes {
		return body, func() {}, nil
	}
	// Pin the parent for cleanup even if the task renames its temporary directory.
	var root *os.Root
	var err error
	if temp == nil {
		root, err = os.OpenRoot(os.TempDir())
	} else {
		root, err = temp.OpenRoot(".")
	}
	if err != nil {
		return "", nil, err
	}
	dir := "paico-instruction-" + rand.Text()
	if err = root.Mkdir(dir, 0700); err != nil {
		root.Close()
		return "", nil, err
	}
	cleanup := func() { root.RemoveAll(dir); root.Close() }
	path := filepath.Join(dir, "instruction.txt")
	if err = root.WriteFile(path, []byte(body), 0400); err != nil {
		cleanup()
		return "", nil, err
	}
	return fmt.Sprintf("\nRead-only instructions (%d UTF-8 bytes, SHA256 %x): %q", len(body), sha256.Sum256([]byte(body)), filepath.Join(root.Name(), path)), cleanup, nil
}

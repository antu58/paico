package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

func hash(b []byte) string { d := sha256.Sum256(b); return hex.EncodeToString(d[:]) }

func allowedResourceName(name string) bool {
	n := strings.ToLower(name)
	return protocol.ValidUploadName(name) && !strings.HasPrefix(n, ".") && !strings.Contains(n, ":") && !strings.HasSuffix(n, ".pem") && !strings.HasSuffix(n, ".key") && !strings.HasSuffix(n, ".p12") && n != "id_rsa" && n != "id_ed25519" && n != "credentials" && n != "skiff.local.json"
}

func resourceStamp(f *os.File) (string, int64) {
	st, err := f.Stat()
	dev, ino := resourceIdentity(f)
	if err != nil || !st.Mode().IsRegular() || ino == 0 {
		return "", 0
	}
	return hash([]byte(fmt.Sprintf("%d:%d:%d:%d", dev, ino, st.Size(), st.ModTime().UnixNano()))), st.Size()
}

func resourceDigest(f *os.File, size int64) (string, []string, error) {
	h := sha256.New()
	var chunks []string
	buf := make([]byte, transferChunk)
	for offset := int64(0); offset < size; offset += transferChunk {
		b := buf[:min(int64(len(buf)), size-offset)]
		if _, err := f.ReadAt(b, offset); err != nil {
			return "", nil, err
		}
		h.Write(b)
		chunks = append(chunks, hash(b))
	}
	return hex.EncodeToString(h.Sum(nil)), chunks, nil
}

// Read back the published file, not the sender's metadata or a staging copy.
func verifiedResource(root *os.Root, t *protocol.Transfer) bool {
	dir, err := root.Open(".")
	if err != nil {
		return false
	}
	defer dir.Close()
	if runtime.GOOS != "windows" && dir.Sync() != nil {
		return false
	}
	f, err := root.Open(t.FileName)
	if err != nil {
		return false
	}
	defer f.Close()
	sum, _, err := resourceDigest(f, t.FileSize)
	st, e := f.Stat()
	saved, se := root.Lstat(t.FileName)
	return err == nil && e == nil && se == nil && os.SameFile(saved, st) && st.Size() == t.FileSize && sum == t.SHA256
}

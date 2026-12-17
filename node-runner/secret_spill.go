package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"os"
)

// A JSON escape or a pair of separate CLI events can reconstruct a secret
// *after* the stdout scrubber. Before the final decoded-content scrub, keep
// spill bytes opaque even on systems where an open temp file stays linked.
// The file is private, append-only, never reopened. A fresh random AES key
// belongs to exactly one stream; no nonce/key pair is reused between spools.
type privateSpill struct {
	file   *os.File
	block  cipher.Block
	stream cipher.Stream
}

func newPrivateSpill(f *os.File) *privateSpill {
	var key [32]byte
	rand.Read(key[:])
	block, _ := aes.NewCipher(key[:])
	clear(key[:])
	return &privateSpill{f, block, cipher.NewCTR(block, make([]byte, aes.BlockSize))}
}
func (p *privateSpill) Write(b []byte) (int, error) {
	encrypted := make([]byte, len(b))
	p.stream.XORKeyStream(encrypted, b)
	return p.file.Write(encrypted)
}
func (p *privateSpill) ReadAt(b []byte, off int64) (int, error) {
	n, err := p.file.ReadAt(b, off)
	if n > 0 {
		var iv [aes.BlockSize]byte
		binary.BigEndian.PutUint64(iv[8:], uint64(off/aes.BlockSize))
		stream := cipher.NewCTR(p.block, iv[:])
		skip := iv[:off%aes.BlockSize]
		stream.XORKeyStream(skip, skip)
		stream.XORKeyStream(b[:n], b[:n])
	}
	return n, err
}

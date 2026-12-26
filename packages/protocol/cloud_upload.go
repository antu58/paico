package protocol

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxCloudUploadBytes = 20 << 20
const MaxChatAttachments = 5
const MaxChatImageBytes = 40 << 20

type CloudUpload struct {
	VirtualPath string `json:"virtual_path"`
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"size_bytes"`
}

func ValidUploadName(s string) bool {
	return s != "" && s != "." && s != ".." && strings.TrimSpace(s) == s && len(s) <= 255 && utf8.ValidString(s) &&
		!strings.ContainsAny(s, "/\\") && strings.IndexFunc(s, unicode.IsControl) < 0
}

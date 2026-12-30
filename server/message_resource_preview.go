package main

import (
	"fmt"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

// Never forward an OS MIME association or a device-supplied content type inline.
func (item *resourceItem) classify() {
	if item.Preview, item.MIME = protocol.ResourceMedia(item.Name); item.Preview != "" {
		return
	}
	ext := strings.ToLower(path.Ext(item.Name))
	switch ext {
	case ".md", ".markdown":
		item.Preview, item.MIME = "markdown", "text/markdown"
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".heic", ".heif", ".avif":
		if ext == ".jpg" {
			ext = ".jpeg"
		}
		item.Preview, item.MIME = "image", "image/"+ext[1:]
	case ".txt", ".log", ".json", ".jsonl", ".yaml", ".yml", ".toml", ".xml", ".csv", ".tsv", ".ini", ".conf", ".sql", ".diff", ".patch",
		".html", ".htm", ".svg", ".css", ".scss", ".vue", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".go", ".py", ".rs", ".rb", ".php", ".sh", ".bash", ".zsh", ".lua", ".java", ".kt", ".kts", ".swift", ".m", ".mm", ".c", ".cpp", ".cc", ".h", ".hpp", ".cs", ".dart":
		item.Preview, item.MIME = "text", "text/plain"
	default:
		item.Preview, item.MIME = "none", "application/octet-stream"
	}
}

// One byte range, exclusive end. Reject ambiguous / multipart requests.
func resourceRange(value string, size int64) (int64, int64, bool) {
	raw, ok := strings.CutPrefix(value, "bytes=")
	left, right, dash := strings.Cut(raw, "-")
	if !ok || !dash || size == 0 {
		return 0, 0, false
	}
	parse := func(s string) int64 {
		n, err := strconv.ParseUint(s, 10, 63)
		if err != nil {
			return -1
		}
		return int64(n)
	}
	if left == "" {
		n := parse(right)
		return max(0, size-n), size, n > 0
	}
	start, end := parse(left), size-1
	if right != "" {
		end = min(parse(right), end)
	}
	return start, end + 1, start >= 0 && start <= end
}

func responseRange(w http.ResponseWriter, r *http.Request, size int64) (int64, int64, int) {
	h := w.Header()
	h.Set("Accept-Ranges", "bytes")
	h.Set("X-Accel-Buffering", "no")
	ranges := r.Header.Values("Range")
	if len(ranges) == 0 {
		return 0, size, 200
	}
	start, end, ok := resourceRange(ranges[0], size)
	if !ok || len(ranges) != 1 {
		h.Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		w.WriteHeader(416)
		return 0, 0, 416
	}
	return start, end, 206
}

func (a *app) readMessageFile(w http.ResponseWriter, r *http.Request, p actor, rec *resourceRecord, idx int) {
	item, src := rec.Card.Items[idx], rec.Sources[idx]
	ctx, query := r.Context(), r.URL.Query()
	h := w.Header()
	resourceSecurity(h)
	if query.Has("reveal") {
		require(item.Node != "cloud" && query.Get("reveal") == item.Node, 403, "ACCESS_REVOKED: wrong device")
		n := a.checkResource(ctx, p, rec, idx)
		out := resourceRPC(ctx, n, protocol.Message{Resource: &protocol.ResourceRPC{Op: "reveal", Root: src.Root, Activity: src.Activity, Path: src.Path, Identity: src.Identity}})
		require(out.Resource != nil && out.Resource.Identity == src.Identity && a.checkResource(ctx, p, rec, idx) == n, 409, "FILE_CHANGED: source changed")
		jsonOut(w, 200, map[string]string{"ticket": out.RequestID})
		return
	}
	preview := query.Get("preview") == "1"
	media := item.Preview == "video" || item.Preview == "pdf"
	start, end, status := int64(0), item.Size, 200
	content, disposition := "application/octet-stream", "attachment"
	if preview {
		require(item.Preview != "none", 415, "UNSUPPORTED: preview unavailable")
		content, disposition = item.MIME, "inline"
		if item.Preview == "markdown" || item.Preview == "text" {
			content = "text/plain; charset=utf-8"
			end = min(end, 1<<20)
		}
	}
	if media {
		start, end, status = responseRange(w, r, item.Size)
		if status == 416 {
			return
		}
	}
	started := false
	defer func() {
		if e := recover(); e != nil && !started {
			panic(e)
		}
	}() // Never append JSON to a truncated download.
	a.streamResourceRange(ctx, p, rec, idx, start, end, func(data []byte) {
		if !started {
			h.Set("Content-Type", content)
			h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": item.Name}))
			h.Set("Content-Length", strconv.FormatInt(end-start, 10))
			if status == 206 {
				h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end-1, item.Size))
			} else if end < item.Size {
				h.Set("X-Preview-Truncated", "true")
			}
			w.WriteHeader(status)
			started = true
		}
		_, err := w.Write(data)
		must(err)
	})
}

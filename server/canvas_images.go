package main

import (
	"bytes"
	"context"
	"database/sql"
	"image"
	"image/jpeg"
	"image/png"
	"slices"
)

// Only a file-item ID from an existing same-chat grant is meaningful. The
// caller cannot provide a URL, device, path, MIME or source digest.
func canvasFile(ctx context.Context, q querier, p actor, session, key string) (resourceRecord, int) {
	require(validID.MatchString(key), 403, "ACCESS_REVOKED: unknown asset")
	var mid string
	err := q.QueryRowContext(ctx, `SELECT id FROM session_messages WHERE session_id=$1 AND queue_input#>>'{resource_card,kind}'='files'
	 AND queue_input#>'{resource_card,items}' @> $2::jsonb`, session, string(mustJSON([]map[string]string{{"id": key}}))).Scan(&mid)
	require(err != sql.ErrNoRows, 403, "ACCESS_REVOKED: unknown asset")
	must(err)
	rec := loadResource(ctx, q, p, mid)
	i := slices.IndexFunc(rec.Card.Items, func(item resourceItem) bool { return item.ID == key })
	require(rec.Session == session && i >= 0 && i < len(rec.Sources), 403, "ACCESS_REVOKED: asset scope")
	item := rec.Card.Items[i]
	require(item.Size > 0 && item.Size <= 1<<20, 413, "TOO_LARGE: image size")
	require(item.MIME == "image/png" || item.MIME == "image/jpeg", 422, "unsupported image")
	rec.Sources[i].authorize(ctx, q, p, session, item.Node)
	return rec, i
}

func (a *app) canvasAssets(ctx context.Context, p actor, session string, keys []string) []map[string]any {
	out := make([]map[string]any, 0, len(keys))
	pixels := 8_000_000
	for _, key := range keys {
		rec, i := canvasFile(ctx, a.db, p, session, key)
		var buf bytes.Buffer
		a.streamResource(ctx, p, &rec, i, func(data []byte) { buf.Write(data) })
		out = append(out, canvasRaster(ctx, rec.Card.Items[i], rec.Sources[i].SHA256, buf.Bytes(), &pixels))
	}
	return out
}

func canvasRaster(ctx context.Context, item resourceItem, sum string, b []byte, pixels *int) map[string]any {
	require(len(b) > 0 && len(b) <= 1<<20, 413, "TOO_LARGE: image size")
	require(int64(len(b)) == item.Size && digest(string(b)) == sum, 409, "FILE_CHANGED: image mismatch")
	select {
	case userAvatarDecoders <- struct{}{}:
		defer func() { <-userAvatarDecoders }()
	case <-ctx.Done():
		fail(409, "INTERRUPTED: image decode")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	require(err == nil && item.MIME == "image/"+format && (format == "png" && !bytes.Contains(b, []byte("acTL")) && bytes.HasSuffix(b, []byte("IEND\xaeB`\x82")) || format == "jpeg" && bytes.Index(b, []byte{0xff, 0xd9}) == len(b)-2), 422, "invalid static image")
	require(cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 4096 && cfg.Height <= 4096 && cfg.Width*cfg.Height <= *pixels, 413, "TOO_LARGE: image dimensions")
	*pixels -= cfg.Width * cfg.Height
	src, _, err := image.Decode(bytes.NewReader(b))
	require(err == nil && src.Bounds().Dx() == cfg.Width && src.Bounds().Dy() == cfg.Height, 422, "invalid image pixels")
	var buf bytes.Buffer
	if format == "jpeg" {
		err = jpeg.Encode(&buf, src, nil)
	} else {
		err = png.Encode(&buf, src)
	}
	require(err == nil && buf.Len() <= 1<<20, 413, "TOO_LARGE: raster limit")
	return map[string]any{"id": item.ID, "mime_type": item.MIME, "width": cfg.Width, "height": cfg.Height, "size_bytes": buf.Len(), "sha256": digest(buf.String()), "data": buf.Bytes()}
}

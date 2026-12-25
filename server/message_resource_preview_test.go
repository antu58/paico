package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

func (f *resourceFixture) readFile(card resourceCard, index int, query, span string, status int) *httptest.ResponseRecorder {
	f.t.Helper()
	file := card.Items[index].ID
	r := httptest.NewRequest("GET", resourceAPI+card.ID+"/files/"+file+query, nil)
	r.SetPathValue("id", card.ID)
	r.SetPathValue("file", file)
	if span != "" {
		r.Header.Set("Range", span)
	}
	w := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(f.a.messageResource)).ServeHTTP(w, r.WithContext(context.WithValue(f.ctx, contextKey{}, f.p)))
	if w.Code != status {
		f.t.Fatalf("%s %s %s: got %d, want %d", card.Items[index].Name, query, span, w.Code, status)
	}
	return w
}

func TestMessageResourceClassification(t *testing.T) {
	f := syntheticResources(t)
	for kind, extensions := range map[string]string{
		"markdown": "md markdown", "image": "png JPG jpeg webp gif bmp heic heif avif",
		"video": "mp4 MOV webm m4v", "pdf": "pdf", "text": "txt json yaml yml toml xml csv log",
		"none": "docx xlsx pptx zip tar gz exe bin unknown",
	} {
		var names []string
		for _, ext := range strings.Fields(extensions) {
			name := "example." + ext
			must(os.WriteFile(f.path("source", name), []byte("example"), 0600))
			names = append(names, name)
		}
		card := f.files("", names...)
		w := callPlatform(t, f.a, "GET", resourceAPI+card.ID, "getMessageResource", "", false, 200)
		for i, raw := range platformObject(t, w)["items"].([]any) {
			if raw.(map[string]any)["preview_kind"] != kind {
				t.Errorf("%s: expected %s", names[i], kind)
			}
			if kind == "image" || kind == "video" {
				w := f.readFile(card, i, "?preview=1", "", 200)
				mime := w.Header().Get("Content-Type")
				if want := map[string]string{"example.JPG": "image/jpeg", "example.MOV": "video/quicktime", "example.m4v": "video/mp4", "example.webm": "video/webm"}[names[i]]; want != "" && mime != want {
					t.Fatal(names[i], mime)
				}
				if !strings.HasPrefix(mime, kind+"/") || mime != card.Items[i].MIME || mime == "image/svg+xml" {
					t.Fatal(names[i], mime)
				}
			}
			if kind == "none" {
				if platformObject(t, f.readFile(card, i, "?preview=1", "", 415))["code"] != "UNSUPPORTED" {
					t.Fatal("missing rejection code")
				}
				if w := f.readFile(card, i, "", "", 200); w.Body.String() != "example" || w.Header().Get("Content-Type") != "application/octet-stream" {
					t.Fatal("download changed")
				}
			}
		}
	}
}

func checkFilePreviews(t *testing.T, f *resourceFixture) {
	const source = "<svg onload='alert(1)'><script>throw 1</script></svg>"
	for _, name := range []string{"unsafe.html", "unsafe.svg", "code.tsx", "notes.markdown"} {
		must(os.WriteFile(f.path("source", name), []byte(source), 0600))
	}
	big := strings.Repeat("x", 1<<20) + "more"
	must(os.WriteFile(f.path("source", "big.log"), []byte(big), 0600))
	card := f.files("", "unsafe.html", "unsafe.svg", "code.tsx", "notes.markdown", "big.log")
	for i, item := range card.Items {
		w := f.readFile(card, i, "?preview=1", "", 200)
		h := w.Header()
		if h.Get("Content-Type") != "text/plain; charset=utf-8" || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("unsafe %s: %v", item.Name, h)
		}
		if item.Name == "big.log" {
			if w.Body.String() != big[:1<<20] || h.Get("Content-Length") != "1048576" || h.Get("X-Preview-Truncated") != "true" || f.readFile(card, i, "", "", 200).Body.String() != big {
				t.Fatal("truncation or download")
			}
		} else if w.Body.String() != source {
			t.Fatal("source not preserved")
		}
	}
}

func TestMessageResourceRange(t *testing.T) {
	f := syntheticResources(t)
	const size = 21 << 20
	large := f.path("source", "large.mp4")
	must(os.WriteFile(large, []byte("movie"), 0600))
	must(os.Truncate(large, size))
	largeCard := f.files("", "large.mp4")
	if w := f.readFile(largeCard, 0, "?preview=1", "bytes=-1", 206); w.Body.Len() != 1 || w.Header().Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", size-1, size-1, size) {
		t.Fatal("large seek")
	}
	f.action("transfer", map[string]any{"device": "source", "title": "large", "activity": f.activity, "paths": []string{large}, "operation": "copy", "target": "target"}, 413)
	for name, mime := range map[string]string{"clip.mp4": "video/mp4", "doc.pdf": "application/pdf"} {
		data := bytes.Repeat([]byte("0123456789"), 14000)
		if name == "doc.pdf" {
			copy(data, "%PDF-1.7")
		} else {
			copy(data, "\x00\x00\x00\x18ftypmp42")
		}
		path := f.path("source", name)
		must(os.WriteFile(path, data, 0600))
		card := f.files("", name)
		full := f.readFile(card, 0, "?preview=1", "", 200)
		if !bytes.Equal(full.Body.Bytes(), data) || full.Header().Get("Accept-Ranges") != "bytes" || full.Header().Get("Content-Type") != mime {
			t.Errorf("bad preview headers %v", full.Header())
		}
		for span, bounds := range map[string][2]int{"0-0": {0, 0}, "65534-65539": {65534, 65539}, "139997-": {139997, 139999}, "-5": {139995, 139999}, "139999-200000": {139999, 139999}} {
			w := f.readFile(card, 0, "?preview=1", "bytes="+span, 206)
			start, end := bounds[0], bounds[1]
			h := w.Header()
			if !bytes.Equal(w.Body.Bytes(), data[start:end+1]) || h.Get("Content-Length") != strconv.Itoa(end-start+1) || h.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)) || h.Get("Accept-Ranges") != "bytes" || h.Get("Content-Type") != mime {
				t.Fatal(span, h)
			}
		}
		for _, span := range []string{"bytes=140000-", "bytes=2-1", "bytes=-0", "bytes=-", "bytes=0-1,2-3", "bytes=+1-2", "bytes=1-9999999999999999999999", "items=1-3"} {
			if w := f.readFile(card, 0, "?preview=1", span, 416); w.Header().Get("Content-Range") != "bytes */140000" || w.Body.Len() != 0 {
				t.Fatal(span, w.Header())
			}
		}
		// A seek checks only its overlapping snapshot chunks, not an entire re-inspect.
		st, err := os.Stat(path)
		must(err)
		data[70000] = '!'
		must(os.WriteFile(path, data, 0600))
		must(os.Chtimes(path, st.ModTime(), st.ModTime()))
		f.readFile(card, 0, "?preview=1", "bytes=-1", 206)
		f.readFile(card, 0, "?preview=1", "bytes=70000-70000", 409)
		exec(f.ctx, f.a.db, `UPDATE workers SET status='failed' WHERE id=$1`, f.activity)
		f.readFile(card, 0, "?preview=1", "bytes=-1", 403)
		exec(f.ctx, f.a.db, `UPDATE workers SET status='succeeded' WHERE id=$1`, f.activity)
	}
}

func TestMessageResourceReveal(t *testing.T) {
	f := syntheticResources(t)
	card := f.files("", "report.txt")
	endpoint := resourceAPI + card.ID + "/files/" + card.Items[0].ID + "?reveal=source"
	w := callPlatform(t, f.a, "GET", endpoint, "readMessageFile", "", false, 200)
	if w.Body.Len() > 100 || strings.Contains(w.Body.String(), f.root) || !validID.MatchString(fmt.Sprint(platformObject(t, w)["ticket"])) {
		t.Fatal("expected only an opaque local ticket")
	}
	f.readFile(card, 0, "?reveal=target", "", 403)
	owner := f.p
	f.p.UserID, f.p.Subject = f.a.initUser(f.ctx, "other"), "other"
	f.readFile(card, 0, "?reveal=source", "", 404)
	f.readFile(card, 0, "?preview=1", "bytes=0-1", 404)
	f.p = owner
	path := f.path("source", "report.txt")
	must(os.Rename(path, path+".old"))
	f.readFile(card, 0, "?reveal=source", "", 404)
	must(os.WriteFile(path, []byte("replacement"), 0600))
	f.readFile(card, 0, "?reveal=source", "", 409)
}

package canvas

import (
	"io"
	"strings"

	"golang.org/x/net/html"
)

// Standalone rejects file-like text and declarations that need an external
// resource or privileged input. Only the isolated viewer can enforce runtime
// restrictions on author CSS and JavaScript. Never execute this in the host.
func Standalone(body string) bool {
	if len(body) == 0 || len(body) > 64<<10 || strings.ContainsRune(body, 0) {
		return false
	}
	z := html.NewTokenizer(strings.NewReader(body))
	markup := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			return markup && z.Err() == io.EOF
		case html.StartTagToken, html.SelfClosingTagToken:
			tag := z.Token()
			switch tag.Data {
			case "base", "link", "iframe", "frame", "object", "embed", "form", "applet":
				return false
			case "html", "head", "meta", "style", "title":
			default:
				markup = true
			}
			for _, attr := range tag.Attr {
				value := strings.ToLower(strings.TrimSpace(attr.Val))
				switch attr.Key {
				case "http-equiv", "srcdoc", "srcset", "ping", "action", "formaction", "poster", "background":
					return false
				case "src", "href", "xlink:href":
					if !strings.HasPrefix(value, "#") && !strings.HasPrefix(value, "data:image/") {
						return false
					}
				case "type":
					if tag.Data == "input" && (value == "file" || value == "password") {
						return false
					}
				}
			}
		}
	}
}

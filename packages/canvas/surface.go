package canvas

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// A surface is a closed native display list. There is no HTML, CSS, URL,
// executable code, ambient authority or author-controlled event channel.
type Block struct {
	Kind  string          `json:"kind"`
	Text  string          `json:"text,omitempty"`
	Asset string          `json:"asset,omitempty"`
	State json.RawMessage `json:"state,omitempty"`
	Key   string          `json:"key,omitempty"`
	Min   int             `json:"min,omitempty"`
	Max   int             `json:"max,omitempty"`
	Value int             `json:"value,omitempty"`
}

// Compile interprets only literal canvas.bind(id, stateOrRangeKey) scripts.
// Every other program fails closed. Native controls, not scripts, produce
// edits. A snapshot is a text extraction, never a request to the source site.
func Compile(body, mode string, assets []string) []Block {
	if len(body) == 0 || len(body) > 65536 || !slices.Contains([]string{"isolated", "images", "snapshot"}, mode) {
		return nil
	}
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		return nil
	}
	var blocks []Block
	controls := map[string]int{}
	bindings := map[string]json.RawMessage{}
	used := map[string]bool{}
	for n := range doc.Descendants() {
		if len(blocks) > 255 {
			return nil
		}
		if n.Type == html.TextNode {
			text := strings.TrimSpace(n.Data)
			if text == "" {
				continue
			}
			switch n.Parent.Data {
			case "script", "style", "title", "button":
				continue
			case "h1", "h2", "h3", "h4", "h5", "h6":
				blocks = append(blocks, Block{Kind: "heading", Text: text})
			default:
				blocks = append(blocks, Block{Kind: "text", Text: text})
			}
			continue
		}
		if n.Type != html.ElementNode {
			continue
		}
		attrs := map[string]string{}
		for _, a := range n.Attr {
			if strings.HasPrefix(a.Key, "on") || a.Key == "srcdoc" || a.Key == "srcset" {
				return nil
			}
			attrs[a.Key] = a.Val
		}
		switch n.Data {
		case "iframe", "object", "embed", "form", "textarea", "svg", "video", "audio", "link", "base", "canvas":
			return nil
		case "img":
			id, ok := strings.CutPrefix(attrs["src"], "asset:")
			if mode != "images" || !ok || !slices.Contains(assets, id) || used[id] {
				return nil
			}
			used[id] = true
			blocks = append(blocks, Block{Kind: "image", Asset: id, Text: attrs["alt"]})
		case "button", "input":
			id := attrs["id"]
			if _, exists := controls[id]; mode != "isolated" || id == "" || exists {
				return nil
			}
			controls[id] = len(blocks)
			if n.Data == "button" {
				if n.FirstChild == nil || n.FirstChild != n.LastChild || n.FirstChild.Type != html.TextNode {
					return nil
				}
				blocks = append(blocks, Block{Kind: "button", Text: n.FirstChild.Data})
			} else {
				lo, e1 := strconv.Atoi(attrs["min"])
				hi, e2 := strconv.Atoi(attrs["max"])
				v, e3 := strconv.Atoi(attrs["value"])
				if attrs["type"] != "range" || e1 != nil || e2 != nil || e3 != nil || lo < -1000000 || hi > 1000000 || lo >= hi || v < lo || v > hi {
					return nil
				}
				blocks = append(blocks, Block{Kind: "range", Min: lo, Max: hi, Value: v, Text: attrs["aria-label"]})
			}
		case "script":
			if mode != "isolated" || len(n.Attr) != 0 || n.FirstChild == nil {
				return nil
			}
			s := strings.TrimSuffix(strings.TrimSpace(n.FirstChild.Data), ";")
			args, ok := strings.CutPrefix(s, "canvas.bind(")
			var pair []json.RawMessage
			var id string
			if !ok || !strings.HasSuffix(args, ")") || json.Unmarshal([]byte("["+args[:len(args)-1]+"]"), &pair) != nil || len(pair) != 2 || json.Unmarshal(pair[0], &id) != nil || bindings[id] != nil || len(pair[1]) > 4096 {
				return nil
			}
			bindings[id] = pair[1]
		}
	}
	if len(controls) != len(bindings) || len(used) != len(assets) {
		return nil
	}
	for id, i := range controls {
		b := &blocks[i]
		if b.Kind == "button" {
			b.State = json.RawMessage(State(bindings[id]))
			if len(b.State) == 0 {
				return nil
			}
		} else if json.Unmarshal(bindings[id], &b.Key) != nil || !validKey(b.Key) {
			return nil
		}
	}
	return blocks
}

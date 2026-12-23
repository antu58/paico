package canvas

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCanvasSurface(t *testing.T) {
	body := `<h1>尺寸</h1><button id="b">B</button><input id="r" type="range" min="0" max="30" value="4"><script>canvas.bind("b",{"focus":"B"});</script><script>canvas.bind("r","radius")</script>`
	blocks := Compile(body, "isolated", nil)
	if len(blocks) != 3 || blocks[0].Text != "尺寸" || string(blocks[1].State) != `{"focus":"B"}` || blocks[2].Key != "radius" {
		t.Fatal(blocks)
	}
	for _, bad := range []string{`<input type=password>`, `<script>fetch("https://example.test")</script>`, `<script src="bad"></script>`, `<button id="b">X</button>`, `<iframe></iframe>`, `<a onclick="alert(1)">click</a>`, `<script>canvas.bind("b",{"password":"x"})</script>`} {
		for _, mode := range []string{"isolated", "snapshot", "images"} {
			if Compile("<p>hi</p>"+bad, mode, nil) != nil {
				t.Error(mode, bad)
			}
		}
	}
	for _, mode := range []string{"images", "snapshot"} {
		if Compile(body, mode, nil) != nil {
			t.Error("active static mode")
		}
	}
	b, _ := json.Marshal(Compile(`<style>@import 'untrusted';</style><a href="untrusted">Title</a><meta http-equiv="refresh" content="untrusted">`, "snapshot", nil))
	if string(b) != `[{"kind":"text","text":"Title"}]` {
		t.Fatalf("unexpected snapshot: %s", b)
	}
}

func TestCanvasJSON(t *testing.T) {
	for _, bad := range []string{`[]`, `null`, `{"a":1,"\u0061":2}`, `{"a":[{"x":3,"x":4}]}`, `{"a":[[[[[[]]]]]]}`, `{"x":1e999}`, `{"x":9007199254740992}`, `{"nested":{"ToKeN":"x"}}`, `{"a":"` + strings.Repeat("界", 171) + `"}`, `{"a":[` + strings.Repeat("0,", 126) + `0]}`, `{"a":"\u0000"}`} {
		if State([]byte(bad)) != "" {
			t.Error("accepted invalid state", bad)
		}
	}
	if State([]byte(`{"x":1.0,"a":[[[[[true,null]]]]]}`)) != `{"a":[[[[[true,null]]]]],"x":1}` {
		t.Fatal("state normalization")
	}
}

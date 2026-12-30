package host

import "testing"

func TestP1Memory(t *testing.T) {
	p, err := openPrimary(t.TempDir(), nonce(), 1, true)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	commit := func(c Change) {
		t.Helper()
		c.Evidence = nonce()
		if _, err := p.commit(t.Context(), nonce(), []Change{c}, nil); err != nil {
			t.Fatal(err)
		}
	}
	commit(Change{Body: "Weekly report"})
	page, _ := p.load(hot)
	facts, _ := parseFacts(page)
	key := facts[0].id
	edit := Change{Entry: key, Revision: 1, Body: "图表, 右对齐。"}
	commit(edit)
	night := &checkpoint{day: "2026-01-15", next: []byte(`{}`)}
	replay := "ＷＥＥＫＬＹ   report"
	for _, tc := range []struct {
		name  string
		c     Change
		night *checkpoint
		want  error
	}{
		{"stale revision", edit, nil, errConflict},
		{"snapshot as new", Change{Body: replay}, nil, errForgotten},
		{"upkeep add", Change{Body: replay}, night, errForgotten},
		{"upkeep replace", Change{Body: replay, Entry: key, Revision: 2}, night, errForgotten},
		{"upkeep journal", Change{Body: "2026-01-15 | review | " + replay, Journal: true}, night, errForgotten},
	} {
		tc.c.Evidence = nonce()
		if _, _, err := p.plan(nonce(), []Change{tc.c}, tc.night); err != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
	commit(Change{Entry: key, Revision: 2, Body: "Weekly report"})
	commit(Change{Entry: key, Revision: 3, Forget: true})
	for _, s := range []string{replay, edit.Body, "图表,  右对齐。", "图表,\t右对齐。"} {
		if _, err := p.commit(t.Context(), nonce(), []Change{{Evidence: nonce(), Body: s}}, nil); err != errForgotten {
			t.Fatal("withdrawn replay", err)
		}
	}
}

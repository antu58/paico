package host

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
	_ "modernc.org/sqlite"
)

// Old hosts also generated a lossy MEMORY.md projection. Identity metadata,
// not that projection, distinguishes a migrated primary from a legacy one.
func (p *primary) initialize(bot string, prepare bool) error {
	m := metadata{Bot: bot, Epoch: p.epoch, Entries: map[string]version{}}
	files := map[string]string{hot: "", cold: "", tomb: "", soul: "# 派派\n"}
	if !prepare {
		if err := p.exportLegacy(files, &m); err != nil {
			return err
		}
	}
	for _, d := range []string{"memory", "memory/journal", ".snapshots"} {
		if err := p.root.Mkdir(d, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		if st, err := p.root.Lstat(d); err != nil || !st.IsDir() {
			return os.ErrPermission
		}
	}
	return p.save(files, m)
}

func (p *primary) exportLegacy(files map[string]string, m *metadata) error {
	const name = "memory.sqlite"
	f, err := p.regular(name)
	if err != nil {
		return err
	}
	defer f.Close()
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(p.dir, name)), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	var cursor string
	if err = db.QueryRow("SELECT night,cursor FROM identity WHERE bot=? AND epoch=?", m.Bot, m.Epoch).Scan(&m.Last, &cursor); err != nil {
		return err
	}
	if err = json.Unmarshal([]byte(cursor), &m.Cursor); err != nil {
		return err
	}
	rows, err := db.Query("SELECT entry,revision,body,locked,tombstone,source,at FROM revisions ORDER BY seq DESC")
	if err != nil {
		return err
	}
	defer rows.Close()
	var facts []fact
	gone := map[string]bool{}
	for rows.Next() {
		var id, body, source, at string
		var v version
		var forgotten bool
		if err = rows.Scan(&id, &v.Revision, &body, &v.Locked, &forgotten, &source, &at); err != nil {
			return err
		}
		ts, err := time.Parse(time.RFC3339Nano, at)
		if err != nil || !workerID.MatchString(id) || strings.ContainsAny(body, "\n\r") {
			return os.ErrInvalid
		}
		if m.Change == nil {
			m.Change = &protocol.MemoryChange{At: ts, Source: source}
		}
		if forgotten {
			gone[id] = true
			continue
		}
		if gone[id] {
			files[tomb] += id + " " + fingerprint(body) + "\n"
			continue
		}
		if prev, ok := m.Entries[id]; ok {
			v = prev
		} else {
			facts = append(facts, fact{id, ts.Format(time.DateOnly), body})
		}
		v.Hashes = append(v.Hashes, fingerprint(body))
		m.Entries[id] = v
	}
	if err = rows.Err(); err != nil {
		return err
	}
	files[hot], files[cold] = pages(facts)
	return nil
}

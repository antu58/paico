package host

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gofrs/flock"
	_ "modernc.org/sqlite"
)

// Only prepare may create a primary. A sync after disk loss must fail closed.
type primary struct {
	write sync.Mutex
	db    *sql.DB
	lock  *flock.Flock
	dir   string
	epoch int64
	file  os.FileInfo
}

func checksum(body string) string { h := sha256.Sum256([]byte(body)); return hex.EncodeToString(h[:]) }
func openPrimary(root, bot string, epoch int64, prepare bool) (*primary, error) {
	if !workerID.MatchString(bot) || epoch < 1 {
		return nil, os.ErrInvalid
	}
	dir := filepath.Join(root, bot)
	if prepare {
		if err := os.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return nil, os.ErrNotExist
	}
	path := filepath.Join(dir, "memory.sqlite")
	if !prepare {
		if st, e := os.Lstat(path); e != nil || !st.Mode().IsRegular() {
			return nil, os.ErrNotExist
		}
	}
	l := flock.New(filepath.Join(dir, "writer.lock"))
	if ok, e := l.TryLock(); e != nil || !ok {
		return nil, errors.New("memory primary locked")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		l.Close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	p := &primary{db: db, lock: l, dir: dir, epoch: epoch}
	success := false
	defer func() {
		if !success {
			p.close()
		}
	}()
	if prepare {
		_, err = db.Exec(`CREATE TABLE identity(bot TEXT PRIMARY KEY,epoch INTEGER NOT NULL,cursor TEXT NOT NULL DEFAULT '{}',night TEXT NOT NULL DEFAULT '');
 CREATE TABLE revisions(seq INTEGER PRIMARY KEY,entry TEXT NOT NULL,revision INTEGER NOT NULL,body TEXT NOT NULL,locked BOOLEAN NOT NULL,tombstone BOOLEAN NOT NULL,evidence TEXT NOT NULL,operation TEXT UNIQUE NOT NULL,source TEXT NOT NULL,at TEXT NOT NULL,UNIQUE(entry,revision));
 CREATE VIEW current AS SELECT * FROM revisions r WHERE NOT tombstone AND NOT EXISTS(SELECT 1 FROM revisions n WHERE n.entry=r.entry AND n.revision>r.revision);`)
		if err == nil {
			_, err = db.Exec(`INSERT INTO identity(bot,epoch) VALUES(?,?)`, bot, epoch)
		}
		if err != nil {
			return nil, err
		}
	}
	var ok int
	if err = db.QueryRow(`SELECT 1 FROM identity WHERE bot=? AND epoch=?`, bot, epoch).Scan(&ok); err != nil {
		return nil, err
	}
	if p.file, err = os.Lstat(path); err != nil || !p.file.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	if err = p.project(); err != nil {
		return nil, err
	}
	success = true
	return p, nil
}
func (p *primary) close() { p.db.Close(); p.lock.Close() }
func (p *primary) available() bool {
	st, err := os.Lstat(filepath.Join(p.dir, "memory.sqlite"))
	return err == nil && os.SameFile(st, p.file)
}
func (p *primary) read(entry string) (out protocol.MemoryResultPayload, err error) {
	if !p.available() {
		return out, os.ErrNotExist
	}
	var at, src string
	if e := p.db.QueryRow(`SELECT at,source FROM revisions ORDER BY seq DESC LIMIT 1`).Scan(&at, &src); e == nil {
		ts, e := time.Parse(time.RFC3339Nano, at)
		if e != nil {
			return out, e
		}
		out.MemoryChange = &protocol.MemoryChange{At: ts, Source: src}
	} else if e != sql.ErrNoRows {
		return out, e
	}
	if entry != "" {
		var v protocol.MemoryEntry
		err = p.db.QueryRow(`SELECT entry,revision,body,locked FROM current WHERE entry=?`, entry).Scan(&v.EntryID, &v.Revision, &v.Body, &v.OwnerLocked)
		if err == sql.ErrNoRows {
			out.Code = protocol.CodeMemoryEntryNotFound
			return out, nil
		}
		out.Entries = []protocol.MemoryEntry{v}
		return out, err
	}
	rows, err := p.db.Query(`SELECT body FROM current ORDER BY seq DESC LIMIT 48`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var s string
		if err = rows.Scan(&s); err != nil {
			return out, err
		}
		if b.Len()+len(s)+3 > 32<<10 {
			break
		}
		fmt.Fprintf(&b, "- %s\n", s)
	}
	s := b.String()
	out.Content = &s
	out.ContentHash = checksum(s)
	return out, rows.Err()
}
func (p *primary) project() error {
	page, err := p.read("")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(p.dir, ".page-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(*page.Content)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(p.dir, "MEMORY.md"))
}

type Change struct {
	Entry    string `json:"entry_id"`
	Body     string `json:"body"`
	Revision int    `json:"revision"`
	Forget   bool   `json:"forget"`
	Locked   bool   `json:"owner_locked"`
	Evidence string `json:"evidence"`
}
type checkpoint struct {
	day  string
	next json.RawMessage
}

// Changes and the cursor are one transaction. Evidence is a Core message ID,
// never a transcript path. The caller establishes origin before constructing it.
func (p *primary) commit(ctx context.Context, operation string, changes []Change, night *checkpoint) (bool, error) {
	// Serialize the durable transaction and its projection as one publication.
	p.write.Lock()
	defer p.write.Unlock()
	if !p.available() {
		return false, os.ErrNotExist
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	changed := false
	source := "chat"
	if night != nil {
		source = "upkeep"
	}
	for i, c := range changes {
		if !workerID.MatchString(c.Evidence) || len(c.Body) > 2048 || !safeEvidence(c.Body) || (!c.Forget && strings.TrimSpace(c.Body) == "") {
			return false, os.ErrInvalid
		}
		op := fmt.Sprintf("%s:%d", operation, i)
		var exists bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM revisions WHERE operation=?)`, op).Scan(&exists); err != nil {
			return false, err
		}
		if exists {
			continue
		}
		if c.Entry == "" && c.Revision == 0 && !c.Forget {
			c.Entry = checksum(op)[:32]
		} else if !workerID.MatchString(c.Entry) || c.Revision < 1 {
			return false, os.ErrInvalid
		}
		if c.Revision != 0 {
			var locked bool
			if err = tx.QueryRow(`SELECT locked FROM current WHERE entry=? AND revision=?`, c.Entry, c.Revision).Scan(&locked); err != nil || locked && night != nil {
				return false, os.ErrInvalid
			}
		}
		if c.Forget {
			c.Body = ""
		}
		if night != nil {
			if c.Locked || c.Forget || c.Revision != 0 {
				return false, os.ErrInvalid
			}
			if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM revisions WHERE evidence=? OR body=?)`, c.Evidence, c.Body).Scan(&exists); err != nil {
				return false, err
			}
			if exists {
				continue
			}
		}
		_, err = tx.Exec(`INSERT INTO revisions(entry,revision,body,locked,tombstone,evidence,operation,source,at) VALUES(?,?,?,?,?,?,?,?,?)`, c.Entry, c.Revision+1, c.Body, c.Locked, c.Forget, c.Evidence, op, source, time.Now().UTC().Format(time.RFC3339Nano))
		if err != nil {
			return false, err
		}
		changed = true
	}
	if night != nil {
		if !json.Valid(night.next) {
			return false, os.ErrInvalid
		}
		if _, err = tx.Exec(`UPDATE identity SET night=?,cursor=?`, night.day, string(night.next)); err != nil {
			return false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	if changed {
		return true, p.project()
	}
	return false, nil
}

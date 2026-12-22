package main

import (
	"github.com/antu58/paico/packages/protocol"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const privateHome = "虚构地址海棠路85号"
const privateQuote = "虚构内部报价30451"

func seedPrivateMemory(a *app, user, bot string) {
	dir := filepath.Join(a.root, user, "bots", bot)
	must(os.MkdirAll(dir, 0700))
	must(os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("# Memory\n- 2026-12-12 "+privateHome+"\n"+privateQuote+"\n"+strings.Repeat("- 2026-12-11 保留在热层\n", 1050)+"- 2026-12-10 超出热层\n"), 0600))
}
func TestExternalIMMemoryBoundary(t *testing.T) {
	for _, channel := range []string{"feishu", "wechat"} {
		for _, kind := range []string{"group", "p2p"} {
			t.Run(channel+"/"+kind, func(t *testing.T) {
				f := newIMFixture(t)
				seedPrivateMemory(f.a, f.p.UserID, f.bot)
				seedPrivateTasks(t, f.a, f.p, f.bot)
				_, session := f.submit(f.external(channel, kind), "公开问题")
				legacy := digest(strings.Join([]string{originIM, session, "", "", ""}, "|"))

				exec(f.ctx, f.a.db, "INSERT INTO session_messages(id,session_id,role,content,history_audience) VALUES($1,$2,'assistant',$3,$4)", id(), session, privateHome, legacy)
				queuePeers.Store(f.a, func(protocol.Message, func(protocol.Message) error) { t.Error("pending IM reached host") })
				defer queuePeers.Delete(f.a)
				if f.a.foregroundDispatcher().claim(f.ctx) != nil || !exists(f.ctx, f.a.db, "SELECT FROM connector_inbox WHERE session_id=$1 AND state='waiting' AND reply_text=''", session) {
					t.Fatal("pending IM read private data")
				}
				if exists(f.ctx, f.a.db, "SELECT FROM admissions WHERE scope_json::text LIKE '%'||$1::text||'%'", privateHome) {
					t.Fatal("private history leaked into an admission")
				}
			})
		}
	}

}

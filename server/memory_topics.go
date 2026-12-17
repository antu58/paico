package main

import (
	"database/sql"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	"golang.org/x/text/unicode/norm"
)

func topicName(raw string) string {
	require(utf8.ValidString(raw) && strings.IndexFunc(raw, unicode.IsControl) < 0, 400, "无效的专题名")
	name := norm.NFC.String(strings.TrimSpace(raw))
	require(name != "" && utf8.RuneCountInString(name) <= 96 && !strings.ContainsAny(name, `/\`) && !strings.HasPrefix(name, ".") && !reservedMemoryTopic(strings.ToLower(name)), 400, "无效的专题名")
	return name
}

// A name never becomes a path. Existing ASCII files keep their exact key;
// new files use an opaque identifier even when the display name is ASCII.
func (s revisionStore) topicKey(dir *os.Root, raw string, create bool) string {
	name := topicName(raw)
	var key string
	err := s.t.QueryRowContext(s.ctx, `SELECT topic FROM memory_topic_names WHERE user_id=$1 AND bot_id=$2 AND (name=$3 OR topic=$3)`, s.user, s.bot, name).Scan(&key)
	if err == nil {
		return memoryName(key, false)
	}
	mustUnlessNoRows(err)
	if topicSlug.MatchString(name) && (loadMemoryFile(dir, name+".md", memoryTopicBytes).exists || exists(s.ctx, s.t, `SELECT FROM memory_revisions WHERE user_id=$1 AND bot_id=$2 AND topic=$3`, s.user, s.bot, name)) {
		return name
	}
	require(create, 404, "专题不存在")
	key = "t-" + id()
	require(!loadMemoryFile(dir, key+".md", memoryTopicBytes).exists && !exists(s.ctx, s.t, `SELECT FROM memory_topic_names WHERE user_id=$1 AND bot_id=$2 AND (name=$3 OR topic=$3)`, s.user, s.bot, key), 409, "专题标识冲突")
	exec(s.ctx, s.t, `INSERT INTO memory_topic_names(user_id,bot_id,topic,name) VALUES($1,$2,$3,$4)`, s.user, s.bot, key, name)
	return key
}

func (s revisionStore) renameTopic(dir *os.Root, key, raw string) {
	name := topicName(raw)
	require(loadMemoryFile(dir, key+".md", memoryTopicBytes).exists, 404, "专题不存在")
	if topicSlug.MatchString(name) && name != key {
		require(!loadMemoryFile(dir, name+".md", memoryTopicBytes).exists && !exists(s.ctx, s.t, `SELECT FROM memory_revisions WHERE user_id=$1 AND bot_id=$2 AND topic=$3`, s.user, s.bot, name), 409, "专题名已被占用")
	}
	require(!exists(s.ctx, s.t, `SELECT FROM memory_topic_names WHERE user_id=$1 AND bot_id=$2 AND topic<>$3 AND (name=$4 OR topic=$4)`, s.user, s.bot, key, name), 409, "专题名已被占用")
	exec(s.ctx, s.t, `INSERT INTO memory_topic_names(user_id,bot_id,topic,name) VALUES($1,$2,$3,$4)
 ON CONFLICT(user_id,bot_id,topic) DO UPDATE SET name=excluded.name`, s.user, s.bot, key, name)
}

func (s revisionStore) topicDisplay(key string) string {
	var name string
	if err := s.t.QueryRowContext(s.ctx, `SELECT name FROM memory_topic_names WHERE user_id=$1 AND bot_id=$2 AND topic=$3`, s.user, s.bot, key).Scan(&name); err != sql.ErrNoRows {
		must(err)
		return name
	}
	return key
}

// Keep a whole grapheme and an entire balanced span or omit it. Reserve
// the suffix separately; a preview is never an edit anchor.
func memoryPreview(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	pairs := map[string]string{"(": ")", "（": "）", "[": "]", "【": "】", "{": "}", "《": "》", "「": "」", "“": "”", "‘": "’", "`": "`"}
	var stack []string
	it := uniseg.NewGraphemes(text)
	end, safe, count := 0, 0, 0
	for it.Next() {
		count++
		if count > limit {
			break
		}
		v := it.Str()
		if len(stack) > 0 && stack[len(stack)-1] == v {
			stack = stack[:len(stack)-1]
		} else if close := pairs[v]; close != "" {
			stack = append(stack, close)
		}
		_, end = it.Positions()
		if count < limit && len(stack) == 0 {
			safe = end
		}
	}
	if count <= limit && len(stack) == 0 {
		return text
	}
	prefix := strings.TrimSpace(text[:safe])
	if pos := strings.LastIndex(text[:end], "http"); pos >= 0 && pos < len(prefix) && !strings.ContainsAny(prefix[pos:], " \t") {
		prefix = strings.TrimSpace(prefix[:pos])
	}
	if prefix == "" {
		return ""
	}
	return prefix + "…"
}

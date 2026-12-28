package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

const maxSignals = 128
const terminalTransferTTL = 2 * time.Minute

var transferHash = regexp.MustCompile("^[a-f0-9]{64}$")

type transferEntry struct {
	protocol.Transfer
	seatID       string
	UserID       string           `json:"user_id"`
	Subject      string           `json:"-"`
	SourceNodeID *string          `json:"source_node_id"`
	TargetNodeID string           `json:"target_node_id"`
	SourceName   string           `json:"source_name"`
	TargetName   string           `json:"target_name"`
	ReasonCode   string           `json:"reason_code,omitempty"`
	ErrorMessage string           `json:"error_message"`
	CreatedAt    time.Time        `json:"created_at"`
	UpdatedAt    time.Time        `json:"updated_at"`
	Signals      []transferSignal `json:"-"`
}
type transferSignal struct {
	Seq    int             `json:"seq"`
	Signal protocol.Signal `json:"signal"`
}

func (t transferEntry) active() bool { return t.Status == "connecting" || t.Status == "transferring" }
func (a *app) transferFor(p actor, key string) transferEntry {
	a.transferMu.Lock()
	defer a.transferMu.Unlock()
	t, ok := a.transferEntries[key]
	require(ok && t.UserID == p.UserID && t.Subject == p.Subject, 404, "transfer not found")
	return t
}
func (a *app) transfers(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	if r.Method == "GET" {
		filter := r.URL.Query().Get("node_id")
		require(filter == "" || validNode.MatchString(filter), 400, "invalid device filter")
		list := []transferEntry{}
		a.transferMu.Lock()
		for _, t := range a.transferEntries {
			if t.UserID == p.UserID && t.Subject == p.Subject && (filter == "" || t.TargetNodeID == filter || t.SourceNodeID != nil && *t.SourceNodeID == filter) {
				list = append(list, t)
			}
		}
		a.transferMu.Unlock()
		sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
		lang := userLanguage(ctx, a.db, p.UserID)
		for i := range list {
			list[i] = list[i].translated(lang).withICE()
		}
		jsonOut(w, 200, list)
		return
	}
	i := readInput(w, r)
	source, target := i.str("source_node_id"), i.str("target_node_id")
	name, sum, size := i.raw("file_name"), i.str("sha256"), i.integer("file_size")
	require(validFileName(name) && transferHash.MatchString(sum) && size >= 0, 400, "invalid transfer metadata")
	require(size != 0 || sum == digest(""), 400, "empty file sha256 mismatch")
	require(i.raw("source_path") == "", 400, "select a local file on the sending client")
	a.requireDevice(ctx, p, target, "supports_file_transfer")
	if source != "" {
		a.requireDevice(ctx, p, source, "supports_file_transfer")
	}
	now := time.Now().UTC()
	t := transferEntry{Transfer: protocol.Transfer{ID: id(), FileName: name, FileSize: size, SHA256: sum, Status: "connecting"}, UserID: p.UserID, Subject: p.Subject, TargetNodeID: target, SourceName: "Web", CreatedAt: now, UpdatedAt: now}
	tx(ctx, a.db, func(q *sql.Tx) {
		userLock(ctx, q, p.UserID)
		if v := currentSeat(ctx); v != nil {
			t.seatID = v.AttemptID
			require(exists(ctx, q, "SELECT FROM device_seats WHERE id=$1 AND seat_state='active'", t.seatID), 409, "device draining")
		}
		requireNotDraining(ctx, q, p.UserID, source, target)
		if i["session_id"] != nil || i["bot_id"] != nil {
			t.ChatSessionID = safeID(i.str("session_id"))
			bot := safeID(i.str("bot_id"))
			host := a.uploadHost(ctx, q, p, bot, t.ChatSessionID, target)
			require(!host.TrustedCloud && size > 0, 400, "invalid chat transfer")
			trackUpload(ctx, q, p.UserID, bot, target, &t.Transfer)
		}
		err := q.QueryRowContext(ctx, "SELECT COALESCE(NULLIF(alias, ''), name) FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3 AND online AND supports_file_transfer AND (device_type IN ('desktop','server','ios','android') OR device_type='cloud' AND host_protocol=1)", p.UserID, target, p.Subject).Scan(&t.TargetName)
		require(err != sql.ErrNoRows, 409, "NODE_OFFLINE: 目标设备当前离线，无法点对点传输")
		must(err)
		if source != "" {
			t.SourceNodeID = &source
			must(q.QueryRowContext(ctx, "SELECT COALESCE(NULLIF(alias, ''), name) FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3 AND supports_file_transfer", p.UserID, source, p.Subject).Scan(&t.SourceName))
		}
		a.nodesMu.Lock()
		n := a.nodes[nodeKey(p.UserID, target)]
		a.nodesMu.Unlock()
		require(n != nil, 409, "NODE_OFFLINE: 目标设备当前离线，无法点对点传输")
		a.transferMu.Lock()
		defer a.transferMu.Unlock()
		count := 0
		for _, other := range a.transferEntries {
			if other.UserID == p.UserID && other.TargetNodeID == target && other.active() {
				count++
			}
		}
		require(count < 2, 409, "目标设备正在处理其他文件")
		if a.transferEntries == nil {
			a.transferEntries = map[string]transferEntry{}
		}
		a.transferEntries[t.ID] = t
	})
	a.emitTransfer(t)
	jsonOut(w, 201, t.withICE())
}
func (a *app) getTransfer(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	jsonOut(w, 200, a.transferFor(who(r), safeID(r.PathValue("id"))).translated(userLanguage(r.Context(), a.db, who(r).UserID)).withICE())
}
func (i input) integer(key string) int64 {
	var number int64
	require(string(i[key]) != "null" && json.Unmarshal(i[key], &number) == nil, 400, "invalid "+key)
	return number
}

func validFileName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 && !strings.ContainsAny(name, "/\\\x00\r\n")
}

// ICE candidates and SDP have strict bounded schemas. No arbitrary binary payload is accepted.
func validSignal(s *protocol.Signal, description string) bool {
	if s == nil {
		return false
	}
	switch s.Type {
	case description:
		return len(s.SDP) > 0 && len(s.SDP) <= 32<<10 && strings.HasPrefix(s.SDP, "v=0") && len(s.Candidate) == 0
	case "ice_candidate":
		if s.SDP != "" || len(s.Candidate) > 4096 {
			return false
		}
		var candidate struct {
			Candidate        *string `json:"candidate"`
			SDPMid           *string `json:"sdpMid"`
			SDPMLineIndex    *uint16 `json:"sdpMLineIndex"`
			UsernameFragment *string `json:"usernameFragment"`
		}
		dec := json.NewDecoder(strings.NewReader(string(s.Candidate)))
		dec.DisallowUnknownFields()
		return dec.Decode(&candidate) == nil && candidate.Candidate != nil && (strings.TrimSpace(*candidate.Candidate) == "" || strings.HasPrefix(*candidate.Candidate, "candidate:"))
	}
	return false
}

func emptyICECandidate(s *protocol.Signal) bool {
	if s == nil || s.Type != "ice_candidate" {
		return false
	}
	var c struct {
		Candidate string `json:"candidate"`
	}
	return json.Unmarshal(s.Candidate, &c) == nil && strings.TrimSpace(c.Candidate) == ""
}

func (a *app) transferSignals(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	t := a.transferFor(p, key)
	source := ""
	if t.SourceNodeID != nil {
		source = *t.SourceNodeID
	}
	requireDeviceWork(ctx, a.db, p.UserID, source, t.TargetNodeID)
	if r.Method == "GET" {
		after, err := strconv.Atoi(r.URL.Query().Get("after"))
		if r.URL.Query().Get("after") == "" {
			after, err = 0, nil
		}
		require(err == nil && after >= 0, 400, "invalid signal cursor")
		signals := []transferSignal{}
		for _, s := range t.Signals {
			if s.Seq > after {
				signals = append(signals, s)
			}
		}
		jsonOut(w, 200, signals)
		return
	}
	var s protocol.Signal
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 48<<10))
	dec.DisallowUnknownFields()
	require(dec.Decode(&s) == nil && validSignal(&s, "offer"), 400, "invalid WebRTC signal")
	if emptyICECandidate(&s) {
		w.WriteHeader(204)
		return
	}
	require(t.active(), 409, "transfer already ended")
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(p.UserID, t.TargetNodeID)]
	a.nodesMu.Unlock()
	if s.Type == "offer" {
		if t.ChatSessionID != "" {
			// Order the offer before cleanup, or reject it after retirement.
			defer a.fileLocks.lock("offer/" + key)()
			require(n != nil && n.chatUploads && exists(ctx, a.db, `SELECT FROM chat_uploads u JOIN bot_sessions s ON (s.user_id,s.id)=(u.user_id,u.session_id)
				JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
				WHERE u.user_id=$1 AND u.id=$2 AND u.node_id=b.host_node_id AND NOT u.deleting AND u.saved_path IS NULL AND s.deleting_at IS NULL AND b.deleting_at IS NULL`, p.UserID, key), 409, "HOST_CHANGED")
		}
		t = t.withICE()
	}
	t.Transfer.SourceName = t.SourceName
	t.Transfer.TargetNodeID = t.TargetNodeID
	if t.SourceNodeID != nil {
		t.Transfer.SourceNodeID = *t.SourceNodeID
	}
	if n == nil || n.send(protocol.Message{Type: "transfer_signal", Transfer: &t.Transfer, Signal: &s}) != nil {
		a.failTransfer(ctx, p.UserID, key, protocol.TransferFailure)
		fail(409, "NODE_OFFLINE: 目标设备当前离线，无法点对点传输")
	}
	w.WriteHeader(204)
}
func (a *app) emitTransfer(t transferEntry) {
	if t.ReasonCode != "" && a.db != nil {
		t = t.translated(userLanguage(context.Background(), a.db, t.UserID))
	}
	a.emitLive(t.UserID, "transfer.updated", "transfer", t.ID, map[string]any{
		"id": t.ID, "source_node_id": t.SourceNodeID, "target_node_id": t.TargetNodeID,
		"source_name": t.SourceName, "target_name": t.TargetName, "file_name": t.FileName, "file_size": t.FileSize,
		"status": t.Status, "bytes_transferred": t.BytesTransferred, "saved_path": t.SavedPath,
		"reason_code": t.ReasonCode, "error_message": t.ErrorMessage, "created_at": t.CreatedAt, "updated_at": t.UpdatedAt,
	})
}

type transferCopy struct{ zh, en string }

var transferReasons = map[string]transferCopy{
	"connection_failed":  {protocol.TransferFailure, "Direct connection failed. Check both networks and retry."},
	"connection_timeout": {"建立连接超时，请检查双方网络后重试。", "Connection timed out. Check both networks and try again."},
	"transfer_timeout":   {"传输超时，请检查双方网络后重试。", "File transfer timed out. Check both networks and try again."},
	"interrupted":        {"连接已中断，请检查双方网络后重试。", "Connection interrupted. Check both networks and try again."},
	"disconnected":       {"设备连接已断开，请重新连接后重试。", "Device connection lost. Reconnect and try again."},
	"read_failed":        {"无法读取所选文件，请重新选择。", "Cannot read the selected file. Select it again."},
	"save_failed":        {"无法保存接收的文件，请检查接收目录和可用空间。", "Cannot save the received file. Check the receiving folder and available space."},
	"unavailable":        {"目标设备不可用，请确认设备在线后重试。", "Target device unavailable. Check that it is online and retry."},
	"rejected":           {"目标设备暂时无法接收文件，请稍后重试。", "The target cannot accept the file right now. Try again later."},
	"ended":              {"对方已结束传输。", "The other device ended the transfer."},
	"incomplete":         {"文件传输中断，请重新发送。", "File transfer interrupted. Send it again."},
	"permission_denied":  {protocol.TransferPermissionFailure, "The target device cannot write to the receive directory. Check folder permissions or change the directory in settings."},
	"storage_full":       {protocol.TransferStorageFull, "The target device is out of disk space. Free up space and try again."},
	"filesystem_failed":  {protocol.TransferFilesystemFailure, "The receive directory is not writable or the filesystem failed. Check the folder and disk."},
	"checksum_failed":    {protocol.TransferChecksumFailure, "File size or SHA-256 verification failed."},
	"invalid_data":       {protocol.TransferDataFailure, "The file data is incomplete or invalid. Send the file again."},
	"filename_failed":    {protocol.TransferFilenameFailure, "Could not choose an available filename. Clean up the receive directory and try again."},
	"busy":               {protocol.TransferBusy, "The target device is receiving other files."},
	"canceled":           {"已取消传输", "Transfer canceled."},
}

func transferCode(reason string) string {
	if !utf8.ValidString(reason) || strings.ContainsFunc(reason, unicode.IsControl) {
		return "connection_failed"
	}
	reason = strings.TrimSpace(reason)
	// Accept legacy device messages only here. New clients send a reason code.
	if _, ok := transferReasons[reason]; ok && reason != "canceled" {
		return reason
	}
	for code, copy := range transferReasons {
		if code != "canceled" && (reason == copy.zh || reason == copy.en) {
			return code
		}
	}
	switch reason {
	case "", "点对点直连失败，请检查双方网络环境后重试",
		"Direct connection failed. Check both networks and retry.", "Direct connection failed. Check both network connections and try again.",
		"Could not establish a direct connection. Check both networks and try again.", "无法建立直连，请检查双方网络后重试。":
		return "connection_failed"
	case "Direct connection timed out.", "Direct connection timed out. Check both networks and try again.", "建立直连超时，请检查双方网络后重试。":
		return "connection_timeout"
	case "File transfer timed out while waiting for data or acknowledgement.", "File transfer timed out. Check both networks and try again.":
		return "transfer_timeout"
	case "Direct connection interrupted. Check both networks and try again.", "直连已中断，请检查双方网络后重试。":
		return "interrupted"
	case "Device connection lost. Reconnect and try again.":
		return "disconnected"
	case "File SHA-256 verification failed.", "File verification failed. Send it again.", "文件校验失败，请重新发送。":
		return "checksum_failed"
	case "The file is invalid or has changed.", "Cannot read the selected file. Select it again.":
		return "read_failed"
	case "The receive folder is unavailable.", "Cannot save the received file. Check the receiving folder and available space.":
		return "save_failed"
	case "Target device unavailable. Check that it is online and retry.":
		return "unavailable"
	case "The target cannot accept the file right now. Try again later.":
		return "rejected"
	case "The other device ended the transfer.":
		return "ended"
	}
	return "incomplete"
}
func (t transferEntry) translated(lang string) transferEntry {
	if reason, ok := transferReasons[t.ReasonCode]; ok {
		t.ErrorMessage = localized(lang, reason.zh, reason.en)
	}
	return t
}
func (t *transferEntry) setFailure(reason string) {
	t.ReasonCode = transferCode(reason)
	t.ErrorMessage = transferReasons[t.ReasonCode].zh
}
func (a *app) failTransfer(ctx context.Context, user, key, reason string) {
	a.finishTransferFailure(ctx, user, key, reason, false)
}
func (a *app) finishTransferFailure(ctx context.Context, user, key, reason string, canceled bool) bool {
	a.transferMu.Lock()
	t, ok := a.transferEntries[key]
	changed := ok && t.UserID == user && t.active()
	if changed {
		t.Status = "failed"
		t.setFailure(reason)
		if canceled {
			t.ReasonCode = "canceled"
			t.ErrorMessage = transferReasons[t.ReasonCode].zh
		}
		t.UpdatedAt = time.Now().UTC()
		t.Signals = nil
		a.transferEntries[key] = t
	}
	a.transferMu.Unlock()
	if changed {
		a.emitTransfer(t)
		if !canceled {
			a.recordTransferFailure(ctx, t)
		}
	}
	return changed
}
func (a *app) cancelTransfer(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	t := a.transferFor(p, key)
	var input struct {
		Reason     string `json:"reason"`
		ReasonCode string `json:"reason_code"`
		Canceled   bool   `json:"canceled"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	dec.DisallowUnknownFields()
	err := dec.Decode(&input)
	require(err == io.EOF || err == nil, 400, "invalid transfer failure")
	if err == nil {
		require(dec.Decode(new(any)) == io.EOF, 400, "invalid transfer failure")
	}
	if input.ReasonCode != "" {
		_, ok := transferReasons[input.ReasonCode]
		require(ok && input.ReasonCode != "canceled", 400, "invalid transfer failure")
		input.Reason = input.ReasonCode
	}
	a.stopTransfer(ctx, t, input.Reason, input.Canceled)
	jsonOut(w, 200, a.transferFor(p, key).translated(userLanguage(ctx, a.db, p.UserID)))
}
func (a *app) stopTransfer(ctx context.Context, t transferEntry, reason string, canceled bool) {
	if a.finishTransferFailure(ctx, t.UserID, t.ID, reason, canceled) {
		a.nodesMu.Lock()
		n := a.nodes[nodeKey(t.UserID, t.TargetNodeID)]
		a.nodesMu.Unlock()
		if n != nil {
			_ = n.sendControl(protocol.Message{Type: "transfer_signal", Transfer: &protocol.Transfer{ID: t.ID}, Signal: &protocol.Signal{Type: "cancel"}})
		}
	}
}
func (a *app) nodeTransferMessage(ctx context.Context, user, node string, m protocol.Message) {
	if m.Transfer == nil || !validID.MatchString(m.Transfer.ID) {
		return
	}
	key := m.Transfer.ID
	// Persist the node receipt before making completion observable. Never wait
	// for a database connection while holding the global transfer mutex.
	if m.Type == "transfer_status" && m.Transfer.Status == "completed" {
		a.transferMu.Lock()
		entry := a.transferEntries[key]
		a.transferMu.Unlock()
		if entry.ChatSessionID != "" && entry.UserID == user && entry.TargetNodeID == node && entry.Status == "transferring" {
			saved := m.Transfer.SavedPath
			if !absoluteDevicePath(saved) || !localFileText(saved, 2048) {
				return
			}
			exec(ctx, a.db, `UPDATE chat_uploads SET saved_path=$4 WHERE id=$1 AND user_id=$2 AND node_id=$3 AND saved_path IS NULL AND NOT deleting`, key, user, node, saved)
		}
	}
	var changed bool
	var t transferEntry
	func() {
		a.transferMu.Lock()
		defer a.transferMu.Unlock()
		var ok bool
		t, ok = a.transferEntries[key]
		if !ok || t.UserID != user || t.TargetNodeID != node || !t.active() {
			return
		}
		switch m.Type {
		case "transfer_signal":
			if !validSignal(m.Signal, "answer") || emptyICECandidate(m.Signal) || len(t.Signals) >= maxSignals {
				return
			}
			t.Signals = append(append([]transferSignal(nil), t.Signals...), transferSignal{Seq: len(t.Signals) + 1, Signal: *m.Signal})
			a.transferEntries[key] = t
			changed = true
			return
		case "transfer_status":
			switch m.Transfer.Status {
			case "transferring":
				if t.Status != "connecting" && m.Transfer.BytesTransferred == nil {
					return
				}
				if progress := m.Transfer.BytesTransferred; progress != nil {
					if *progress < 0 || *progress > t.FileSize || t.BytesTransferred != nil && *progress < *t.BytesTransferred {
						return
					}
					v := *progress
					t.BytesTransferred = &v
				}
				t.Status = "transferring"
			case "completed":
				saved := m.Transfer.SavedPath
				if t.Status != "transferring" || saved == "" || len(saved) > 4096 || strings.ContainsAny(saved, "\x00\r\n") {
					return
				}
				t.Status = "completed"
				size := t.FileSize
				t.BytesTransferred = &size
				t.SavedPath = saved
				t.Signals = nil
			case "failed":
				t.Status = "failed"
				t.setFailure(m.Error)
				t.Signals = nil
			default:
				return
			}
			t.UpdatedAt = time.Now().UTC()
			a.transferEntries[key] = t
			changed = true
		}
	}()
	if changed {
		if m.Type == "transfer_signal" {
			a.emitLive(t.UserID, "transfer.signal", "transfer", t.ID, map[string]any{})
		} else {
			a.emitTransfer(t)
			switch t.Status {
			case "completed":
				a.emitLive(t.UserID, "toast", "transfer", t.ID, map[string]any{
					"kind": "transfer.completed", "resource_type": "transfer", "resource_id": t.ID,
					"resource_name": t.FileName, "title": localized(userLanguage(ctx, a.db, t.UserID), "已发送「"+t.FileName+"」到 "+t.TargetName, "Sent \""+t.FileName+"\" to "+t.TargetName),
					"title_en": "Sent \"" + t.FileName + "\" to " + t.TargetName, "saved_path": t.SavedPath,
					"target_node_id": t.TargetNodeID, "target_name": t.TargetName,
				})
			case "failed":
				a.recordTransferFailure(ctx, t)
			}
		}
	}
}
func (a *app) nodeHasTransfers(user, node string) bool {
	return len(a.nodeTransfers(user, node)) > 0
}
func (a *app) nodeTransfers(user, node string) []transferEntry {
	a.transferMu.Lock()
	defer a.transferMu.Unlock()
	var active []transferEntry
	for _, t := range a.transferEntries {
		if t.UserID == user && (t.TargetNodeID == node || t.SourceNodeID != nil && *t.SourceNodeID == node) && t.active() {
			active = append(active, t)
		}
	}
	return active
}
func (a *app) failNodeTransfers(user, node string) {
	for _, t := range a.nodeTransfers(user, node) {
		a.failTransfer(context.Background(), user, t.ID, protocol.TransferFailure)
	}
}
func (a *app) cleanTransfers(now time.Time) {
	a.transferMu.Lock()
	failed := []transferEntry{}
	for k, t := range a.transferEntries {
		if !t.active() {
			if now.Sub(t.UpdatedAt) >= terminalTransferTTL {
				delete(a.transferEntries, k)
			}
			continue
		}
		if (t.Status == "connecting" && now.Sub(t.CreatedAt) >= 45*time.Second) || (t.Status == "transferring" && now.Sub(t.UpdatedAt) >= 24*time.Hour) {
			t.Status = "failed"
			t.setFailure("connection_failed")
			t.UpdatedAt = now
			t.Signals = nil
			a.transferEntries[k] = t
			failed = append(failed, t)
		}
	}
	a.transferMu.Unlock()
	for _, t := range failed {
		a.emitTransfer(t)
		a.recordTransferFailure(context.Background(), t)
	}
}
func (a *app) expireTransfers() {
	go func() {
		var drafts map[string][]string
		for {
			drafts = a.sweepUploadDrafts(drafts)
			time.Sleep(24 * time.Hour)
		}
	}()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for now := range ticker.C {
		a.cleanTransfers(now)
		a.cleanBrowserPresence(now)
	}
}

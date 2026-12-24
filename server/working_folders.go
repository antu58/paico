package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/internal/region"
)

const folderGrantAction = protocol.GrantFolders

type folderAccessError struct {
	*protocol.WorkerFailure
	NodeID string `json:"node_id"`
	Path   string `json:"local_path"`
	Action string `json:"action,omitempty"`
}

// Free text can never select a directory. A home-path hint without local_path
// must not silently run in an empty workspace with the CLI's private HOME.
var taskHomeHint = regexp.MustCompile(`~[/\\][^\s\x60'"，。；、)）]+`)

func deviceContains(root, target string) bool {
	sep := "/"
	if !strings.HasPrefix(root, "/") {
		sep = `\`
	}
	return root != "" && (target == root || strings.HasPrefix(target, root+sep))
}

func executionDirectory(ctx context.Context, t *sql.Tx, p actor, node *nodeConn, job protocol.Job, raw string, direct bool) string {
	var home string
	var folders []byte
	err := t.QueryRowContext(ctx, `SELECT coalesce(metrics->>'user_home',''),coalesce(metrics->'working_folders','[]')
	 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_id=$3 AND online AND owner_subject=$4`, p.UserID, job.NodeID, node.generation, p.Subject).Scan(&home, &folders)
	require(err != sql.ErrNoRows, 409, "device reconnecting")
	must(err)
	var roots []string
	must(json.Unmarshal(folders, &roots))
	check := func(path string) string {
		target, ok := deviceDirectoryPath(protocol.ExpandDeviceHome(path, home))
		require(ok && len(target) <= 2048 && localFileText(target, 2048), 400, "absolute execution directory required")
		if node.TrustedCloud || slices.ContainsFunc(roots, func(root string) bool { return deviceContains(root, target) }) && !protocol.ProtectedTaskPath(strings.ReplaceAll(target, `\`, "/")) {
			return target
		}
		require(direct, 403, "FOLDER_GRANT_REQUIRED")
		lang := userLanguage(ctx, t, p.UserID)
		e := folderAccessError{WorkerFailure: protocol.ExecutionFailure("folder_grant_required", 0, lang == region.English), NodeID: job.NodeID, Path: target}
		if node.folderGrantSupported && !deviceContains(target, home) && protocol.GrantPaths([]string{target}) != nil {
			e.Action = "request_folder_grant"
			e.SuggestedAction = localized(lang, "请申请所需工作文件夹的授权。", "Request access to the required working folder.")
		}
		panic(e)
	}
	var target string
	if raw != "" {
		target = check(raw)
	}
	if !node.TrustedCloud {
		text := job.Task
		if home != "" {
			text = strings.ReplaceAll(text, home+"/", "~/")
			text = strings.ReplaceAll(text, home+`\`, `~\`)
		}
		for _, hint := range taskHomeHint.FindAllString(text, -1) {
			path := check(hint)
			require(deviceContains(target, path), 400, "absolute execution directory required")
		}
	}
	return target
}

func deviceHome(ctx context.Context, q querier, p actor, node string) string {
	var home string
	mustUnlessNoRows(q.QueryRowContext(ctx, `SELECT coalesce(metrics->>'user_home','') FROM agent_nodes WHERE user_id=$1 AND owner_subject=$2 AND id=$3 AND device_type IN ('desktop','server')`, p.UserID, p.Subject, node).Scan(&home))
	return home
}

func (a *app) folderTarget(ctx context.Context, t *sql.Tx, p actor, node string) (*nodeConn, string) {
	h := a.hosts(ctx, t, p)[node]
	require(h != nil && h.Owned && node != "cloud" && h.Capabilities.WorkingFolders && (h.DeviceType == "desktop" || h.DeviceType == "server"), 403, "personal computer required")
	require(h.Online, 409, "FOLDER_GRANT_OFFLINE: 设备离线，未授权")
	require(h.conn.folderGrantSupported, 409, "FOLDER_GRANT_UNSUPPORTED: 请更新电脑端")
	requireNotDraining(ctx, t, p.UserID, node, node)
	var name string
	must(t.QueryRowContext(ctx, `SELECT coalesce(nullif(alias,''),name) FROM agent_nodes WHERE user_id=$1 AND id=$2`, p.UserID, node).Scan(&name))
	return h.conn, name
}

func (a *app) requestFolderGrant(ctx context.Context, call callContext, i input) map[string]string {
	p, node, reason := call.Actor, i.str("node_id"), i.str("reason")
	var paths []string
	must(json.Unmarshal(i["paths"], &paths))
	var result map[string]string
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		requireWorkspaceTurn(ctx, t, call)
		mid, _ := call.directInput(ctx, t)
		require(mid != "", 403, "direct owner request required")
		if node == "" {
			must(t.QueryRowContext(ctx, "SELECT host_node_id FROM bots WHERE user_id=$1 AND id=$2", p.UserID, call.Bot).Scan(&node))
		}
		home := deviceHome(ctx, t, p, node)
		for i, path := range paths {
			paths[i] = protocol.ExpandDeviceHome(path, home)
		}
		paths = protocol.GrantPaths(paths)
		require(len(paths) > 0 && reason != "" && !slices.ContainsFunc(paths, func(root string) bool {
			return deviceContains(root, home)
		}), 400, "invalid working folders or reason")
		receipt := toolIntent(ctx)
		activity := receipt.lookup(ctx, t)
		if activity == "" {
			// A model can repeat a pending batch with a fresh tool operation ID.
			mustUnlessNoRows(t.QueryRowContext(ctx, `SELECT id FROM decisions WHERE user_id=$1 AND session_id=$2 AND turn_id=$3
    AND status='pending' AND target_kind='working-folder-grant' AND target_id=$4
    AND payload_json#>'{proposal,args,paths}'=$5::jsonb`, p.UserID, call.Session, call.Turn, node, string(mustJSON(paths))).Scan(&activity))
			if activity != "" {
				receipt.save(ctx, t, activity)
			}
		}
		if activity == "" {
			n, name := a.folderTarget(ctx, t, p, node)
			name = a.collaborationSummary(name, 128)
			lang := userLanguage(ctx, t, p.UserID)
			title := localized(lang, "授权工作文件夹", "Allow working folder access")
			reason = a.collaborationSummary(reason, 300)
			detail := localized(lang, "允许长期访问以下工作文件夹？", "Allow ongoing access to these working folders?") + "\n" + name + " (" + node + ")\n" + strings.Join(paths, "\n") + "\n" + reason
			expires := time.Now().UTC().Add(15 * time.Minute)
			action := workspaceAction{ID: id(), Action: folderGrantAction, Target: node, Fingerprint: n.generation, Args: input{"paths": mustJSON(paths), "expires_at": mustJSON(expires)}}
			card := map[string]any{"kind": "workspace-action", "target_kind": "working-folder-grant", "target_id": node, "title": title, "description": detail, "expires_at": expires,
				"workspace_action": map[string]any{"proposal_id": action.ID, "action": action.Action, "target_id": node, "node_name": name, "paths": paths, "reason": reason}}
			task := a.decisionTask(ctx, t, call, title, card)
			activity = id()
			insertDecision(ctx, t, p.UserID, call.Session, call.Turn, task, activity, detail, card, action, nil)
			receipt.save(ctx, t, activity)
		}
		var task, status string
		must(t.QueryRowContext(ctx, `SELECT task_id,coalesce(`+publicCardStatus+`,'needs-you') FROM decisions d WHERE user_id=$1 AND id=$2`, p.UserID, activity).Scan(&task, &status))
		result = map[string]string{"node_id": node, "task_id": task, "activity_id": activity, "status": status}
	})
	return result
}

// RPC is deliberately outside the account lock: the same socket may first
// deliver a heartbeat that needs the lock. Only the winner of the CAS sends.
func (a *app) applyFolderGrant(ctx context.Context, p actor, session, activity string, action workspaceAction, n *nodeConn) (string, bool) {
	var grant protocol.FolderGrant
	must(json.Unmarshal(mustJSON(action.Args), &grant))
	lang := userLanguage(ctx, a.db, p.UserID)
	result := localized(lang, "未能确认工作文件夹授权结果，请在设备详情核对。", "Folder access was not confirmed. Check the device details.")
	ok := false
	if deadline := time.Now().Add(10 * time.Second); grant.ExpiresAt.After(deadline) {
		grant.ExpiresAt = deadline
	}
	if time.Now().Before(grant.ExpiresAt) {
		m := n.folderRPC(ctx, protocol.Message{Type: protocol.GrantFolders, UserID: p.UserID, NodeID: action.Target, ConnectionID: n.generation, DecisionID: activity, Payload: mustJSON(grant)})
		var r protocol.FolderGrantResult
		if m.ConnectionID == n.generation && m.DecisionID == activity && json.Unmarshal(m.Payload, &r) == nil {
			if m.Status == "granted" && m.Error == "" && r.FailedPath == "" && len(r.Added) <= len(grant.Paths) && !slices.ContainsFunc(r.Added, func(path string) bool { return !slices.Contains(grant.Paths, path) }) {
				ok = true
				result = localized(lang, "工作文件夹已授权。", "Working folders authorized.")
				if len(r.Added) > 0 {
					result += localized(lang, "新增：", " Added:") + "\n" + strings.Join(r.Added, "\n")
				}
			} else if m.Error != "" {
				result = localized(lang, "未添加任何工作文件夹：", "No folders added: ")
				if slices.Contains(grant.Paths, r.FailedPath) {
					result += r.FailedPath + " · "
				}
				switch m.Error {
				case "not_directory":
					result += localized(lang, "目录不存在或不可访问。", "Folder missing or inaccessible.")
				case "symlink":
					result += localized(lang, "请使用真实目录路径。", "Use a real directory, not a symlink.")
				case "expired":
					result = localized(lang, "授权已过期。", "Folder approval expired.")
				case "limit":
					result += localized(lang, "已达到授权数量上限。", "Folder limit reached.")
				case "persist":
					result += localized(lang, "设备无法保存授权。", "Could not save access on the device.")
				default:
					result += localized(lang, "目录受保护或与已有授权重叠。", "Protected folder or overlapping grant.")
				}
			}
		}
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		workspaceResult(ctx, t, p.UserID, session, result)
		exec(ctx, t, `UPDATE task_cards SET result_summary=$3,available_at=clock_timestamp() WHERE user_id=$1 AND reply_to_card_id=$2 AND status='pending'`, p.UserID, activity, result)
	})
	return result, !ok
}

func (n *nodeConn) folderRPC(ctx context.Context, m protocol.Message) protocol.Message {
	defer func() {
		if v := recover(); v != nil {
			if _, ok := v.(apiError); !ok {
				panic(v)
			}
		}
	}()
	return n.deviceRPC(ctx, m, 10*time.Second, "FOLDER_GRANT")
}

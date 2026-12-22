package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func recommendNodeOptions(nodes []questionOption, memory, description string) []questionOption {
	memory = strings.ToLower(memory)
	description = strings.ToLower(description)
	anyDevice := false
	for i := range nodes {
		n := &nodes[i]
		if n.ID == "cloud" || n.Online == nil || !*n.Online || n.AgentCount == nil || *n.AgentCount == 0 {
			continue
		}
		name := strings.ToLower(n.Label)
		id := strings.ToLower(n.ID)
		if strings.Contains(memory, name) || strings.Contains(memory, id) || (n.OriginalName != "" && strings.Contains(memory, strings.ToLower(n.OriginalName))) {
			n.Recommended = true
			n.Reason = "默认派派艾拉的记忆中记录了该设备，且在线并已配置智能体"
			for _, keyword := range []string{"开发", "研发", "设计", "测试", "运维", "产品", "文档", "分析"} {
				if strings.Contains(description, keyword) && strings.Contains(memory, keyword) {
					n.Reason = "默认派派艾拉的记忆中的" + keyword + "用途与项目目标匹配，设备在线且已有智能体"
					break
				}
			}
			anyDevice = true
		}
	}
	for i := range nodes {
		if nodes[i].ID == "cloud" && !anyDevice {
			nodes[i].Recommended = true
			nodes[i].Reason = "暂无匹配的可用设备偏好，云电脑默认可用"
		}
	}
	sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Recommended && !nodes[j].Recommended })
	return nodes
}
func (a *app) recommendedNodes(ctx context.Context, q querier, p actor, description string) []questionOption {
	var nodes []questionOption
	must(json.Unmarshal(many(ctx, q, `SELECT n.id,COALESCE(NULLIF(n.alias, ''), n.name) AS label,n.name AS original_name,(n.online AND (n.device_type NOT IN ('ios','android') OR n.last_seen>now()-interval '90 seconds')) AS online,(SELECT count(*) FROM node_agents na WHERE na.user_id=n.user_id AND na.node_id=n.id AND na.enabled AND na.ready)::int AS agent_count FROM agent_nodes n WHERE n.user_id=$1 AND n.supports_agents AND n.device_type IN ('cloud','desktop','server') ORDER BY (n.id='cloud') DESC,n.name`, p.UserID), &nodes))
	var secretary string
	mustUnlessNoRows(q.QueryRowContext(ctx, "SELECT id FROM bots WHERE user_id=$1 AND kind='secretary' AND host_node_id IS NULL", p.UserID).Scan(&secretary))
	if secretary == "" {
		return recommendNodeOptions(nodes, "", description)
	}
	defer a.fileLocks.lock(p.UserID)()
	memory, err := os.ReadFile(filepath.Join(a.root, p.UserID, "bots", secretary, "MEMORY.md"))

	if err != nil && !os.IsNotExist(err) {
		must(err)
	}
	return recommendNodeOptions(nodes, string(memory), description)
}

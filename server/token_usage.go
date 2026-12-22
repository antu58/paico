package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/internal/region"
)

// Lock the active owner through commit: deletion either cleans this write or
// wins the lock and makes the SELECT empty. Never accept a device's owner,
// engine, display name or run ID from the wire.
const usageInsert = `WITH saved AS (
 INSERT INTO token_usage(user_id,source,run_id,subject_id,name_snapshot,engine,provider,model,input_tokens,output_tokens,seq,final)
 SELECT u.id,s.source,s.run_id,s.subject_id,s.name,s.engine,s.provider,s.model,$2,$3,$4,$5
 FROM users u JOIN (`

const usageCommit = `) s ON s.user_id=u.id WHERE u.id=$1 AND u.deleted_at IS NULL FOR SHARE OF u
 ON CONFLICT (user_id,source,run_id) DO UPDATE SET
 input_tokens=excluded.input_tokens,output_tokens=excluded.output_tokens,seq=excluded.seq,final=excluded.final
 WHERE token_usage.seq < excluded.seq AND token_usage.subject_id=excluded.subject_id
 RETURNING user_id)
 INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
 SELECT 'token_usage.updated',user_id,'token_usage',user_id,'{}' FROM saved`

func (a *app) validUsage(s *protocol.WorkerUsage) bool {
	return s != nil && s.Seq > 0 && s.Input >= 0 && s.Output >= 0 && s.Input+s.Output > 0 && s.Input+s.Output < 1<<53 &&
		(s.Model == "" || protocol.ValidAgentModelID(s.Model) && a.cloudPublicText(s.Model, true))
}

func (a *app) chatTokenUsage(w http.ResponseWriter, r *http.Request) {
	a.requireRuntimeCredential(r)
	i := readInputLimit(w, r, 2048)
	var s protocol.WorkerUsage
	require(json.Unmarshal(i["usage"], &s) == nil && a.validUsage(&s), 400, "invalid usage")
	engine, provider := i.str("engine"), i.str("provider")
	require((engine == "pi" || engine == "agy") && protocol.ValidAgentModelID(provider) && a.cloudPublicText(provider, false), 400, "invalid engine")
	const chat = `SELECT user_id,'chat' AS source,$6::text AS run_id,id AS subject_id,name,$7::text AS engine,$8::text AS provider,$9::text AS model FROM bots WHERE user_id=$1 AND id=$10`
	exec(r.Context(), a.db, usageInsert+chat+usageCommit, safeID(i.str("user_id")), s.Input, s.Output, s.Seq, s.Final, safeID(i.str("run_id")), engine, provider, s.Model, safeID(i.str("bot_id")))
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) workerTokenUsage(ctx context.Context, user, node, connection, worker string, s *protocol.WorkerUsage) {
	if !validID.MatchString(worker) || !a.validUsage(s) || s.ResumeIndex < 0 {
		return
	}
	const device = `SELECT w.user_id,'worker' AS source,w.id||':'||$6::int AS run_id,n.id AS subject_id,
	 coalesce(nullif(n.alias,''),n.name) AS name,w.engine,'' AS provider,coalesce(nullif($7,''),w.model) AS model
	 FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
	 WHERE (w.user_id,n.id,n.connection_id,w.id)=($1,$8,$9,$10) AND jsonb_array_length(w.resume_history)=$6 AND w.status IN ('running','canceled')`
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	// Accounting failure must not disconnect the device or discard its result.
	_, _ = a.db.ExecContext(ctx, usageInsert+device+usageCommit, user, s.Input, s.Output, s.Seq, s.Final, s.ResumeIndex, s.Model, node, connection, worker)
}

type usageModel struct {
	Series string `json:"series"`
	Model  string `json:"model"`
	Total  int64  `json:"total_tokens"`
}

type usageGroup struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Total  int64        `json:"total_tokens"`
	Models []usageModel `json:"models"`
}

func usageSeries(model, fallback string) string {
	model = strings.ToLower(model)
	for _, series := range []string{"GPT", "Claude", "Gemini", "DeepSeek", "Kimi", "Grok", "Qwen"} {
		if strings.Contains(model, strings.ToLower(series)) {
			return series
		}
	}
	if name := externalAgentNames[fallback]; name != "" {
		return name
	}
	return fallback
}

func (a *app) tokenUsage(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	q := r.URL.Query()
	days := map[string]int{"1": 1, "7": 7, "30": 30}[q.Get("days")]
	require(days > 0, 400, "invalid usage period")
	var zone *time.Location
	if q.Has("tz") {
		var ok bool
		zone, ok = region.Zone(q.Get("tz"))
		require(ok, 400, "invalid usage period")
	} else {
		zone = userZone(r.Context(), a.db, who(r).UserID)
	}
	now := time.Now().In(zone)
	start := time.Date(now.Year(), now.Month(), now.Day()+1-days, 0, 0, 0, 0, zone)
	rows, err := a.db.QueryContext(r.Context(), `WITH groups AS (
	 SELECT source,subject_id,model,coalesce(nullif(provider,''),engine) AS vendor,
	 first_value(name_snapshot) OVER (PARTITION BY source,subject_id ORDER BY occurred_at DESC) AS name,input_tokens,output_tokens
	 FROM token_usage WHERE user_id=$1 AND occurred_at >= $2 AND occurred_at < $3)
	 SELECT source,subject_id,name,model,min(vendor),sum(input_tokens),sum(output_tokens)
	 FROM groups GROUP BY source,subject_id,name,model,CASE WHEN model='' THEN vendor END
	 ORDER BY source,name,subject_id,sum(input_tokens+output_tokens) DESC,model,min(vendor)`, who(r).UserID, start.UTC(), start.AddDate(0, 0, days).UTC())
	must(err)
	defer rows.Close()
	bots, nodes := []usageGroup{}, []usageGroup{}
	var input, output int64
	for rows.Next() {
		var source, id, name, model, vendor string
		var in, out int64
		must(rows.Scan(&source, &id, &name, &model, &vendor, &in, &out))
		groups := &bots
		if source == "worker" {
			groups = &nodes
		}
		if len(*groups) == 0 || (*groups)[len(*groups)-1].ID != id {
			*groups = append(*groups, usageGroup{ID: id, Name: name})
		}
		g := &(*groups)[len(*groups)-1]
		g.Total += in + out
		g.Models = append(g.Models, usageModel{usageSeries(model, vendor), model, in + out})
		input += in
		output += out
	}
	must(rows.Err())
	result := map[string]any{"bots": bots, "nodes": nodes}
	if input+output > 0 {
		result["input_tokens"], result["output_tokens"], result["total_tokens"] = input, output, input+output
	}
	jsonOut(w, 200, result)
}

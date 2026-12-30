package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/internal/region"
)

var dispatchCodes = map[string]string{
	"model_unavailable": "model_unavailable", "thinking_unsupported": "thinking_unsupported", "permission_unavailable": "permission_unavailable", "override_unsupported": "override_unsupported",
	"image_unavailable": "image_unavailable",
	"node_offline":      "device_offline", "device offline": "device_offline", "device reconnecting": "device_offline",
	"update_required": "device_update_required", "updating": "device_updating", "device updating": "device_updating",
	"update the device for native execution": "device_update_required", "update the device to use secrets": "device_update_required",
	"agent is unavailable": "agent_unhealthy", "cloud_agent_setup_required": "cloud_provider_unavailable",
	"absolute execution directory required": "invalid_directory", "invalid_directory": "invalid_directory",
}

// Only Host projects a select_node choice. Never return the raw route or diagnostics.
func modelDispatchError(w http.ResponseWriter) {
	v := recover()
	if v == nil {
		return
	}
	switch e := v.(type) {
	case executionRouteError:
		if e.failure != nil {
			jsonOut(w, 409, e.failure)
			return
		}
	case apiError:
		key, _, _ := strings.Cut(strings.ToLower(e.message), ":")
		if code := dispatchCodes[key]; code != "" {
			jsonOut(w, e.status, protocol.ExecutionFailure(code, 0, region.Language(w.Header().Get("Content-Language")) == region.English))
			return
		}
	}
	panic(v)
}

// Diagnose a rejected route only. Never use probe details to override the
// live generation, account, or engine readiness checks that rejected it.
func dispatchFailure(ctx context.Context, q querier, user string, route executionRoute) *protocol.WorkerFailure {
	lang := userLanguage(ctx, q, user)
	en := lang == region.English
	code := dispatchCodes[route.Status]
	if code != "" {
		return protocol.ExecutionFailure(code, 0, en)
	}
	if route.Status != "agent_unavailable" {
		return nil // A choice between devices is not an engine fault.
	}
	if route.NodeID == "cloud" {
		return protocol.ExecutionFailure("cloud_provider_unavailable", 0, en)
	}
	if route.NodeID == "" {
		return protocol.ExecutionFailure("device_unavailable", 0, en)
	}
	if len(route.Candidates) > 1 && route.Engine == "" {
		return protocol.ExecutionFailure("agent_selection_required", 0, en)
	}
	// With no default, diagnose an installed tool before an absent one.
	var raw []byte
	var enabled bool
	must(q.QueryRowContext(ctx, `SELECT coalesce(p,'{}'),coalesce(a.enabled,false) FROM agent_nodes n
		LEFT JOIN LATERAL jsonb_array_elements(n.agent_probes) p ON ($3='' OR p->>'engine'=$3)
		LEFT JOIN node_agents a ON (a.user_id,a.node_id,a.engine)=(n.user_id,n.id,p->>'engine')
		WHERE n.user_id=$1 AND n.id=$2 ORDER BY p->>'found' DESC,p->>'available' DESC,a.enabled DESC NULLS LAST,p->>'engine' LIMIT 1`, user, route.NodeID, route.Engine).Scan(&raw, &enabled))
	var probe protocol.AgentProbeStatus
	must(json.Unmarshal(raw, &probe))
	p := cleanAgentProbe(probe)
	switch p.Status {
	case "not_installed":
		code = "agent_not_installed"
	case "needs_login":
		code = "agent_not_logged_in"
	case "update_required":
		code = "agent_update_required"
	default:
		code = "agent_unhealthy"
		if p.Available && !enabled {
			code = "agent_disabled"
		}
	}
	f := protocol.ExecutionFailure(code, 0, en)
	if p.Found || route.Engine != "" {
		f.Engine = firstConfigured(route.Engine, p.Engine)
	}
	if code == "agent_unhealthy" {
		if reason := map[string]string{
			"self_test":   localized(lang, "执行工具自检失败。", "The execution tool failed its self-test."),
			"auth_check":  localized(lang, "无法核实执行工具的登录状态。", "Could not verify the tool's sign-in status."),
			"checking":    localized(lang, "执行工具仍在体检。", "The execution tool is still being checked."),
			"unsupported": localized(lang, "当前系统不支持该执行工具。", "This system does not support the tool."),
		}[p.Reason]; reason != "" {
			f.Reason = reason
		}
	}
	return f
}

// Rebuild public fields at ingress. The adapter can report a bounded exit
// code or a short blocked conclusion, never policy or arbitrary advice.
func terminalFailure(m protocol.Message, summary, lang string) *protocol.WorkerFailure {
	en := region.Language(lang) == region.English
	if m.Status == "canceled" || m.Failure != nil {
		var f *protocol.WorkerFailure
		switch {
		case m.Status == "canceled":
			exit := 0
			if m.Failure != nil {
				exit = m.Failure.ExitCode
			}
			f = protocol.ExecutionFailure("execution_canceled", exit, en)
		case m.Failure.Code == protocol.DeviceBlocked:
			f = protocol.BlockedFailure(m.Failure.Reason, en)
		default:
			f = protocol.ExecutionFailure(m.Failure.Code, m.Failure.ExitCode, en)
		}
		if m.Failure != nil && m.Failure.Diagnostics != nil {
			f.WithDiagnostics(*m.Failure.Diagnostics)
		}
		return f
	}
	f := protocol.LegacyFailure(summary, en)
	if m.Status == "succeeded" && protocol.SafeFailureConclusion(summary) {
		f.Reason = deviceFailure(lang, summary)
	}
	return f
}

// Internal transitions already have an owner-safe, localized reason.
// Source is assigned after validating the connection, never copied from a node.
// Older failures lack this fact and are deliberately left unattributed.
type recordedFailure struct {
	*protocol.WorkerFailure
	Source     string `json:"source"`
	Conclusion bool   `json:"conclusion,omitempty"`
}

func storedFailure(f *protocol.WorkerFailure, source string) string {
	return string(mustJSON(recordedFailure{WorkerFailure: f, Source: source}))
}

func workerFailureJSON(code, reason, lang string) string {
	f := protocol.ExecutionFailure(code, 0, lang == region.English)
	f.Reason = reason
	stage := "cancel"
	if code == "device_offline" {
		stage = "delivery"
	}
	return storedFailure(f.WithDiagnostics(protocol.WorkerDiagnostics{Stage: stage}), "dispatch")
}

// Scan single rows without translating a failure back through its display text.
func readWorkerFailure(raw []byte, status, summary string) *protocol.WorkerFailure {
	if len(raw) == 0 {
		return legacyWorkerFailure(status, summary)
	}
	var f protocol.WorkerFailure
	must(json.Unmarshal(raw, &f))
	return &f
}

// Lists and model inputs already have decoded fields. Keep the original
// object and project only the public reason wherever a short summary is due.
func workerResultText(row map[string]any, summary string) string {
	if f, ok := row["failure"].(map[string]any); ok {
		return f["reason"].(string)
	}
	delete(row, "failure")
	status, _ := row["status"].(string)
	if f := legacyWorkerFailure(status, summary); f != nil {
		row["failure"] = f
		return f.Reason
	}
	return summary
}

// Only rows written before workers.failure existed may encode facts in prose.
func legacyWorkerFailure(status, summary string) *protocol.WorkerFailure {
	if status == "canceled" {
		return protocol.ExecutionFailure("execution_canceled", 0, !containsHan(summary))
	}
	if status != "failed" {
		return nil
	}
	if reason, tail, ok := strings.Cut(summary, "\n["); ok {
		if code, _, ok := strings.Cut(tail, "] "); ok {
			if code == protocol.DeviceBlocked {
				return protocol.BlockedFailure(reason, !containsHan(summary))
			}
			return protocol.ExecutionFailure(code, protocol.WorkerExitCode(summary), !containsHan(summary))
		}
	}
	return protocol.LegacyFailure(summary, !containsHan(summary))
}

// Only committed transitions are logged. Never interpolate a device-provided
// log, path, report, model, display reason or unvalidated diagnostic.
func logWorkerTerminal(ctx context.Context, t *sql.Tx, user, worker, status string, reportUnavailable bool) {
	if !validID.MatchString(worker) {
		return
	}
	var epoch, attempt int64
	var raw []byte
	must(t.QueryRowContext(ctx, `SELECT coalesce(task_epoch,0),jsonb_array_length(resume_history)+1,failure FROM workers WHERE user_id=$1 AND id=$2`, user, worker).Scan(&epoch, &attempt, &raw))
	var f protocol.WorkerFailure
	d := protocol.WorkerDiagnostics{Stage: "delivery", Reason: status}
	if reportUnavailable {
		d.Stage, d.Reason = "report", "report_failed"
	}
	if len(raw) > 0 && json.Unmarshal(raw, &f) == nil {
		safe := protocol.ExecutionFailure(f.Code, f.ExitCode, false)
		if f.Code == protocol.DeviceBlocked {
			safe.Code = f.Code
		}
		if f.Diagnostics != nil {
			d = *safe.WithDiagnostics(*f.Diagnostics).Diagnostics
		} else {
			d.Reason = safe.Code
		}
	}
	processExit := "none"
	if d.ProcessExitCode != nil {
		processExit = strconv.Itoa(*d.ProcessExitCode)
	}
	onTransactionCommit(t, func() {
		log.Printf("event=worker_terminal worker_id=%s attempt=%d epoch=%d status=%s stage=%s reason=%s exit_code=%d signal=%s process_exit_code=%s terminal_frame_seen=%t summary_present=%t report_present=%t report_unavailable=%t elapsed_ms=%d stdout_bytes=%d stderr_bytes=%d",
			worker, attempt, epoch, status, d.Stage, d.Reason, f.ExitCode, d.Signal, processExit, d.TerminalFrameSeen, d.SummaryPresent, d.ReportPresent, reportUnavailable, d.ElapsedMS, d.StdoutBytes, d.StderrBytes)
	})
}

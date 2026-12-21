package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const codexResetTimeout = 20 * time.Second

var errCodexResetUnavailable = errors.New("CODEX_RESET_UNAVAILABLE")
var errCodexResetTimeout = errors.New("CODEX_RESET_TIMEOUT")

type codexRPC struct {
	in     *json.Encoder
	out    *bufio.Scanner
	nextID int
}

func (c *codexRPC) call(method string, params any, result any) error {
	c.nextID++
	if err := c.in.Encode(map[string]any{"jsonrpc": "2.0", "id": c.nextID, "method": method, "params": params}); err != nil {
		return errCodexResetUnavailable
	}
	for c.out.Scan() {
		var frame struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if json.Unmarshal(c.out.Bytes(), &frame) != nil || frame.ID != c.nextID {
			continue
		}
		if len(frame.Error) > 0 && string(frame.Error) != "null" || len(frame.Result) == 0 || string(frame.Result) == "null" || json.Unmarshal(frame.Result, result) != nil {
			return errCodexResetUnavailable
		}
		return nil
	}
	return errCodexResetUnavailable
}

// Use the same installed CLI and inherited account/proxy environment as the
// node's agent probe. Only the allowlisted account methods run, never a task
// or arbitrary command supplied by a remote client.
func codexResetCredits(ctx context.Context, c config, request *protocol.CodexResetCreditRequest) (*protocol.CodexResetCreditResult, error) {
	return codexAccountRead(ctx, c, request, false, codexResetTimeout)
}

func codexAccountRead(ctx context.Context, c config, request *protocol.CodexResetCreditRequest, background bool, timeout time.Duration) (result *protocol.CodexResetCreditResult, resultErr error) {
	var e engine
	var ok bool
	if c.toolbox != nil {
		var release func()
		e, release, ok = c.toolbox.acquire("codex")
		if ok {
			defer release()
		}
	} else {
		e, ok = resolveExecutionEngine(c, "codex")
	}
	if !ok || background && request != nil {
		return nil, errCodexResetUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() {
		if resultErr != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			resultErr = errCodexResetTimeout
		}
	}()
	cmd := exec.CommandContext(ctx, e.Executable, e.commandArgs([]string{"app-server", "--listen", "stdio://"})...)
	if e.managed != "" {
		cmd.Env = managedEnv(e)
	}
	configureProcess(cmd)
	cmd.WaitDelay = time.Second
	cmd.Stderr = io.Discard
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, errCodexResetUnavailable
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, errCodexResetUnavailable
	}
	if err = cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return nil, errCodexResetUnavailable
	}
	stopClose := context.AfterFunc(ctx, func() { _ = stdin.Close(); _ = stdout.Close() })
	defer stopClose()
	defer func() {
		// EOF asks the app-server to stop. Bound even a server ignoring EOF
		// and reap it on every exit path, including cancellation.
		stdin.Close()
		timer := time.AfterFunc(time.Second, func() { cancel(); _ = stdout.Close() })
		_, _ = io.Copy(io.Discard, stdout)
		_ = cmd.Wait()
		timer.Stop()
	}()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	rpc := codexRPC{in: json.NewEncoder(stdin), out: scanner}
	var initialized json.RawMessage
	if err = rpc.call("initialize", map[string]any{"clientInfo": map[string]string{"name": "skiff", "version": "0.1.0"}, "capabilities": map[string]bool{"experimentalApi": true}}, &initialized); err != nil {
		return nil, err
	}
	if err = rpc.in.Encode(map[string]any{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}}); err != nil {
		return nil, errCodexResetUnavailable
	}
	result = &protocol.CodexResetCreditResult{}
	if request != nil {
		var consumed struct {
			Outcome string `json:"outcome"`
		}
		if err = rpc.call("account/rateLimitResetCredit/consume", map[string]any{"creditId": request.CreditID, "idempotencyKey": request.IdempotencyKey}, &consumed); err != nil {
			return nil, err
		}
		result.Outcome = consumed.Outcome
		switch result.Outcome {
		case "reset", "nothingToReset", "noCredit", "alreadyRedeemed":
		default:
			return nil, errCodexResetUnavailable
		}
	}
	var limits codexAccountRateLimits
	// Background reads never decode reset-card data, even from older CLIs.
	var target any = &limits
	if background {
		target = &limits.codexWindows
	}
	if err = rpc.call("account/rateLimits/read", map[string]bool{"excludeResetCreditDetails": background}, target); err != nil {
		// A confirmed redemption must not be reported as failed simply
		// because the subsequent read failed. Clients may retry the read.
		if request != nil {
			return result, nil
		}
		return nil, err
	}
	if !background {
		result.CodexResetCredits = limits.credits()
	}
	result.Quota = limits.quota(time.Now().UTC(), background)
	return result, nil
}

type codexAccountWindow struct {
	UsedPercent   *float64 `json:"usedPercent"`
	WindowMinutes int      `json:"windowDurationMins"`
	ResetsAt      int64    `json:"resetsAt"`
}
type codexAccountSnapshot struct {
	Primary   *codexAccountWindow `json:"primary"`
	Secondary *codexAccountWindow `json:"secondary"`
}
type codexWindows struct {
	RateLimits codexAccountSnapshot            `json:"rateLimits"`
	ByLimitID  map[string]codexAccountSnapshot `json:"rateLimitsByLimitId"`
}
type codexAccountRateLimits struct {
	codexWindows
	ResetCredits *struct {
		AvailableCount int `json:"availableCount"`
		Credits        []struct {
			ID          string  `json:"id"`
			Title       *string `json:"title"`
			Description *string `json:"description"`
			Status      string  `json:"status"`
			ResetType   string  `json:"resetType"`
			GrantedAt   int64   `json:"grantedAt"`
			ExpiresAt   *int64  `json:"expiresAt"`
		} `json:"credits"`
	} `json:"rateLimitResetCredits"`
}

func (r codexAccountRateLimits) credits() *protocol.CodexResetCredits {
	c := &protocol.CodexResetCredits{Credits: []protocol.CodexResetCredit{}}
	if r.ResetCredits == nil {
		return c
	}
	c.AvailableCount = max(0, r.ResetCredits.AvailableCount)
	if r.ResetCredits.Credits == nil {
		c.Credits = nil
	}
	for _, row := range r.ResetCredits.Credits {
		if len(c.Credits) >= 64 {
			break
		}
		if row.ID == "" || len(row.ID) > 512 {
			continue
		}
		title, desc := row.Title, row.Description
		if title != nil && len(*title) > 256 {
			title = nil
		}
		if desc != nil && len(*desc) > 512 {
			desc = nil
		}
		status, resetType := row.Status, row.ResetType
		switch status {
		case "available", "redeeming", "redeemed", "unknown":
		default:
			status = "unknown"
		}
		if resetType != "codexRateLimits" {
			resetType = "unknown"
		}
		c.Credits = append(c.Credits, protocol.CodexResetCredit{ID: row.ID, Title: title, Description: desc, Status: status, ResetType: resetType, GrantedAt: row.GrantedAt, ExpiresAt: row.ExpiresAt})
	}
	return c
}
func (r codexAccountRateLimits) quota(now time.Time, background bool) *protocol.AgentQuota {
	snapshot := r.RateLimits
	if s, ok := r.ByLimitID["codex"]; ok {
		snapshot = s
	}
	q := &protocol.AgentQuota{Scope: "user", UpdatedAt: &now}
	for _, w := range []*codexAccountWindow{snapshot.Primary, snapshot.Secondary} {
		if w == nil || w.UsedPercent == nil || !validPercent(*w.UsedPercent) || w.WindowMinutes <= 0 || w.WindowMinutes > 525600 || w.ResetsAt < 0 || w.ResetsAt > now.Add(366*24*time.Hour).Unix() {
			continue
		}
		if background && w.WindowMinutes != 300 && w.WindowMinutes != 10080 {
			continue
		}
		window := protocol.QuotaWindow{Name: windowName(w.WindowMinutes), UsedPercent: w.UsedPercent}
		if w.ResetsAt > 0 {
			reset := time.Unix(w.ResetsAt, 0).UTC()
			if !reset.After(now) {
				continue
			}
			window.ResetsAt = &reset
		}
		q.Windows = append(q.Windows, window)
	}
	if len(q.Windows) == 0 {
		return nil
	}
	return q
}

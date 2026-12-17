package main

import (
	"context"
	"time"
)

// The dispatch transaction notifies this watcher before socket delivery; it
// does not depend on the MCP caller receiving its HTTP response. There is
// exactly one deadline for the turn, not one per action. This is a cancellation
// source only: normal/failed/stopped writes all fence on active_turn_id.
func (a *app) watchDeviceHandoff(ctx context.Context, stop context.CancelFunc, first <-chan struct{}, p actor, session, turn string, generation int) {
	select {
	case <-ctx.Done():
		return
	case <-first:
	}
	timer := time.NewTimer(42 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		var pending bool
		err := a.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM decisions WHERE user_id=$1 AND session_id=$2 AND turn_id=$3 AND kind='agent-approval' AND status='pending' AND expires_at>clock_timestamp())`, p.UserID, session, turn).Scan(&pending)
		if ctx.Err() != nil {
			return
		}
		if err == nil && pending {
			// Preserve the original approval lease, not a fresh closing budget.
			timer.Reset(time.Second)
			continue
		}
		a.revokeTurnCalls(p.UserID, session, turn)
		stop()
		a.abortChatTurn(p, session, turn, generation)
		return
	}
}

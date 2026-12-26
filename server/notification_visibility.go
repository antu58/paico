package main

import (
	"encoding/json"
	"net/http"
)

// Only the current SSE generation may renew or release its short lease.
// idle_ms clips the last heartbeat at the actual 60-second activity boundary.
func (a *app) reportVisibility(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	i := readInputLimit(w, r, 2048)
	var seq, idle int64
	require(json.Unmarshal(i["seq"], &seq) == nil && seq > 0 && json.Unmarshal(i["idle_ms"], &idle) == nil && idle >= 0 && idle <= 60000, 400, "invalid visibility")
	session := i.str("visible_session_id")
	exec(r.Context(), a.db, `UPDATE notification_views v SET seq=$5,visible_session_id=nullif($6,''),
  typing_until=CASE WHEN $8 AND $6<>'' THEN clock_timestamp()+interval '6 seconds' END,
  valid_until=clock_timestamp()+least(30000,60000-$7::bigint)*interval '1 millisecond'
  WHERE user_id=$1 AND installation=$2 AND scene=$3 AND generation=$4 AND seq<$5 AND connected_until>now()
   AND ($6='' OR EXISTS (SELECT FROM bot_sessions WHERE user_id=$1 AND id=$6 AND deleting_at IS NULL))`,
		who(r).UserID, safeID(i.str("installation")), safeID(i.str("scene")), safeID(i.str("generation")), seq, session, idle, i.yes("typing"))
	w.WriteHeader(204)
}

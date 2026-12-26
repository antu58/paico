// Package health defines the anonymous, single-count wire format.
package health

import (
	"regexp"
	"strconv"
	"strings"
)

var wire = regexp.MustCompile(`^1\.(web|desktop|ios|android)\.[1-9][0-9]{0,9}\.[0-9a-f]{32}\.(fast|medium|slow|timeout|connected|disconnect|conflict|failure|stall|silent|crash|dispatch|compression)$`)

func Parse(body string, minute int64) (metric, nonce string, ok bool) {
	if len(body) > 80 || !wire.MatchString(body) {
		return
	}
	fields := strings.Split(body, ".")
	at, _ := strconv.ParseInt(fields[2], 10, 64)
	return fields[4], fields[3], at >= minute-1 && at <= minute+1
}

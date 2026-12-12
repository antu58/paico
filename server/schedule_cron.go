package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

// Five-field cron, using the conventional OR when both day-of-month and
// day-of-week are restricted. Weekday 7 is the same as 0 (Sunday).
type cronField struct {
	bits     uint64
	wildcard bool
}

func (f cronField) has(n int) bool { return f.bits&(uint64(1)<<n) != 0 }

type scheduleCron struct{ minute, hour, day, month, weekday cronField }

func parseCronField(raw string, low, high int) (cronField, error) {
	f := cronField{}
	invalid := fmt.Errorf("invalid cron field %q", raw)
	number := func(s string) (int, bool) {
		if s == "" || strings.Trim(s, "0123456789") != "" {
			return 0, false
		}
		n, err := strconv.Atoi(s)
		return n, err == nil
	}
	for _, part := range strings.Split(raw, ",") {
		base, stepText, stepped := strings.Cut(part, "/")
		step := 1
		if stepped {
			var ok bool
			step, ok = number(stepText)
			if !ok || step < 1 || step > high-low+1 {
				return f, invalid
			}
		}
		start, end := low, high
		if base == "*" {
			f.wildcard = true
		} else {
			a, b, ranged := strings.Cut(base, "-")
			var ok bool
			start, ok = number(a)
			if !ok {
				return f, invalid
			}
			end = start
			if ranged {
				end, ok = number(b)
				if !ok {
					return f, invalid
				}
			} else if stepped {
				end = high
			}
		}
		if start < low || end > high || start > end {
			return f, invalid
		}
		for n := start; n <= end; n += step {
			f.bits |= uint64(1) << n
		}
	}
	return f, nil
}

func parseScheduleCron(expr string) (scheduleCron, error) {
	var c scheduleCron
	fields := strings.Fields(expr)
	if len(fields) != 5 || len(expr) > 256 {
		return c, fmt.Errorf("cron must contain five fields")
	}
	parts := []*cronField{&c.minute, &c.hour, &c.day, &c.month, &c.weekday}
	ranges := [][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	for i, p := range parts {
		f, err := parseCronField(fields[i], ranges[i][0], ranges[i][1])
		if err != nil {
			return c, err
		}
		*p = f
	}
	if c.weekday.has(7) {
		c.weekday.bits |= 1
	}
	return c, nil
}
func (c scheduleCron) dateMatches(t time.Time) bool {
	dom, dow := c.day.has(t.Day()), c.weekday.has(int(t.Weekday()))
	if c.day.wildcard || c.weekday.wildcard {
		return c.month.has(int(t.Month())) && dom && dow
	}
	return c.month.has(int(t.Month())) && (dom || dow)
}

// Walk absolute minutes, so missing DST times never run and repeated
// wall-clock times are considered separately. Skip nonmatching dates only
// within the current fixed-offset segment; this also handles midnight shifts.
func (c scheduleCron) next(after time.Time, loc *time.Location) (time.Time, error) {
	end := after.AddDate(8, 0, 1) // Includes the longest possible leap-day gap.
	for t := after.Truncate(time.Minute).Add(time.Minute); !t.After(end); {
		local := t.In(loc)
		if c.dateMatches(local) {
			if c.hour.has(local.Hour()) && c.minute.has(local.Minute()) {
				return t.UTC(), nil
			}
			t = t.Add(time.Minute)
			continue
		}
		untilMidnight := time.Duration(24*60-local.Hour()*60-local.Minute()) * time.Minute
		next := t.Add(untilMidnight)
		_, transition := local.ZoneBounds()
		if !transition.IsZero() && transition.Before(next) {
			next = transition.Truncate(time.Minute)
			if !next.After(t) {
				next = t.Add(time.Minute)
			}
		}
		t = next
	}
	return time.Time{}, fmt.Errorf("cron has no future occurrence")
}

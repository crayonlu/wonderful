// Package wfschedule implements schedule.cron (issue 0403): durable cron rules,
// background job records and the goal state machine.
package wfschedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// TimingKind is the closed set of schedule timings.
type TimingKind string

const (
	TimingAt     TimingKind = "at"
	TimingEvery  TimingKind = "every"
	TimingCron   TimingKind = "cron"
	TimingDaily  TimingKind = "daily"
	TimingWeekly TimingKind = "weekly"
)

// Timing is one rule's schedule. Exactly the fields for Kind are used.
type Timing struct {
	Kind     TimingKind `json:"kind"`
	At       time.Time  `json:"at,omitempty"`
	EverySec int64      `json:"every_secs,omitempty"`
	Expr     string     `json:"expr,omitempty"`
	TZ       string     `json:"tz,omitempty"`
	Hour     int        `json:"hour,omitempty"`
	Minute   int        `json:"minute,omitempty"`
	Weekday  int        `json:"weekday,omitempty"` // 0=Sunday
}

// Validate checks the timing and the 60s floor.
func (t Timing) Validate() error {
	switch t.Kind {
	case TimingAt:
		if t.At.IsZero() {
			return invalid("at timing needs a timestamp")
		}
	case TimingEvery:
		if t.EverySec < 60 {
			return invalid("every interval must be >= 60s")
		}
	case TimingCron:
		if _, err := parseCron(t.Expr); err != nil {
			return err
		}
	case TimingDaily:
		if t.Hour < 0 || t.Hour > 23 || t.Minute < 0 || t.Minute > 59 {
			return invalid("daily time out of range")
		}
	case TimingWeekly:
		if t.Weekday < 0 || t.Weekday > 6 || t.Hour < 0 || t.Hour > 23 || t.Minute < 0 || t.Minute > 59 {
			return invalid("weekly time out of range")
		}
	default:
		return invalid("unknown timing kind " + string(t.Kind))
	}
	return nil
}

// Next returns the first fire time strictly after after, or the zero time.
func (t Timing) Next(after time.Time) time.Time {
	switch t.Kind {
	case TimingAt:
		if t.At.After(after) {
			return t.At
		}
	case TimingEvery:
		if t.EverySec < 60 {
			return time.Time{}
		}
		return after.Add(time.Duration(t.EverySec) * time.Second)
	case TimingDaily:
		loc := loadLoc(t.TZ)
		next := time.Date(after.In(loc).Year(), after.In(loc).Month(), after.In(loc).Day(),
			t.Hour, t.Minute, 0, 0, loc)
		if !next.After(after) {
			next = next.Add(24 * time.Hour)
		}
		return next
	case TimingWeekly:
		loc := loadLoc(t.TZ)
		next := time.Date(after.In(loc).Year(), after.In(loc).Month(), after.In(loc).Day(),
			t.Hour, t.Minute, 0, 0, loc)
		for int(next.Weekday()) != t.Weekday || !next.After(after) {
			next = next.Add(24 * time.Hour)
		}
		return next
	case TimingCron:
		return nextCron(t.Expr, loadLoc(t.TZ), after)
	}
	return time.Time{}
}

func loadLoc(tz string) *time.Location {
	if tz == "" {
		return time.UTC
	}
	if l, err := time.LoadLocation(tz); err == nil {
		return l
	}
	return time.UTC
}

// cronSpec is a parsed 5-field expression.
type cronSpec struct {
	minute, hour, dom, month, dow []int
}

func parseCron(expr string) (*cronSpec, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, invalid("cron needs 5 fields")
	}
	bounds := [][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 6}}
	out := &cronSpec{}
	for i, f := range fields {
		vals, err := parseField(f, bounds[i][0], bounds[i][1])
		if err != nil {
			return nil, err
		}
		switch i {
		case 0:
			out.minute = vals
		case 1:
			out.hour = vals
		case 2:
			out.dom = vals
		case 3:
			out.month = vals
		case 4:
			out.dow = vals
		}
	}
	return out, nil
}

func parseField(f string, lo, hi int) ([]int, error) {
	var out []int
	for _, part := range strings.Split(f, ",") {
		step := 1
		if i := strings.Index(part, "/"); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n <= 0 {
				return nil, invalid("bad cron step " + part)
			}
			step = n
			part = part[:i]
		}
		start, end := lo, hi
		switch {
		case part == "*":
		case strings.Contains(part, "-"):
			ab := strings.SplitN(part, "-", 2)
			var err error
			start, err = strconv.Atoi(ab[0])
			if err != nil {
				return nil, invalid("bad cron range " + part)
			}
			end, err = strconv.Atoi(ab[1])
			if err != nil {
				return nil, invalid("bad cron range " + part)
			}
		default:
			n, err := strconv.Atoi(part)
			if err != nil {
				return nil, invalid("bad cron value " + part)
			}
			start, end = n, n
		}
		if start < lo || end > hi || start > end {
			return nil, invalid(fmt.Sprintf("cron value %s out of %d..%d", part, lo, hi))
		}
		for v := start; v <= end; v += step {
			out = append(out, v)
		}
	}
	return out, nil
}

func nextCron(expr string, loc *time.Location, after time.Time) time.Time {
	spec, err := parseCron(expr)
	if err != nil {
		return time.Time{}
	}
	t := after.In(loc).Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < 366*24*60; i++ {
		if contains(spec.month, int(t.Month())) && contains(spec.dom, t.Day()) &&
			contains(spec.dow, int(t.Weekday())) && contains(spec.hour, t.Hour()) &&
			contains(spec.minute, t.Minute()) {
			return t
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}
}

func contains(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func invalid(msg string) error {
	return &wfcore.WFError{Code: wfcore.WF5301, Op: "schedule", Msg: msg}
}

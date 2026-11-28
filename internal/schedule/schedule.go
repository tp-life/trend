// Package schedule calculates next collection timestamps for sources supporting
// fixed intervals, daily fixed times, and 5-field cron expressions with
// timezone and optional active-window constraints.
package schedule

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	TypeInterval   = "interval"
	TypeCron       = "cron"
	TypeDailyTimes = "daily_times"

	DefaultTimezone = "Asia/Shanghai"
)

// Spec describes when a source should be collected.
type Spec struct {
	Type            string   `json:"schedule_type"`
	IntervalSeconds int      `json:"schedule_seconds"`
	CronExpr        string   `json:"schedule_cron"`
	DailyTimes      []string `json:"schedule_times"`
	Timezone        string   `json:"schedule_timezone"`
	WindowStart     string   `json:"active_window_start"`
	WindowEnd       string   `json:"active_window_end"`
}

// Normalize fills defaults without mutating the caller's slice.
func (s Spec) Normalize() Spec {
	out := s
	out.Type = strings.TrimSpace(strings.ToLower(out.Type))
	if out.Type == "" {
		out.Type = TypeInterval
	}
	out.CronExpr = strings.TrimSpace(out.CronExpr)
	out.Timezone = strings.TrimSpace(out.Timezone)
	if out.Timezone == "" {
		out.Timezone = DefaultTimezone
	}
	out.WindowStart = strings.TrimSpace(out.WindowStart)
	out.WindowEnd = strings.TrimSpace(out.WindowEnd)
	if len(s.DailyTimes) > 0 {
		seen := make(map[string]bool, len(s.DailyTimes))
		clean := make([]string, 0, len(s.DailyTimes))
		for _, t := range s.DailyTimes {
			t = strings.TrimSpace(t)
			if t != "" && !seen[t] {
				seen[t] = true
				clean = append(clean, t)
			}
		}
		sort.Strings(clean)
		out.DailyTimes = clean
	}
	return out
}

// Validate checks every configured field of the schedule specification.
func (s Spec) Validate() error {
	s = s.Normalize()
	if _, err := time.LoadLocation(s.Timezone); err != nil {
		return fmt.Errorf("invalid schedule_timezone %q: %w", s.Timezone, err)
	}
	if (s.WindowStart == "") != (s.WindowEnd == "") {
		return fmt.Errorf("active_window_start and active_window_end must both be set or both be empty")
	}
	if s.WindowStart != "" {
		ws, err := parseHHMM(s.WindowStart)
		if err != nil {
			return fmt.Errorf("invalid active_window_start: %w", err)
		}
		we, err := parseHHMM(s.WindowEnd)
		if err != nil {
			return fmt.Errorf("invalid active_window_end: %w", err)
		}
		if ws == we {
			return fmt.Errorf("active_window_start and active_window_end must differ")
		}
	}
	switch s.Type {
	case TypeInterval:
		if s.IntervalSeconds < 60 {
			return fmt.Errorf("schedule_seconds must be at least 60")
		}
	case TypeDailyTimes:
		if len(s.DailyTimes) == 0 {
			return fmt.Errorf("schedule_times must contain at least one HH:MM entry")
		}
		for _, t := range s.DailyTimes {
			if _, err := parseHHMM(t); err != nil {
				return fmt.Errorf("invalid schedule_times entry %q: %w", t, err)
			}
		}
	case TypeCron:
		if _, err := parseCron(s.CronExpr); err != nil {
			return fmt.Errorf("invalid schedule_cron: %w", err)
		}
	default:
		return fmt.Errorf("unknown schedule_type %q (expected interval, daily_times, or cron)", s.Type)
	}
	return nil
}

// NextRun computes the next UTC run time strictly after from.
func (s Spec) NextRun(from time.Time) (time.Time, error) {
	s = s.Normalize()
	if err := s.Validate(); err != nil {
		return time.Time{}, err
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return time.Time{}, err
	}
	localFrom := from.In(loc)

	var win *window
	if s.WindowStart != "" && s.WindowEnd != "" {
		ws, _ := parseHHMM(s.WindowStart)
		we, _ := parseHHMM(s.WindowEnd)
		win = &window{startMin: ws, endMin: we}
	}

	switch s.Type {
	case TypeInterval:
		candidate := localFrom.Add(time.Duration(s.IntervalSeconds) * time.Second)
		if win != nil && !win.contains(candidate) {
			candidate = win.nextStartAfter(candidate)
		}
		return candidate.UTC(), nil

	case TypeDailyTimes:
		mins := make([]int, 0, len(s.DailyTimes))
		for _, t := range s.DailyTimes {
			m, _ := parseHHMM(t)
			mins = append(mins, m)
		}
		sort.Ints(mins)
		baseDay := time.Date(localFrom.Year(), localFrom.Month(), localFrom.Day(), 0, 0, 0, 0, loc)
		for dayOffset := 0; dayOffset <= 8; dayOffset++ {
			day := baseDay.AddDate(0, 0, dayOffset)
			for _, m := range mins {
				cand := time.Date(day.Year(), day.Month(), day.Day(), m/60, m%60, 0, 0, loc)
				if !cand.After(localFrom) {
					continue
				}
				if win != nil && !win.contains(cand) {
					continue
				}
				return cand.UTC(), nil
			}
		}
		return time.Time{}, fmt.Errorf("no daily_times slot matches active window %s-%s", s.WindowStart, s.WindowEnd)

	case TypeCron:
		expr, err := parseCron(s.CronExpr)
		if err != nil {
			return time.Time{}, err
		}
		// Start at the next whole minute strictly after localFrom.
		cand := localFrom.Truncate(time.Minute).Add(time.Minute)
		limit := cand.AddDate(4, 0, 0)
		for cand.Before(limit) {
			if !expr.months[int(cand.Month())] {
				cand = time.Date(cand.Year(), cand.Month()+1, 1, 0, 0, 0, 0, loc)
				continue
			}
			if !expr.dayMatches(cand) {
				cand = time.Date(cand.Year(), cand.Month(), cand.Day()+1, 0, 0, 0, 0, loc)
				continue
			}
			if !expr.hours[cand.Hour()] {
				cand = time.Date(cand.Year(), cand.Month(), cand.Day(), cand.Hour()+1, 0, 0, 0, loc)
				continue
			}
			if !expr.minutes[cand.Minute()] {
				cand = cand.Add(time.Minute)
				continue
			}
			if win != nil && !win.contains(cand) {
				cand = win.nextStartAfter(cand)
				continue
			}
			return cand.UTC(), nil
		}
		return time.Time{}, fmt.Errorf("cron expression %q produced no run within 4 years", s.CronExpr)
	default:
		return time.Time{}, fmt.Errorf("unknown schedule_type %q", s.Type)
	}
}

// Describe returns a concise human-readable Chinese description of the schedule.
func (s Spec) Describe() string {
	s = s.Normalize()
	var base string
	switch s.Type {
	case TypeDailyTimes:
		base = fmt.Sprintf("每日定点 %s (%s)", strings.Join(s.DailyTimes, ", "), s.Timezone)
	case TypeCron:
		base = fmt.Sprintf("Cron %s (%s)", s.CronExpr, s.Timezone)
	default:
		secs := s.IntervalSeconds
		if secs < 60 {
			secs = 60
		}
		switch {
		case secs < 3600:
			base = fmt.Sprintf("每 %d 分钟", secs/60)
		case secs%3600 == 0 && secs < 86400:
			base = fmt.Sprintf("每 %d 小时", secs/3600)
		case secs%86400 == 0:
			base = fmt.Sprintf("每 %d 天", secs/86400)
		default:
			base = fmt.Sprintf("每 %.1f 小时", float64(secs)/3600)
		}
	}
	if s.WindowStart != "" && s.WindowEnd != "" {
		base += fmt.Sprintf(" · 时段 %s-%s", s.WindowStart, s.WindowEnd)
	}
	return base
}

type window struct {
	startMin int
	endMin   int
}

func (w window) contains(t time.Time) bool {
	m := t.Hour()*60 + t.Minute()
	if w.startMin < w.endMin {
		return m >= w.startMin && m <= w.endMin
	}
	// Overnight window, e.g. 22:00 - 06:00.
	return m >= w.startMin || m <= w.endMin
}

func (w window) nextStartAfter(t time.Time) time.Time {
	loc := t.Location()
	todayStart := time.Date(t.Year(), t.Month(), t.Day(), w.startMin/60, w.startMin%60, 0, 0, loc)
	if todayStart.After(t) {
		return todayStart
	}
	return todayStart.AddDate(0, 0, 1)
}

func parseHHMM(v string) (int, error) {
	parts := strings.Split(strings.TrimSpace(v), ":")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 {
		return 0, fmt.Errorf("expected HH:MM format")
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil || h < 0 || h > 23 {
		return 0, fmt.Errorf("hour must be 00..23")
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 0 || m > 59 {
		return 0, fmt.Errorf("minute must be 00..59")
	}
	return h*60 + m, nil
}

type cronExpr struct {
	minutes  [60]bool
	hours    [24]bool
	dom      [32]bool
	months   [13]bool
	dow      [7]bool
	domWild  bool
	dowWild  bool
}

func (c *cronExpr) dayMatches(t time.Time) bool {
	domMatch := c.dom[t.Day()]
	dowMatch := c.dow[int(t.Weekday())]
	if c.domWild && c.dowWild {
		return true
	}
	if c.domWild {
		return dowMatch
	}
	if c.dowWild {
		return domMatch
	}
	// Standard cron OR semantics when both DOM and DOW are restricted.
	return domMatch || dowMatch
}

func parseCron(expr string) (*cronExpr, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("expected 5 fields (minute hour day month weekday), got %d", len(fields))
	}
	var out cronExpr
	mins, _, err := parseCronField(fields[0], 0, 59, false)
	if err != nil {
		return nil, fmt.Errorf("minute field: %w", err)
	}
	for v := range mins {
		out.minutes[v] = true
	}
	hrs, _, err := parseCronField(fields[1], 0, 23, false)
	if err != nil {
		return nil, fmt.Errorf("hour field: %w", err)
	}
	for v := range hrs {
		out.hours[v] = true
	}
	doms, domWild, err := parseCronField(fields[2], 1, 31, false)
	if err != nil {
		return nil, fmt.Errorf("day-of-month field: %w", err)
	}
	for v := range doms {
		out.dom[v] = true
	}
	out.domWild = domWild

	months, _, err := parseCronField(fields[3], 1, 12, false)
	if err != nil {
		return nil, fmt.Errorf("month field: %w", err)
	}
	for v := range months {
		out.months[v] = true
	}
	dows, dowWild, err := parseCronField(fields[4], 0, 7, true)
	if err != nil {
		return nil, fmt.Errorf("day-of-week field: %w", err)
	}
	for v := range dows {
		if v == 7 {
			out.dow[0] = true
		} else {
			out.dow[v] = true
		}
	}
	out.dowWild = dowWild
	return &out, nil
}

func parseCronField(field string, min, max int, isDOW bool) (map[int]bool, bool, error) {
	field = strings.TrimSpace(field)
	if field == "" {
		return nil, false, fmt.Errorf("empty field")
	}
	out := map[int]bool{}
	isWild := field == "*"
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, false, fmt.Errorf("empty list entry")
		}
		step := 1
		rangePart := part
		if idx := strings.Index(part, "/"); idx >= 0 {
			rangePart = part[:idx]
			s, err := strconv.Atoi(part[idx+1:])
			if err != nil || s <= 0 {
				return nil, false, fmt.Errorf("invalid step %q", part)
			}
			step = s
		}
		var start, end int
		if rangePart == "*" {
			start, end = min, max
			if isDOW && max == 7 {
				end = 6
			}
		} else if dash := strings.Index(rangePart, "-"); dash >= 0 {
			a, err := strconv.Atoi(rangePart[:dash])
			if err != nil {
				return nil, false, fmt.Errorf("invalid range start %q", part)
			}
			b, err := strconv.Atoi(rangePart[dash+1:])
			if err != nil {
				return nil, false, fmt.Errorf("invalid range end %q", part)
			}
			if a < min || b > max || a > b {
				return nil, false, fmt.Errorf("range %d-%d out of bounds [%d,%d]", a, b, min, max)
			}
			start, end = a, b
		} else {
			v, err := strconv.Atoi(rangePart)
			if err != nil || v < min || v > max {
				return nil, false, fmt.Errorf("value %q out of bounds [%d,%d]", part, min, max)
			}
			start = v
			if strings.Contains(part, "/") {
				end = max
				if isDOW && max == 7 {
					end = 6
				}
			} else {
				end = v
			}
		}
		for v := start; v <= end; v += step {
			out[v] = true
		}
	}
	if len(out) == 0 {
		return nil, false, fmt.Errorf("field matched no values")
	}
	return out, isWild, nil
}

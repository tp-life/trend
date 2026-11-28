package schedule

import (
	"testing"
	"time"
)

func TestIntervalWithActiveWindow(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{
		Type:            TypeInterval,
		IntervalSeconds: 1800,
		Timezone:        "Asia/Shanghai",
		WindowStart:     "08:00",
		WindowEnd:       "22:00",
	}

	// Inside window: 10:00 -> 10:30
	from := time.Date(2026, 5, 1, 10, 0, 0, 0, shanghai)
	next, err := spec.NextRun(from)
	if err != nil {
		t.Fatalf("NextRun failed: %v", err)
	}
	want := time.Date(2026, 5, 1, 10, 30, 0, 0, shanghai).UTC()
	if !next.Equal(want) {
		t.Fatalf("got %v, want %v", next.In(shanghai), want.In(shanghai))
	}

	// Outside window: 21:45 + 30m = 22:15 -> clamped to next day 08:00
	late := time.Date(2026, 5, 1, 21, 45, 0, 0, shanghai)
	next, err = spec.NextRun(late)
	if err != nil {
		t.Fatalf("NextRun late failed: %v", err)
	}
	want = time.Date(2026, 5, 2, 8, 0, 0, 0, shanghai).UTC()
	if !next.Equal(want) {
		t.Fatalf("got %v, want %v", next.In(shanghai), want.In(shanghai))
	}
}

func TestDailyTimes(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	spec := Spec{
		Type:       TypeDailyTimes,
		DailyTimes: []string{"18:00", "08:00", "12:30"},
		Timezone:   "Asia/Shanghai",
	}
	// At 08:00 exactly, next must be 12:30
	from := time.Date(2026, 5, 1, 8, 0, 0, 0, shanghai)
	next, err := spec.NextRun(from)
	if err != nil {
		t.Fatalf("NextRun failed: %v", err)
	}
	want := time.Date(2026, 5, 1, 12, 30, 0, 0, shanghai).UTC()
	if !next.Equal(want) {
		t.Fatalf("got %v, want %v", next.In(shanghai), want.In(shanghai))
	}

	// At 19:00, next must be tomorrow 08:00
	evening := time.Date(2026, 5, 1, 19, 0, 0, 0, shanghai)
	next, err = spec.NextRun(evening)
	if err != nil {
		t.Fatalf("NextRun evening failed: %v", err)
	}
	want = time.Date(2026, 5, 2, 8, 0, 0, 0, shanghai).UTC()
	if !next.Equal(want) {
		t.Fatalf("got %v, want %v", next.In(shanghai), want.In(shanghai))
	}
}

func TestCronSchedule(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	spec := Spec{
		Type:     TypeCron,
		CronExpr: "*/30 9-18 * * 1-5",
		Timezone: "Asia/Shanghai",
	}
	// Friday 2026-05-01 18:35 -> next must be Monday 2026-05-04 09:00
	fri := time.Date(2026, 5, 1, 18, 35, 0, 0, shanghai)
	next, err := spec.NextRun(fri)
	if err != nil {
		t.Fatalf("NextRun failed: %v", err)
	}
	want := time.Date(2026, 5, 4, 9, 0, 0, 0, shanghai).UTC()
	if !next.Equal(want) {
		t.Fatalf("got %v, want %v", next.In(shanghai), want.In(shanghai))
	}
}

func TestValidateRejectsBadInputs(t *testing.T) {
	cases := []Spec{
		{Type: TypeInterval, IntervalSeconds: 10},
		{Type: TypeDailyTimes, DailyTimes: nil},
		{Type: TypeDailyTimes, DailyTimes: []string{"25:00"}},
		{Type: TypeCron, CronExpr: "* * *"},
		{Type: TypeInterval, IntervalSeconds: 300, WindowStart: "08:00"},
		{Type: TypeInterval, IntervalSeconds: 300, Timezone: "Mars/Olympus"},
	}
	for i, c := range cases {
		if err := c.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, c)
		}
	}
}

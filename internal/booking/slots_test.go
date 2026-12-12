package booking

import (
	"testing"
	"time"
)

var dhaka, _ = time.LoadLocation("Asia/Dhaka")

func clock(h, m int) time.Duration { return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute }

func baseSchedule() *Schedule {
	return &Schedule{
		Location: dhaka,
		Weekly: map[time.Weekday][]ClockSpan{
			time.Monday: {{clock(9, 0), clock(12, 0)}, {clock(14, 0), clock(17, 0)}},
		},
		Overrides:   map[string]DayOverride{},
		Interval:    30 * time.Minute,
		MinNotice:   2 * time.Hour,
		HorizonDays: 30,
	}
}

// 2026-12-14 is a Monday.
var now = time.Date(2026, 12, 12, 10, 0, 0, 0, dhaka)

func TestSlotsRespectWindowsAndDuration(t *testing.T) {
	s := baseSchedule()
	slots := s.Slots(2026, 12, 14, 60*time.Minute, now)
	// 09:00..11:00 (5 starts) + 14:00..16:00 (5 starts)
	if len(slots) != 10 {
		t.Fatalf("got %d slots, want 10: %v", len(slots), slots)
	}
	if got := slots[0].Start.In(dhaka).Format("15:04"); got != "09:00" {
		t.Errorf("first slot %s, want 09:00", got)
	}
	last := slots[len(slots)-1]
	if got := last.End.In(dhaka).Format("15:04"); got != "17:00" {
		t.Errorf("last slot must end at window end, got %s", got)
	}
}

func TestSlotsExcludeBusyBookings(t *testing.T) {
	s := baseSchedule()
	s.Busy = []Window{{
		Start: time.Date(2026, 12, 14, 10, 0, 0, 0, dhaka),
		End:   time.Date(2026, 12, 14, 11, 0, 0, 0, dhaka),
	}}
	for _, sl := range s.Slots(2026, 12, 14, 60*time.Minute, now) {
		if sl.Start.Before(s.Busy[0].End) && s.Busy[0].Start.Before(sl.End) {
			t.Fatalf("slot %v overlaps busy window", sl)
		}
	}
	// Back-to-back is allowed: 11:00 must still be offered ([) intervals).
	if !s.Bookable(time.Date(2026, 12, 14, 11, 0, 0, 0, dhaka), time.Hour, now) {
		t.Fatal("11:00 should be bookable right after a 10:00-11:00 booking")
	}
	if s.Bookable(time.Date(2026, 12, 14, 9, 30, 0, 0, dhaka), time.Hour, now) {
		t.Fatal("09:30-10:30 overlaps the busy window and must be rejected")
	}
}

func TestSlotsHonourOverridesNoticeAndHorizon(t *testing.T) {
	s := baseSchedule()
	s.Overrides["2026-12-14"] = DayOverride{Unavailable: true}
	if n := len(s.Slots(2026, 12, 14, time.Hour, now)); n != 0 {
		t.Fatalf("day off must have no slots, got %d", n)
	}

	s = baseSchedule()
	s.Overrides["2026-12-14"] = DayOverride{Hours: ClockSpan{clock(18, 0), clock(20, 0)}}
	slots := s.Slots(2026, 12, 14, time.Hour, now)
	if len(slots) != 3 || slots[0].Start.In(dhaka).Hour() != 18 {
		t.Fatalf("custom hours not applied: %v", slots)
	}

	// Minimum notice: "now" is Monday 09:45, notice 2h → first start 12:00 is outside window → afternoon only.
	s = baseSchedule()
	monday := time.Date(2026, 12, 14, 9, 45, 0, 0, dhaka)
	slots = s.Slots(2026, 12, 14, time.Hour, monday)
	if len(slots) == 0 || slots[0].Start.In(dhaka).Hour() != 14 {
		t.Fatalf("min notice not respected: %v", slots)
	}

	// Horizon: 30 days.
	far := now.AddDate(0, 0, 45)
	for far.Weekday() != time.Monday {
		far = far.AddDate(0, 0, 1)
	}
	if n := len(s.Slots(far.Year(), far.Month(), far.Day(), time.Hour, now)); n != 0 {
		t.Fatalf("dates beyond the horizon must have no slots, got %d", n)
	}
}

func TestSlotsNotOnGridAreRejected(t *testing.T) {
	s := baseSchedule()
	if s.Bookable(time.Date(2026, 12, 14, 9, 10, 0, 0, dhaka), time.Hour, now) {
		t.Fatal("09:10 is not on the 30-minute grid")
	}
	if s.Bookable(time.Date(2026, 12, 14, 11, 30, 0, 0, dhaka), time.Hour, now) {
		t.Fatal("11:30-12:30 exceeds the morning window")
	}
}

func TestStateMachine(t *testing.T) {
	cases := []struct {
		from, to Status
		actor    Actor
		want     bool
	}{
		{StatusPending, StatusAccepted, ActorProvider, true},
		{StatusPending, StatusAccepted, ActorCustomer, false},
		{StatusAccepted, StatusConfirmed, ActorProvider, false}, // only payments confirm
		{StatusAccepted, StatusConfirmed, ActorSystem, true},
		{StatusConfirmed, StatusInProgress, ActorProvider, true},
		{StatusInProgress, StatusCompleted, ActorProvider, true},
		{StatusCompleted, StatusPending, ActorAdmin, false},
		{StatusCancelled, StatusConfirmed, ActorSystem, false}, // terminal
		{StatusDisputed, StatusCancelled, ActorAdmin, true},
		{StatusDisputed, StatusCancelled, ActorCustomer, false},
	}
	for _, c := range cases {
		if got := CanTransition(c.from, c.to, c.actor); got != c.want {
			t.Errorf("%s -> %s by %s = %v, want %v", c.from, c.to, c.actor, got, c.want)
		}
	}
	if next := AllowedNext(StatusPending, ActorProvider); len(next) != 2 {
		t.Errorf("provider on pending should have accept/reject, got %v", next)
	}
}

func TestCancellationPolicy(t *testing.T) {
	start := time.Date(2026, 12, 20, 10, 0, 0, 0, dhaka)
	cases := []struct {
		status  Status
		actor   Actor
		now     time.Time
		percent int
	}{
		{StatusPending, ActorCustomer, start.Add(-72 * time.Hour), 0},
		{StatusConfirmed, ActorCustomer, start.Add(-25 * time.Hour), 100},
		{StatusConfirmed, ActorCustomer, start.Add(-24 * time.Hour), 100},
		{StatusConfirmed, ActorCustomer, start.Add(-23 * time.Hour), 50},
		{StatusConfirmed, ActorProvider, start.Add(-1 * time.Hour), 100},
		{StatusConfirmed, ActorAdmin, start.Add(-1 * time.Hour), 100},
	}
	for _, c := range cases {
		if got := CancellationRefund(c.status, c.actor, start, c.now); got.Percent != c.percent {
			t.Errorf("%s by %s at %v: got %d%%, want %d%%", c.status, c.actor, start.Sub(c.now), got.Percent, c.percent)
		}
	}
	if RefundAmount(150_001, 50) != 75_000 {
		t.Error("refund must round down in minor units")
	}
}

package booking

import (
	"sort"
	"time"
)

// This file is the deterministic scheduling engine. It is pure (no database,
// no clock reads) so it can be tested exhaustively and so the AI assistant can
// never "invent" availability: every slot it shows comes from Slots().

// ClockSpan is a time-of-day window, e.g. 09:00–13:00 (offsets from midnight).
type ClockSpan struct {
	Start, End time.Duration
}

// Window is an absolute time interval [Start, End).
type Window struct {
	Start, End time.Time
}

func (w Window) overlaps(o Window) bool { return w.Start.Before(o.End) && o.Start.Before(w.End) }

// DayOverride replaces the weekly rules for one calendar date.
type DayOverride struct {
	Unavailable bool
	Hours       ClockSpan // used when Unavailable is false
}

type Schedule struct {
	Location    *time.Location
	Weekly      map[time.Weekday][]ClockSpan
	Overrides   map[string]DayOverride // key: YYYY-MM-DD in Location
	Busy        []Window               // existing slot-holding bookings
	Interval    time.Duration          // slot start granularity (15/30/60 min)
	MinNotice   time.Duration          // earliest start = now + MinNotice
	HorizonDays int                    // latest bookable date = today + HorizonDays
}

type Slot struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// windowsFor returns the working windows for one local date.
func (s *Schedule) windowsFor(year int, month time.Month, day int) []Window {
	date := time.Date(year, month, day, 0, 0, 0, 0, s.Location)
	key := date.Format("2006-01-02")
	var spans []ClockSpan
	if o, ok := s.Overrides[key]; ok {
		if o.Unavailable {
			return nil
		}
		spans = []ClockSpan{o.Hours}
	} else {
		spans = s.Weekly[date.Weekday()]
	}
	out := make([]Window, 0, len(spans))
	for _, sp := range spans {
		// Build wall-clock times with time.Date so DST transitions are handled by the time package.
		h1, m1 := int(sp.Start/time.Hour), int(sp.Start%time.Hour/time.Minute)
		h2, m2 := int(sp.End/time.Hour), int(sp.End%time.Hour/time.Minute)
		out = append(out, Window{
			Start: time.Date(year, month, day, h1, m1, 0, 0, s.Location),
			End:   time.Date(year, month, day, h2, m2, 0, 0, s.Location),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out
}

// Slots lists every bookable start time for a service of the given duration on
// a local calendar date. A slot is bookable when it:
//  1. lies completely inside a working window of that date,
//  2. starts on the interval grid of its window (09:00, 09:30, …),
//  3. starts after now + MinNotice and within the booking horizon,
//  4. does not overlap any busy window (existing bookings).
func (s *Schedule) Slots(year int, month time.Month, day int, duration time.Duration, now time.Time) []Slot {
	if duration <= 0 || s.Interval <= 0 {
		return nil
	}
	earliest := now.Add(s.MinNotice)
	today := now.In(s.Location)
	horizonEnd := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, s.Location).AddDate(0, 0, s.HorizonDays+1)

	var out []Slot
	for _, w := range s.windowsFor(year, month, day) {
		for start := w.Start; !start.Add(duration).After(w.End); start = start.Add(s.Interval) {
			end := start.Add(duration)
			if start.Before(earliest) || !start.Before(horizonEnd) {
				continue
			}
			cand := Window{Start: start, End: end}
			free := true
			for _, b := range s.Busy {
				if cand.overlaps(b) {
					free = false
					break
				}
			}
			if free {
				out = append(out, Slot{Start: start, End: end})
			}
		}
	}
	return out
}

// Bookable reports whether [start, start+duration) is one of the generated slots.
func (s *Schedule) Bookable(start time.Time, duration time.Duration, now time.Time) bool {
	local := start.In(s.Location)
	for _, sl := range s.Slots(local.Year(), local.Month(), local.Day(), duration, now) {
		if sl.Start.Equal(start) {
			return true
		}
	}
	return false
}

// DayWindowUTC returns the UTC range covering a local date, used to load busy bookings.
func DayWindowUTC(loc *time.Location, year int, month time.Month, day int) Window {
	start := time.Date(year, month, day, 0, 0, 0, 0, loc)
	return Window{Start: start.UTC(), End: start.AddDate(0, 0, 1).UTC()}
}

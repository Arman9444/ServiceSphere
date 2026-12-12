package nlp

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DateHint is a date/time extracted from free text. Fields are optional.
type DateHint struct {
	Date     *time.Time // midnight in loc
	Hour     int        // -1 = unspecified
	Minute   int
	DayPart  string // morning | afternoon | evening | night | ""
	Evidence string
}

// HasTime reports whether a clock time was given.
func (d DateHint) HasTime() bool { return d.Hour >= 0 }

var (
	weekdaysEN = map[string]time.Weekday{"sunday": 0, "sun": 0, "monday": 1, "mon": 1, "tuesday": 2, "tue": 2, "tues": 2,
		"wednesday": 3, "wed": 3, "thursday": 4, "thu": 4, "thurs": 4, "friday": 5, "fri": 5, "saturday": 6, "sat": 6}
	weekdaysBN = map[string]time.Weekday{"রবিবার": 0, "রোববার": 0, "সোমবার": 1, "মঙ্গলবার": 2, "বুধবার": 3, "বৃহস্পতিবার": 4, "শুক্রবার": 5, "শনিবার": 6}
	months     = map[string]time.Month{"jan": 1, "january": 1, "feb": 2, "february": 2, "mar": 3, "march": 3, "apr": 4, "april": 4,
		"may": 5, "jun": 6, "june": 6, "jul": 7, "july": 7, "aug": 8, "august": 8, "sep": 9, "sept": 9, "september": 9,
		"oct": 10, "october": 10, "nov": 11, "november": 11, "dec": 12, "december": 12,
		"জানুয়ারি": 1, "ফেব্রুয়ারি": 2, "মার্চ": 3, "এপ্রিল": 4, "মে": 5, "জুন": 6, "জুলাই": 7, "আগস্ট": 8, "সেপ্টেম্বর": 9, "অক্টোবর": 10, "নভেম্বর": 11, "ডিসেম্বর": 12}

	reISODate   = regexp.MustCompile(`\b(\d{4})-(\d{1,2})-(\d{1,2})\b`)
	reSlashDate = regexp.MustCompile(`\b(\d{1,2})[/.](\d{1,2})(?:[/.](\d{2,4}))?\b`)
	reDayMonth  = regexp.MustCompile(`\b(\d{1,2})(?:st|nd|rd|th)?\s+(?:of\s+)?([a-z]+|\p{Bengali}+)`)
	reMonthDay  = regexp.MustCompile(`\b([a-z]+)\s+(\d{1,2})(?:st|nd|rd|th)?\b`)
	reClock     = regexp.MustCompile(`\b(\d{1,2})(?::(\d{2}))?\s*(am|pm|a\.m\.|p\.m\.)`)
	reClock24   = regexp.MustCompile(`\b(?:at\s+)?([01]?\d|2[0-3]):([0-5]\d)\b`)
	reAtHour    = regexp.MustCompile(`\bat\s+(\d{1,2})\b`)
	reBNClock   = regexp.MustCompile(`(\d{1,2})\s*টা(?:য়)?`)
)

// ParseWhen extracts a date and time from text relative to now in loc.
// Supported: today/tomorrow/day after tomorrow, আজ/কাল/আগামীকাল/পরশু,
// weekday names (EN + BN, "next friday"), ISO and d/m dates, "15 Dec",
// "December 15", clock times (3pm, 15:30, at 4, ৪টায়) and day parts
// (morning, afternoon, evening, সকাল, দুপুর, বিকাল, সন্ধ্যা, রাত).
func ParseWhen(text string, now time.Time, loc *time.Location) DateHint {
	if loc == nil {
		loc = time.UTC
	}
	now = now.In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	s := Normalize(text)
	padded := " " + strings.Join(Words(s), " ") + " "
	h := DateHint{Hour: -1}
	set := func(d time.Time, ev string) {
		if h.Date == nil {
			h.Date, h.Evidence = &d, ev
		}
	}

	switch {
	case strings.Contains(padded, " day after tomorrow ") || strings.Contains(padded, " পরশু "):
		set(today.AddDate(0, 0, 2), "day after tomorrow")
	case strings.Contains(padded, " tomorrow ") || strings.Contains(padded, " tmrw ") || strings.Contains(padded, " আগামীকাল ") || strings.Contains(padded, " কাল "):
		set(today.AddDate(0, 0, 1), "tomorrow")
	case strings.Contains(padded, " today ") || strings.Contains(padded, " tonight ") || strings.Contains(padded, " আজ ") || strings.Contains(padded, " আজকে ") || strings.Contains(padded, " আজই "):
		set(today, "today")
	}

	if m := reISODate.FindStringSubmatch(s); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		if validDate(y, mo, d) {
			set(time.Date(y, time.Month(mo), d, 0, 0, 0, 0, loc), m[0])
		}
	}
	if h.Date == nil {
		for _, m := range reDayMonth.FindAllStringSubmatch(s, -1) {
			if mo, ok := months[m[2]]; ok {
				d, _ := strconv.Atoi(m[1])
				if t, ok := nextDate(today, mo, d, loc); ok {
					set(t, m[0])
					break
				}
			}
		}
	}
	if h.Date == nil {
		for _, m := range reMonthDay.FindAllStringSubmatch(s, -1) {
			if mo, ok := months[m[1]]; ok {
				d, _ := strconv.Atoi(m[2])
				if t, ok := nextDate(today, mo, d, loc); ok {
					set(t, m[0])
					break
				}
			}
		}
	}
	if h.Date == nil {
		if m := reSlashDate.FindStringSubmatch(s); m != nil {
			d, _ := strconv.Atoi(m[1])
			mo, _ := strconv.Atoi(m[2]) // Bangladesh writes day/month
			if m[3] != "" {
				y, _ := strconv.Atoi(m[3])
				if y < 100 {
					y += 2000
				}
				if validDate(y, mo, d) {
					set(time.Date(y, time.Month(mo), d, 0, 0, 0, 0, loc), m[0])
				}
			} else if t, ok := nextDate(today, time.Month(mo), d, loc); ok {
				set(t, m[0])
			}
		}
	}
	if h.Date == nil {
		words := Words(s)
		for i, w := range words {
			wd, ok := weekdaysEN[w]
			if !ok {
				wd, ok = weekdaysBN[strings.TrimSuffix(w, "ে")]
			}
			if !ok {
				continue
			}
			delta := (int(wd) - int(today.Weekday()) + 7) % 7
			if delta == 0 && i > 0 && (words[i-1] == "next" || words[i-1] == "আগামী") {
				delta = 7 // "next friday" said on a Friday means a week later
			}
			set(today.AddDate(0, 0, delta), w)
			break
		}
	}

	// Time of day.
	if m := reClock.FindStringSubmatch(s); m != nil {
		hr, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		pm := strings.HasPrefix(m[3], "p")
		if hr >= 1 && hr <= 12 && mi < 60 {
			if pm && hr != 12 {
				hr += 12
			} else if !pm && hr == 12 {
				hr = 0
			}
			h.Hour, h.Minute = hr, mi
		}
	} else if m := reClock24.FindStringSubmatch(s); m != nil {
		h.Hour, _ = strconv.Atoi(m[1])
		h.Minute, _ = strconv.Atoi(m[2])
	} else if m := reBNClock.FindStringSubmatch(s); m != nil {
		h.Hour, _ = strconv.Atoi(m[1])
	} else if m := reAtHour.FindStringSubmatch(s); m != nil {
		hr, _ := strconv.Atoi(m[1])
		if hr >= 1 && hr <= 12 {
			if hr < 8 { // "at 4" in a booking context means 4 pm
				hr += 12
			}
			h.Hour = hr
		}
	}
	switch {
	case strings.Contains(padded, " morning ") || strings.Contains(padded, " সকাল ") || strings.Contains(padded, " সকালে "):
		h.DayPart = "morning"
	case strings.Contains(padded, " afternoon ") || strings.Contains(padded, " দুপুর ") || strings.Contains(padded, " দুপুরে ") || strings.Contains(padded, " বিকাল ") || strings.Contains(padded, " বিকেলে ") || strings.Contains(padded, " বিকালে "):
		h.DayPart = "afternoon"
	case strings.Contains(padded, " evening ") || strings.Contains(padded, " সন্ধ্যা ") || strings.Contains(padded, " সন্ধ্যায় ") || strings.Contains(padded, " tonight "):
		h.DayPart = "evening"
	case strings.Contains(padded, " night ") || strings.Contains(padded, " রাত ") || strings.Contains(padded, " রাতে "):
		h.DayPart = "night"
	}
	// Bangla clock with a day part: "বিকাল ৪টায়" = 16:00.
	if h.Hour >= 1 && h.Hour <= 11 && (h.DayPart == "afternoon" || h.DayPart == "evening" || h.DayPart == "night") {
		h.Hour += 12
	}
	return h
}

// DayPartRange returns the [start, end) hours of a day part.
func DayPartRange(part string) (int, int) {
	switch part {
	case "morning":
		return 6, 12
	case "afternoon":
		return 12, 17
	case "evening":
		return 17, 21
	case "night":
		return 19, 24
	}
	return 0, 24
}

func validDate(y, m, d int) bool {
	if m < 1 || m > 12 || d < 1 || d > 31 {
		return false
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	return t.Day() == d
}

// nextDate returns the next occurrence (today or later) of month/day.
func nextDate(today time.Time, mo time.Month, d int, loc *time.Location) (time.Time, bool) {
	if !validDate(today.Year(), int(mo), d) && !validDate(today.Year()+1, int(mo), d) {
		return time.Time{}, false
	}
	t := time.Date(today.Year(), mo, d, 0, 0, 0, 0, loc)
	if t.Before(today) {
		t = t.AddDate(1, 0, 0)
	}
	return t, true
}

package nlp

import (
	"testing"
	"time"
)

var dhaka, _ = time.LoadLocation("Asia/Dhaka")

// Friday 2026-12-11 10:00 in Dhaka.
var now = time.Date(2026, 12, 11, 10, 0, 0, 0, dhaka)

func TestParseWhen(t *testing.T) {
	cases := []struct {
		in      string
		date    string
		hour    int
		dayPart string
	}{
		{"book an AC service tomorrow at 3pm", "2026-12-12", 15, ""},
		{"day after tomorrow morning", "2026-12-13", -1, "morning"},
		{"next friday 10:30", "2026-12-18", 10, ""},
		{"on sunday afternoon", "2026-12-13", -1, "afternoon"},
		{"15 dec at 4", "2026-12-15", 16, ""},
		{"January 3rd", "2027-01-03", -1, ""},
		{"2026-12-20", "2026-12-20", -1, ""},
		{"20/12", "2026-12-20", -1, ""},
		{"আগামীকাল বিকাল ৪টায় এসি সার্ভিস", "2026-12-12", 16, "afternoon"},
		{"পরশু সকালে", "2026-12-13", -1, "morning"},
		{"আজ সন্ধ্যায়", "2026-12-11", -1, "evening"},
		{"সোমবার", "2026-12-14", -1, ""},
		{"my laptop is overheating", "", -1, ""},
	}
	for _, c := range cases {
		h := ParseWhen(c.in, now, dhaka)
		got := ""
		if h.Date != nil {
			got = h.Date.Format("2006-01-02")
		}
		if got != c.date || h.Hour != c.hour || h.DayPart != c.dayPart {
			t.Errorf("%q: got date=%s hour=%d part=%q; want %s %d %q", c.in, got, h.Hour, h.DayPart, c.date, c.hour, c.dayPart)
		}
	}
}

func TestParsePrice(t *testing.T) {
	cases := map[string][2]int64{
		"AC repair under 2000 taka": {0, 200000},
		"below ৳1500":               {0, 150000},
		"budget 2.5k":               {0, 250000},
		"between 1000 and 3000 tk":  {100000, 300000},
		"২০০০ টাকার মধ্যে প্লাম্বার": {0, 200000},
		"more than 800 taka": {80000, 0},
		"under 5 minutes":    {0, 0},
		"laptop repair":      {0, 0},
	}
	for in, want := range cases {
		p := ParsePrice(in)
		if p.MinCents != want[0] || p.MaxCents != want[1] {
			t.Errorf("%q: got min=%d max=%d want %v", in, p.MinCents, p.MaxCents, want)
		}
	}
}

func TestUnderstand(t *testing.T) {
	u := Understand("AC not cooling in Mirpur under 2000 taka, 4 star")
	if u.Category != "ac-repair" || u.City != "Dhaka" || u.Area != "Mirpur" || u.MaxPriceCents != 200000 || u.MinRating != 4 {
		t.Fatalf("unexpected: %+v", u)
	}
	for _, term := range u.Terms {
		if term == "mirpur" || term == "2000" || term == "taka" {
			t.Fatalf("location/price leaked into terms: %v", u.Terms)
		}
	}
	bn := Understand("চট্টগ্রামে ফোনের স্ক্রিন ভাঙা")
	if bn.Language != "bn" || bn.City != "Chattogram" {
		t.Fatalf("bangla: %+v", bn)
	}
	if c, _ := InferCategory("my laptop keeps overheating and shuts down"); c != "laptop-repair" {
		t.Fatalf("category %q", c)
	}
	if c, _ := InferCategory("water dripping from the kitchen sink"); c != "plumbing" {
		t.Fatalf("category %q", c)
	}
}

func TestSentimentAndAspects(t *testing.T) {
	r := Analyze("The repair quality was excellent and it works perfectly now. But the technician arrived very late.")
	if len(r.Aspects) == 0 {
		t.Fatal("no aspects")
	}
	got := map[string]string{}
	for _, a := range r.Aspects {
		got[a.Aspect] = a.Sentiment
	}
	if got["quality"] != "positive" || got["punctuality"] != "negative" {
		t.Fatalf("aspects: %+v", r.Aspects)
	}
	if Analyze("The repair was not done properly.").Label != "negative" {
		t.Fatal("negation not handled")
	}
	if Analyze("Fair price, no hidden charges.").Label == "negative" {
		t.Fatal("'no hidden charges' should not be negative")
	}
	if l := Analyze("খুব ভালো কাজ, সময়মতো এসেছে").Label; l != "positive" {
		t.Fatalf("bangla positive: %s", l)
	}
	if l := Analyze("কাজ ভালো না, অনেক দেরি করেছে").Label; l != "negative" {
		t.Fatalf("bangla negative: %s", l)
	}
	if !Analyze("Terrible. Charged extra for parts without asking and left a mess.").IsComplaint {
		t.Fatal("complaint not detected")
	}
}

func TestIntent(t *testing.T) {
	cases := map[string]Intent{
		"I need someone to fix my AC":        IntentSearch,
		"Book the first one tomorrow at 3pm": IntentBook,
		"cancel my booking SS-ABC123":        IntentCancel,
		"what is your cancellation policy?":  IntentPolicy,
		"can I get a refund if I cancel":     IntentPolicy,
		"show my upcoming bookings":          IntentMyBookings,
		"compare TechMedic and VoltFix":      IntentCompare,
		"what's the status of SS-3LE4D6":     IntentBookingDetail,
		"hello":                              IntentGreeting,
		"আমার এসি ঠান্ডা হচ্ছে না, টেকনিশিয়ান লাগবে": IntentSearch,
		"আমার বুকিং দেখাও":   IntentMyBookings,
		"laptop overheating": IntentSearch,
	}
	for in, want := range cases {
		if got := ClassifyIntent(in); got != want {
			t.Errorf("%q: got %s want %s", in, got, want)
		}
	}
	if Ordinal("the second one please") != 1 || Ordinal("option 3") != 2 || Ordinal("nothing") != -1 {
		t.Fatal("ordinal")
	}
}

func TestStemAndTokens(t *testing.T) {
	for in, want := range map[string]string{"cooling": "cool", "repaired": "repair", "services": "servic", "service": "servic", "leaking": "leak", "batteries": "battery"} {
		if got := Stem(in); got != want {
			t.Errorf("Stem(%q)=%q want %q", in, got, want)
		}
	}
	if DetectLanguage("আমার ল্যাপটপ গরম হয়") != "bn" || DetectLanguage("my laptop") != "en" {
		t.Fatal("language detection")
	}
}

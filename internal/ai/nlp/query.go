package nlp

import (
	"regexp"
	"strconv"
	"strings"
)

// PriceHint is a budget extracted from text, in poisha (1 BDT = 100).
type PriceHint struct {
	MinCents int64
	MaxCents int64
	Evidence string
}

var (
	// "under 2000", "below ৳1500", "less than 2k", "max 3000 tk", "within 2500 taka", "budget 1800", "<2000"
	reMaxPrice = regexp.MustCompile(`(?:under|below|less than|cheaper than|max(?:imum)?|within|budget(?: of)?|up to|upto|<=?|≤)\s*(?:tk\.?|bdt|৳)?\s*(\d+(?:\.\d+)?)\s*(k)?\s*(?:tk|taka|bdt|৳|টাকা)?`)
	// "above 1000", "more than 1500", "at least 800"
	reMinPrice = regexp.MustCompile(`(?:above|over|more than|at least|min(?:imum)?|>=?|≥)\s*(?:tk\.?|bdt|৳)?\s*(\d+(?:\.\d+)?)\s*(k)?\s*(?:tk|taka|bdt|৳|টাকা)?`)
	// "1000-2000 taka", "between 1000 and 2000"
	reRange = regexp.MustCompile(`(?:between\s+)?(\d+(?:\.\d+)?)\s*(k)?\s*(?:-|to|and|থেকে)\s*(\d+(?:\.\d+)?)\s*(k)?\s*(?:tk|taka|bdt|৳|টাকা)`)
	// Bangla: "২০০০ টাকার মধ্যে" / "২০০০ টাকার নিচে"
	reBNMax = regexp.MustCompile(`(\d+)\s*টাকা(?:র)?\s*(?:মধ্যে|নিচে|ভিতরে|কমে)`)
	// "4 stars", "4+ rating", "rated 4.5"
	reRating = regexp.MustCompile(`(\d(?:\.\d)?)\s*\+?\s*(?:stars?|star rating|rating|rated|তারকা|স্টার)|rated\s*(?:above|over)?\s*(\d(?:\.\d)?)`)
)

func amount(num, k string) int64 {
	f, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	if k != "" {
		f *= 1000
	}
	return int64(f * 100)
}

// ParsePrice extracts a budget from text.
func ParsePrice(text string) PriceHint {
	s := Normalize(text)
	var p PriceHint
	if m := reRange.FindStringSubmatch(s); m != nil {
		p.MinCents, p.MaxCents, p.Evidence = amount(m[1], m[2]), amount(m[3], m[4]), m[0]
		if p.MinCents > p.MaxCents {
			p.MinCents, p.MaxCents = p.MaxCents, p.MinCents
		}
		return p
	}
	if m := reMaxPrice.FindStringSubmatch(s); m != nil {
		p.MaxCents, p.Evidence = amount(m[1], m[2]), strings.TrimSpace(m[0])
	} else if m := reBNMax.FindStringSubmatch(s); m != nil {
		p.MaxCents, p.Evidence = amount(m[1], ""), m[0]
	}
	if m := reMinPrice.FindStringSubmatch(s); m != nil {
		p.MinCents = amount(m[1], m[2])
		if p.Evidence == "" {
			p.Evidence = strings.TrimSpace(m[0])
		}
	}
	// Ignore nonsense such as "under 5" (probably not taka).
	if p.MaxCents > 0 && p.MaxCents < 100*100 {
		p.MaxCents = 0
	}
	return p
}

// ParseMinRating extracts "4 stars" style constraints (1–5).
func ParseMinRating(text string) float64 {
	m := reRating.FindStringSubmatch(Normalize(text))
	if m == nil {
		return 0
	}
	v := m[1]
	if v == "" {
		v = m[2]
	}
	f, _ := strconv.ParseFloat(v, 64)
	if f < 1 || f > 5 {
		return 0
	}
	return f
}

// Understanding is what the search engine inferred from a natural-language query.
type Understanding struct {
	Terms         []string `json:"terms"`
	Category      string   `json:"category,omitempty"`
	CategoryHint  string   `json:"-"`
	City          string   `json:"city,omitempty"`
	Area          string   `json:"area,omitempty"`
	MinPriceCents int64    `json:"min_price_cents,omitempty"`
	MaxPriceCents int64    `json:"max_price_cents,omitempty"`
	MinRating     float64  `json:"min_rating,omitempty"`
	Concepts      []string `json:"concepts,omitempty"`
	Language      string   `json:"language"`
}

// Understand turns "AC not cooling in Mirpur under 2000 taka" into structured filters.
// Price/location/rating phrases are removed from Terms so they don't pollute
// keyword matching.
func Understand(q string) Understanding {
	u := Understanding{Language: DetectLanguage(q)}
	rest := Normalize(q)
	if p := ParsePrice(rest); p.MaxCents > 0 || p.MinCents > 0 {
		u.MinPriceCents, u.MaxPriceCents = p.MinCents, p.MaxCents
		rest = strings.Replace(rest, p.Evidence, " ", 1)
	}
	if r := ParseMinRating(rest); r > 0 {
		u.MinRating = r
		rest = reRating.ReplaceAllString(rest, " ")
	}
	u.City, u.Area = FindLocation(rest)
	u.Category, u.CategoryHint = InferCategory(rest)
	for _, c := range Concepts(rest) {
		u.Concepts = append(u.Concepts, c.ID)
	}
	locWords := map[string]bool{}
	for k := range cities {
		locWords[k] = true
	}
	for k := range areas {
		for _, w := range strings.Fields(k) {
			locWords[w] = true
		}
	}
	for _, t := range Tokens(rest) {
		if c, _ := FindLocation(t); c != "" { // also catches Bangla locatives such as "চট্টগ্রামে"
			continue
		}
		if locWords[t] || t == "taka" || t == "tk" || t == "bdt" || t == "টাকা" || t == "cheap" || t == "best" || t == "good" {
			continue
		}
		if _, err := strconv.Atoi(t); err == nil {
			continue
		}
		u.Terms = append(u.Terms, t)
	}
	return u
}

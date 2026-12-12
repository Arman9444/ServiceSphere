package nlp

import (
	"sort"
	"strings"
)

// Concept is a meaning shared by many surface words ("aircon", "এসি",
// "not cooling" all point at the AC concept). Concepts power the offline
// "semantic" embedding, query understanding and category inference.
type Concept struct {
	ID       string
	Category string // category slug this concept implies ("" = none)
	Phrases  []string
}

// concepts is the hand-built bilingual lexicon. Phrases are matched on
// normalised text at word boundaries; multi-word phrases are allowed.
var concepts = []Concept{
	{"ac", "ac-repair", []string{"ac", "a/c", "air conditioner", "air conditioning", "aircon", "air con", "split ac", "window ac", "inverter ac", "এসি", "এয়ার কন্ডিশনার", "এয়ারকন্ডিশনার"}},
	{"cooling-problem", "ac-repair", []string{"not cooling", "no cooling", "cooling problem", "cooling issue", "weak cooling", "gas refill", "gas leak", "refrigerant", "compressor", "ঠান্ডা হচ্ছে না", "ঠাণ্ডা হচ্ছে না", "ঠান্ডা করছে না", "গ্যাস"}},
	{"electrical", "electrical", []string{"electrician", "electrical", "electric", "wiring", "rewiring", "socket", "switch", "switchboard", "breaker", "circuit", "fuse", "light fitting", "fan installation", "ceiling fan", "short circuit", "ইলেকট্রিশিয়ান", "ইলেকট্রিক", "বিদ্যুৎ", "ওয়্যারিং", "সুইচ", "লাইট", "ফ্যান"}},
	{"power-problem", "electrical", []string{"no power", "power cut", "tripping", "trips", "sparking", "spark", "shock", "voltage", "কারেন্ট নেই", "শর্ট সার্কিট"}},
	{"plumbing", "plumbing", []string{"plumber", "plumbing", "pipe", "pipes", "tap", "faucet", "basin", "sink", "toilet", "commode", "drain", "water line", "water pump", "geyser", "shower", "প্লাম্বার", "পাইপ", "কল", "ট্যাপ", "বেসিন", "টয়লেট", "পানির লাইন"}},
	{"leak", "plumbing", []string{"leak", "leaking", "leakage", "dripping", "clogged", "blocked", "blockage", "overflow", "পানি পড়ছে", "লিক", "জ্যাম"}},
	{"cleaning", "cleaning", []string{"cleaning", "cleaner", "clean", "deep clean", "deep cleaning", "housekeeping", "maid", "sofa cleaning", "carpet", "kitchen cleaning", "bathroom cleaning", "move-in", "move out", "পরিষ্কার", "ক্লিনিং", "ধোয়া"}},
	{"laptop", "laptop-repair", []string{"laptop", "notebook", "computer", "pc", "desktop", "macbook", "keyboard", "motherboard", "ssd", "ram", "windows", "os install", "data recovery", "ল্যাপটপ", "কম্পিউটার"}},
	{"overheating", "laptop-repair", []string{"overheating", "overheat", "overheats", "heating up", "hot", "gets hot", "fan noise", "thermal paste", "shutting down", "shuts down", "turns off", "গরম হয়", "গরম হচ্ছে", "বন্ধ হয়ে যায়"}},
	{"slow", "laptop-repair", []string{"slow", "lagging", "hangs", "freezing", "virus", "স্লো", "হ্যাং"}},
	{"phone", "phone-repair", []string{"phone", "mobile", "smartphone", "iphone", "android", "samsung", "xiaomi", "ফোন", "মোবাইল"}},
	{"screen-damage", "phone-repair", []string{"broken screen", "cracked screen", "screen replacement", "display", "touch not working", "screen", "স্ক্রিন", "ডিসপ্লে", "ভাঙা"}},
	{"battery", "phone-repair", []string{"battery", "charging", "charging port", "not charging", "drains", "ব্যাটারি", "চার্জ"}},
	{"appliance", "appliance-repair", []string{"fridge", "refrigerator", "washing machine", "microwave", "oven", "tv", "television", "water purifier", "appliance", "ফ্রিজ", "ওয়াশিং মেশিন", "টিভি", "মাইক্রোওয়েভ"}},
	{"painting", "painting", []string{"paint", "painting", "painter", "wall paint", "repaint", "waterproofing", "damp", "putty", "রং", "রঙ", "পেইন্ট"}},
	{"pest", "pest-control", []string{"pest", "pest control", "cockroach", "cockroaches", "termite", "termites", "bed bug", "bed bugs", "mosquito", "rat", "rats", "ants", "তেলাপোকা", "উইপোকা", "ছারপোকা", "মশা", "ইঁদুর"}},
	{"tutoring", "tutoring", []string{"tutor", "tutoring", "teacher", "tuition", "home tutor", "lesson", "lessons", "math", "maths", "physics", "chemistry", "english", "ssc", "hsc", "admission", "exam", "o level", "a level", "শিক্ষক", "টিউটর", "টিউশন", "গণিত", "পরীক্ষা"}},
	{"beauty", "beauty", []string{"beauty", "salon", "parlour", "parlor", "makeup", "bridal", "facial", "haircut", "hair", "mehendi", "henna", "spa", "massage", "পার্লার", "মেকআপ", "চুল", "মেহেদি"}},
	{"moving", "moving", []string{"moving", "movers", "shifting", "relocation", "relocate", "house shifting", "packers", "truck", "বাসা বদল", "শিফটিং", "মালামাল"}},
	{"installation", "", []string{"install", "installation", "setup", "set up", "mount", "mounting", "fitting", "লাগানো", "ইনস্টল"}},
	{"repair", "", []string{"repair", "fix", "broken", "not working", "faulty", "problem", "issue", "servicing", "maintenance", "মেরামত", "ঠিক", "নষ্ট", "সমস্যা", "সার্ভিসিং"}},
	{"urgent", "", []string{"urgent", "urgently", "emergency", "asap", "immediately", "right now", "today", "জরুরি", "এখনই", "আজই"}},
	{"noise", "", []string{"noise", "noisy", "sound", "rattling", "আওয়াজ", "শব্দ"}},
}

// phraseIndex maps each phrase's first word to the (phrase words, concept) list.
type phraseEntry struct {
	words   []string
	concept *Concept
}

var phraseIndex = func() map[string][]phraseEntry {
	idx := map[string][]phraseEntry{}
	for i := range concepts {
		c := &concepts[i]
		for _, p := range c.Phrases {
			ws := Words(p)
			if len(ws) == 0 {
				continue
			}
			idx[ws[0]] = append(idx[ws[0]], phraseEntry{words: ws, concept: c})
		}
	}
	// Longer phrases first so "not cooling" wins over "cooling".
	for k := range idx {
		sort.SliceStable(idx[k], func(a, b int) bool { return len(idx[k][a].words) > len(idx[k][b].words) })
	}
	return idx
}()

// ConceptMatch is one concept found in text, with the words that triggered it.
type ConceptMatch struct {
	ID       string
	Category string
	Phrase   string
}

// Concepts returns the concepts mentioned in text (deduplicated, in order).
func Concepts(text string) []ConceptMatch {
	ws := Words(text)
	seen := map[string]bool{}
	var out []ConceptMatch
	for i := 0; i < len(ws); i++ {
		for _, e := range phraseIndex[ws[i]] {
			if i+len(e.words) > len(ws) || !equalWords(ws[i:i+len(e.words)], e.words) {
				continue
			}
			if !seen[e.concept.ID] {
				seen[e.concept.ID] = true
				out = append(out, ConceptMatch{ID: e.concept.ID, Category: e.concept.Category, Phrase: strings.Join(e.words, " ")})
			}
			i += len(e.words) - 1
			break
		}
	}
	return out
}

func equalWords(a, b []string) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// InferCategory returns the most-implied category slug, or "".
// Specific concepts (symptoms) count the same as names; ties resolve to the
// first mentioned.
func InferCategory(text string) (slug string, evidence string) {
	scores := map[string]int{}
	first := map[string]int{}
	phrase := map[string]string{}
	for i, m := range Concepts(text) {
		if m.Category == "" {
			continue
		}
		scores[m.Category]++
		if _, ok := first[m.Category]; !ok {
			first[m.Category] = i
			phrase[m.Category] = m.Phrase
		}
	}
	best, bestScore := "", 0
	for c, s := range scores {
		if s > bestScore || (s == bestScore && first[c] < first[best]) {
			best, bestScore = c, s
		}
	}
	return best, phrase[best]
}

// Cities and well-known areas (area → city). Used to pull a location filter
// out of free text such as "plumber in Mirpur" or "চট্টগ্রামে এসি সার্ভিস".
var cities = map[string]string{
	"dhaka": "Dhaka", "ঢাকা": "Dhaka", "chattogram": "Chattogram", "chittagong": "Chattogram", "চট্টগ্রাম": "Chattogram",
	"sylhet": "Sylhet", "সিলেট": "Sylhet", "khulna": "Khulna", "খুলনা": "Khulna", "rajshahi": "Rajshahi", "রাজশাহী": "Rajshahi",
	"gazipur": "Gazipur", "narayanganj": "Narayanganj", "cumilla": "Cumilla", "comilla": "Cumilla", "barishal": "Barishal",
}

var areas = map[string]string{
	"mirpur": "Dhaka", "uttara": "Dhaka", "dhanmondi": "Dhaka", "gulshan": "Dhaka", "banani": "Dhaka", "mohammadpur": "Dhaka",
	"bashundhara": "Dhaka", "badda": "Dhaka", "farmgate": "Dhaka", "motijheel": "Dhaka", "elephant road": "Dhaka", "baridhara": "Dhaka",
	"tejgaon": "Dhaka", "lalmatia": "Dhaka", "khilgaon": "Dhaka", "rampura": "Dhaka", "malibagh": "Dhaka", "wari": "Dhaka",
	"agrabad": "Chattogram", "nasirabad": "Chattogram", "halishahar": "Chattogram", "gec": "Chattogram", "zindabazar": "Sylhet",
	"মিরপুর": "Dhaka", "উত্তরা": "Dhaka", "ধানমন্ডি": "Dhaka", "গুলশান": "Dhaka", "বনানী": "Dhaka", "মোহাম্মদপুর": "Dhaka",
}

// areaEN gives Bangla area names their canonical (English) spelling, which
// is how areas are stored in listings and shown as filter chips.
var areaEN = map[string]string{"মিরপুর": "Mirpur", "উত্তরা": "Uttara", "ধানমন্ডি": "Dhanmondi", "গুলশান": "Gulshan", "বনানী": "Banani", "মোহাম্মদপুর": "Mohammadpur"}

// FindLocation returns (city, area) mentioned in text. Bangla locative
// suffixes ("ঢাকায়", "মিরপুরে") are tolerated.
func FindLocation(text string) (city, area string) {
	norm := " " + strings.Join(Words(text), " ") + " "
	for a, c := range areas {
		if containsWord(norm, a) {
			if en, ok := areaEN[a]; ok {
				return c, en
			}
			return c, titleCase(a)
		}
	}
	for k, c := range cities {
		if containsWord(norm, k) {
			return c, ""
		}
	}
	return "", ""
}

func containsWord(padded, w string) bool {
	if strings.Contains(padded, " "+w+" ") {
		return true
	}
	if IsBengali([]rune(w)[0]) {
		for _, suf := range []string{"য়", "ে", "তে", "র", "এ"} {
			if strings.Contains(padded, " "+w+suf+" ") {
				return true
			}
		}
	}
	return false
}

func titleCase(s string) string {
	parts := strings.Fields(s)
	for i, p := range parts {
		if isASCII(p) && p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

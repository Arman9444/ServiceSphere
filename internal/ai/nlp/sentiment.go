package nlp

import (
	"math"
	"sort"
	"strings"
)

// Lexicon-based sentiment with negation and intensifiers, plus aspect
// detection. This is the baseline review analyzer (AI feature 4) and also
// validates LLM output (an LLM label that contradicts a strongly-scored
// lexicon result is flagged for review).

var positive = weights(map[float64]string{
	2: `excellent outstanding amazing perfect fantastic superb brilliant awesome wonderful flawless spotless highly recommended best
	   অসাধারণ চমৎকার দারুণ খুবই_ভালো`,
	1.5: `great professional skilled expert punctual reliable trustworthy honest courteous respectful polite friendly helpful efficient
	   recommend recommended clean tidy affordable transparent reasonable fair quick fast early solved fixed resolved
	   ভালো সুন্দর দক্ষ ভদ্র পরিষ্কার সময়মতো সন্তুষ্ট`,
	1: `good nice fine works working properly clearly happy satisfied pleased smooth thorough careful neat easy updated explained
	   on_time value worth`,
	0.5: `answer answered explain inform informed respond responded call_back`,
})

var negative = weights(map[float64]string{
	2: `terrible horrible awful worst scam fraud cheated rude disgusting useless dangerous unsafe damaged broke stole stolen
	   খারাপ বাজে জঘন্য প্রতারণা`,
	1.5: `poor late delay delayed unprofessional overpriced expensive overcharged dirty mess messy careless rushed ignored
	   unreliable incompetent disappointed disappointing slow problem came_back hidden_charges no_show waste
	   দেরি দেরিতে অভদ্র ময়লা`,
	1: `bad wrong wait waited waiting extra issue issues not_working forgot noisy confusing complicated never_again
	   সমস্যা`,
})

var intensifiers = map[string]float64{"very": 1.5, "really": 1.4, "extremely": 1.8, "super": 1.5, "so": 1.3, "too": 1.3,
	"highly": 1.5, "absolutely": 1.6, "quite": 1.1, "খুব": 1.5, "অনেক": 1.4, "একদম": 1.5}

func weights(m map[float64]string) map[string]float64 {
	out := map[string]float64{}
	for w, list := range m {
		for _, t := range strings.Fields(list) {
			out[strings.ReplaceAll(t, "_", " ")] = w
		}
	}
	return out
}

// Aspects of a service experience, with trigger words.
var aspectLexicon = map[string][]string{
	"punctuality":     {"late", "on time", "punctual", "delay", "delayed", "wait", "waited", "waiting", "early", "arrived", "hours late", "no show", "came", "দেরি", "দেরিতে", "সময়মতো", "সময়"},
	"quality":         {"quality", "repair", "fixed", "work", "workmanship", "solved", "problem", "properly", "works", "came back", "skilled", "issue", "job", "result", "কাজ", "মান", "ঠিক"},
	"price":           {"price", "pricing", "cost", "charge", "charged", "expensive", "cheap", "affordable", "overpriced", "overcharged", "overcharge", "overcharging", "value", "money", "hidden charges", "fee", "দাম", "টাকা", "খরচ"},
	"communication":   {"communication", "explained", "explain", "call", "calls", "answer", "updated", "informed", "informing", "responded", "reply", "questions", "যোগাযোগ", "ফোন"},
	"professionalism": {"professional", "unprofessional", "polite", "rude", "courteous", "respectful", "behaviour", "behavior", "manners", "attitude", "friendly", "ভদ্র", "অভদ্র", "ব্যবহার"},
	"cleanliness":     {"clean", "cleaned", "tidy", "mess", "messy", "dirty", "spotless", "cleanup", "পরিষ্কার", "ময়লা", "নোংরা"},
}

// AspectSentiment is the sentiment of one aspect within a text.
type AspectSentiment struct {
	Aspect    string  `json:"aspect"`
	Sentiment string  `json:"sentiment"`
	Score     float64 `json:"score"`
	Evidence  string  `json:"evidence"`
}

// SentimentResult is the full lexicon analysis of a text.
type SentimentResult struct {
	Label       string            `json:"sentiment"` // positive | neutral | negative
	Score       float64           `json:"score"`     // -1 .. 1
	Aspects     []AspectSentiment `json:"aspects"`
	IsComplaint bool              `json:"is_complaint"`
	Confidence  float64           `json:"confidence"` // share of sentences with any sentiment signal
}

// scoreClause returns the raw polarity of one clause.
func scoreClause(clause string) (float64, int) {
	ws := Words(clause)
	// Join known two-word phrases ("on time", "came back", "hidden charges").
	var toks []string
	for i := 0; i < len(ws); i++ {
		if i+1 < len(ws) {
			two := ws[i] + " " + ws[i+1]
			if _, ok := positive[two]; ok {
				toks = append(toks, two)
				i++
				continue
			}
			if _, ok := negative[two]; ok {
				toks = append(toks, two)
				i++
				continue
			}
		}
		toks = append(toks, ws[i])
	}
	var score float64
	hits := 0
	for i, t := range toks {
		var v float64
		if w, ok := positive[t]; ok {
			v = w
		} else if w, ok := negative[t]; ok {
			v = -w
		} else {
			continue
		}
		hits++
		// Look back up to 3 tokens for negation and intensifiers.
		mult := 1.0
		for j := i - 1; j >= 0 && j >= i-3; j-- {
			// English negation precedes the word; Bangla negation follows it (handled below).
			if negations[toks[j]] && !IsBengali([]rune(toks[j])[0]) {
				mult *= -0.8
				break
			}
			if m, ok := intensifiers[toks[j]]; ok {
				mult *= m
			}
		}
		// Bangla puts the negation after the word: "ভালো না".
		if i+1 < len(toks) && (toks[i+1] == "না" || toks[i+1] == "নয়" || toks[i+1] == "নি") {
			mult *= -0.8
		}
		score += v * mult
	}
	return score, hits
}

// Analyze scores text overall and per aspect.
func Analyze(text string) SentimentResult {
	clauses := Sentences(text)
	var total float64
	signal := 0
	type acc struct {
		sum      float64
		n        int
		evidence string
		best     float64
	}
	aspects := map[string]*acc{}
	for _, c := range clauses {
		s, hits := scoreClause(c)
		if hits > 0 {
			signal++
		}
		total += s
		padded := " " + strings.Join(Words(c), " ") + " "
		for aspect, triggers := range aspectLexicon {
			for _, t := range triggers {
				if strings.Contains(padded, " "+t+" ") {
					a := aspects[aspect]
					if a == nil {
						a = &acc{}
						aspects[aspect] = a
					}
					a.sum += s
					a.n++
					if math.Abs(s) >= math.Abs(a.best) {
						a.best, a.evidence = s, Truncate(c, 120)
					}
					break
				}
			}
		}
	}
	res := SentimentResult{Score: squash(total)}
	if len(clauses) > 0 {
		res.Confidence = float64(signal) / float64(len(clauses))
	}
	res.Label = label(res.Score)
	names := make([]string, 0, len(aspects))
	for k := range aspects {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		a := aspects[name]
		if a.sum == 0 {
			continue // mentioned without opinion
		}
		sc := squash(a.sum / float64(a.n))
		res.Aspects = append(res.Aspects, AspectSentiment{Aspect: name, Sentiment: label(sc), Score: round2(sc), Evidence: a.evidence})
	}
	res.Score = round2(res.Score)
	res.IsComplaint = res.Score <= -0.25 || hasStrongNegativeAspect(res.Aspects)
	return res
}

func hasStrongNegativeAspect(as []AspectSentiment) bool {
	for _, a := range as {
		if a.Score <= -0.5 {
			return true
		}
	}
	return false
}

// squash maps an unbounded score into (-1, 1).
func squash(x float64) float64 { return math.Tanh(x / 2.5) }

func label(score float64) string {
	switch {
	case score >= 0.15:
		return "positive"
	case score <= -0.15:
		return "negative"
	}
	return "neutral"
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

// AspectNames lists the aspects the analyzer knows, sorted.
func AspectNames() []string {
	out := make([]string, 0, len(aspectLexicon))
	for k := range aspectLexicon {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Keyphrases returns frequent informative bigrams/unigrams across texts —
// used for "top complaints" / "top praise" topics.
func Keyphrases(texts []string, n int) []Phrase {
	counts := map[string]int{}
	for _, t := range texts {
		seen := map[string]bool{}
		toks := Tokens(t)
		for i := range toks {
			if len([]rune(toks[i])) > 3 && !seen[toks[i]] {
				counts[toks[i]]++
				seen[toks[i]] = true
			}
			if i+1 < len(toks) {
				bg := toks[i] + " " + toks[i+1]
				if !seen[bg] {
					counts[bg] += 2 // prefer phrases
					seen[bg] = true
				}
			}
		}
	}
	var out []Phrase
	for k, v := range counts {
		if v >= 2 {
			out = append(out, Phrase{Text: k, Count: v})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Text < out[j].Text
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// Phrase is a recurring topic with a frequency score.
type Phrase struct {
	Text  string `json:"topic"`
	Count int    `json:"count"`
}

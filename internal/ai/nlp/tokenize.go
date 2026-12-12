// Package nlp contains the deterministic language tools that every AI feature
// falls back to when no LLM is configured — and that the LLM paths still use
// for validation. Nothing here calls the network.
//
// It handles English and Bangla (বাংলা): tokenizing, normalising Bangla digits,
// detecting language, mapping words to service "concepts", parsing dates,
// times and prices from free text, lexicon-based sentiment and intents.
package nlp

import (
	"strings"
	"unicode"
)

// bengaliDigits maps ০-৯ to 0-9.
var bengaliDigits = strings.NewReplacer("০", "0", "১", "1", "২", "2", "৩", "3", "৪", "4", "৫", "5", "৬", "6", "৭", "7", "৮", "8", "৯", "9")

// Normalize lowercases, converts Bangla digits to ASCII and collapses spaces.
func Normalize(s string) string {
	s = bengaliDigits.Replace(strings.ToLower(s))
	return strings.Join(strings.Fields(s), " ")
}

// IsBengali reports whether r is in the Bengali Unicode block.
func IsBengali(r rune) bool { return r >= 0x0980 && r <= 0x09FF }

// DetectLanguage returns "bn" when at least 30% of letters are Bengali, else "en".
func DetectLanguage(s string) string {
	var bn, letters int
	for _, r := range s {
		if IsBengali(r) {
			bn++
			letters++
		} else if unicode.IsLetter(r) {
			letters++
		}
	}
	if letters > 0 && float64(bn)/float64(letters) >= 0.3 {
		return "bn"
	}
	return "en"
}

var stopwords = toSet(strings.Fields(`a an the and or but if of at by for with about to from in on into over under is are was were be been being
i me my we our you your he she it its they them their this that these those am do does did have has had can could would should will shall
may might must need want please pls plz some any all just very really so too also not no yes than then there here what which who whom when where why how
get got find show give tell me looking look search need someone somebody service services near around within
আমি আমার আমাকে আমরা তুমি আপনি আপনার সে তার এই ওই যে কি কী কে কোন একটা একটি এবং ও বা কিন্তু জন্য থেকে করে করতে চাই দরকার হবে আছে না হ্যাঁ দয়া করে প্লিজ হচ্ছে হয় হয়ে হয়েছে যায় গেছে করছে দিন দাও দেখাও কোথায় কেমন`))

// negations flip the polarity of the next few sentiment words.
var negations = toSet(strings.Fields(`not no never nothing nobody hardly barely didn't didnt don't dont doesn't doesnt wasn't wasnt isn't isnt weren't won't wont cannot can't cant without
না নয় নাই নেই নি`))

func toSet(words []string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// Words splits text into lowercase word tokens (letters, digits, Bangla marks, apostrophes).
// Stopwords are kept; use Tokens for search-oriented tokens.
func Words(s string) []string {
	s = Normalize(s)
	return strings.FieldsFunc(s, func(r rune) bool {
		if r == '\'' {
			return false
		}
		// Bengali vowel signs and virama are marks, not letters; keep them inside words.
		if IsBengali(r) {
			return false
		}
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// Tokens returns stemmed, stopword-free tokens for matching and embeddings.
func Tokens(s string) []string {
	var out []string
	for _, w := range Words(s) {
		w = strings.Trim(w, "'")
		if w == "" || stopwords[w] {
			continue
		}
		out = append(out, Stem(w))
	}
	return out
}

// Stem is a tiny English suffix stripper (a few Porter-style rules). It is
// deliberately conservative: "services"→"servic", "cooling"→"cool",
// "repaired"→"repair". Bangla words are returned unchanged.
func Stem(w string) string {
	if len(w) < 4 || !isASCII(w) {
		return w
	}
	switch {
	case strings.HasSuffix(w, "ies") && len(w) > 4:
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "ing") && len(w) > 5:
		w = w[:len(w)-3]
	case strings.HasSuffix(w, "ed") && len(w) > 4:
		w = w[:len(w)-2]
	case strings.HasSuffix(w, "es") && len(w) > 4 && (strings.HasSuffix(w, "ches") || strings.HasSuffix(w, "shes") || strings.HasSuffix(w, "sses") || strings.HasSuffix(w, "xes")):
		return w[:len(w)-2]
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") && len(w) > 3:
		w = w[:len(w)-1]
	}
	// "cooling"→"cool", "running"→"runn"→"run"
	if n := len(w); n > 3 && w[n-1] == w[n-2] && !strings.ContainsRune("lsz", rune(w[n-1])) {
		w = w[:n-1]
	}
	if strings.HasSuffix(w, "e") && len(w) > 4 {
		w = w[:len(w)-1]
	}
	return w
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Sentences splits text on ., !, ?, the Bangla danda (।) and newlines.
func Sentences(s string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			out = append(out, t)
		}
		cur.Reset()
	}
	for _, r := range s {
		cur.WriteRune(r)
		if r == '.' || r == '!' || r == '?' || r == '।' || r == '\n' {
			flush()
		}
	}
	flush()
	// Also split on " but " so "great work but late" yields two clauses.
	var clauses []string
	for _, s := range out {
		parts := splitBut(s)
		clauses = append(clauses, parts...)
	}
	return clauses
}

func splitBut(s string) []string {
	lower := strings.ToLower(s)
	for _, sep := range []string{" but ", " however ", " although ", " কিন্তু "} {
		if i := strings.Index(lower, sep); i > 0 {
			return append([]string{strings.TrimSpace(s[:i])}, splitBut(strings.TrimSpace(s[i+len(sep):]))...)
		}
	}
	return []string{s}
}

// Truncate shortens s to at most n runes, adding an ellipsis.
func Truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// IsStopword reports whether w (lowercase) is an English or Bangla stopword.
func IsStopword(w string) bool { return stopwords[w] }

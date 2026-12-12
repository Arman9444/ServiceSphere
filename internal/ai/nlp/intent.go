package nlp

import (
	"regexp"
	"strings"
)

// Intent is what a chat message is asking for. The baseline assistant
// routes on it; the LLM assistant ignores it and uses tool calling.
type Intent string

const (
	IntentGreeting      Intent = "greeting"
	IntentSearch        Intent = "search_services"
	IntentBook          Intent = "create_booking"
	IntentAvailability  Intent = "check_availability"
	IntentMyBookings    Intent = "get_customer_bookings"
	IntentCancel        Intent = "cancel_booking"
	IntentCompare       Intent = "compare_providers"
	IntentRecommend     Intent = "get_service_recommendations"
	IntentPolicy        Intent = "policy_question"
	IntentBookingDetail Intent = "get_booking_details"
	IntentHelp          Intent = "help"
	IntentUnknown       Intent = "unknown"
)

var intentRules = []struct {
	intent  Intent
	phrases []string
}{
	// Order matters: more specific first.
	{IntentCancel, []string{"cancel", "cancellation of my", "call off", "বাতিল"}},
	{IntentPolicy, []string{"policy", "refund", "how does", "how do", "what happens", "can i get my money", "rules", "fee", "charges", "dispute", "verify", "verified", "safe", "terms", "নীতি", "রিফান্ড", "ফেরত", "নিয়ম"}},
	{IntentCompare, []string{"compare", "comparison", "difference between", "versus", " vs ", "better between", "which is better", "তুলনা"}},
	{IntentMyBookings, []string{"my bookings", "my booking", "my appointments", "upcoming", "booked", "booking status", "my orders", "আমার বুকিং"}},
	{IntentBook, []string{"book", "booking", "reserve", "schedule", "appointment", "hire", "বুক", "বুকিং"}},
	{IntentAvailability, []string{"available", "availability", "free slot", "slots", "when can", "open on", "সময় আছে", "ফাঁকা", "খালি"}},
	{IntentRecommend, []string{"recommend", "suggest", "suggestion", "what should", "popular", "best for me", "সাজেস্ট", "সুপারিশ"}},
	{IntentHelp, []string{"help", "what can you do", "how to use", "সাহায্য"}},
	{IntentGreeting, []string{"hello", "hi", "hey", "salam", "assalamu", "good morning", "good evening", "হ্যালো", "আসসালামু", "সালাম"}},
	{IntentSearch, []string{"find", "search", "need", "looking for", "want", "who can", "near me", "repair", "fix", "service", "খুঁজ", "লাগবে", "দরকার", "চাই"}},
}

var reBookingRef = regexp.MustCompile(`(?i)\bSS-[A-Z0-9]{6}\b`)

// ClassifyIntent returns the most likely intent for a message.
func ClassifyIntent(text string) Intent {
	s := " " + strings.Join(Words(text), " ") + " "
	if reBookingRef.MatchString(text) && !strings.Contains(s, " cancel ") && !strings.Contains(s, "বাতিল") {
		return IntentBookingDetail
	}
	// "What is the cancellation policy" / "can I cancel for free?" are questions, not commands.
	for _, q := range []string{" policy ", " refund ", " how ", " what ", " free ", " নীতি ", " কিভাবে ", " কীভাবে "} {
		if strings.Contains(s, q) && (strings.Contains(s, " cancel") || strings.Contains(s, " refund ")) {
			return IntentPolicy
		}
	}
	// Bangla: "বাতিল করলে টাকা ফেরত পাব?" asks about the policy; a Bangla
	// conditional ("করলে" = "if I do") or a refund word marks it as a question.
	if strings.Contains(s, "বাতিল") && !reBookingRef.MatchString(text) {
		for _, q := range []string{"ফেরত", "রিফান্ড", "নীতি", "নিয়ম", "করলে", "কত টাকা", "কিভাবে", "কীভাবে"} {
			if strings.Contains(s, q) {
				return IntentPolicy
			}
		}
	}
	for _, r := range intentRules {
		for _, p := range r.phrases {
			needle := " " + strings.TrimSpace(p) + " "
			if strings.Contains(s, needle) || (IsBengali([]rune(p)[0]) && strings.Contains(s, strings.TrimSpace(p))) {
				// "book" inside a policy question ("how does booking work") stays a policy question.
				return r.intent
			}
		}
	}
	// Bare service mentions ("AC not cooling") are searches.
	if len(Concepts(text)) > 0 {
		return IntentSearch
	}
	return IntentUnknown
}

// BookingRef returns an SS-XXXXXX reference in text, upper-cased.
func BookingRef(text string) string {
	return strings.ToUpper(reBookingRef.FindString(text))
}

// Ordinal extracts "the first one", "option 2", "#3", "২ নম্বর" → index (0-based), or -1.
func Ordinal(text string) int {
	s := " " + strings.Join(Words(text), " ") + " "
	words := map[string]int{"first": 0, "1st": 0, "second": 1, "2nd": 1, "third": 2, "3rd": 2, "fourth": 3, "4th": 3, "fifth": 4, "5th": 4,
		"প্রথম": 0, "দ্বিতীয়": 1, "তৃতীয়": 2, "চতুর্থ": 3}
	for w, i := range words {
		if strings.Contains(s, " "+w+" ") {
			return i
		}
	}
	re := regexp.MustCompile(`(?:option|number|no|#|slot|নম্বর)\s*(\d)`)
	if m := re.FindStringSubmatch(Normalize(text)); m != nil {
		return int(m[1][0]-'0') - 1
	}
	return -1
}

// IsAffirmative recognises "yes", "confirm", "ok book it", "হ্যাঁ".
func IsAffirmative(text string) bool {
	s := " " + strings.Join(Words(text), " ") + " "
	for _, p := range []string{"yes", "yep", "yeah", "sure", "confirm", "ok", "okay", "go ahead", "do it", "book it", "please do", "হ্যাঁ", "জি", "ঠিক আছে", "করুন"} {
		if strings.Contains(s, " "+p+" ") {
			return true
		}
	}
	return false
}

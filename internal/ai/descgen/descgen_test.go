package descgen

import (
	"strings"
	"testing"
)

func TestScrubKeepsOnlyProvidedNumbersAndClaims(t *testing.T) {
	allowed := allowedText(facts{Input: Input{Title: "AC Repair", PriceCents: 250000, DurationMinutes: 90}, Category: "AC Repair", City: "Dhaka"})
	text := "We repair AC units in Dhaka. The visit costs ৳2,500. It takes about 1.5 hours. " +
		"Price is ৳২,৫০০ in Bangla digits. We have 25 technicians. We are fully certified."
	out, removed := scrub(text, allowed)
	if removed != 2 {
		t.Fatalf("removed %d sentences, want 2 (invented number, invented claim): %q", removed, out)
	}
	for _, keep := range []string{"৳2,500", "1.5 hours", "৳২,৫০০"} {
		if !strings.Contains(out, keep) {
			t.Errorf("grounded sentence with %q was removed: %q", keep, out)
		}
	}
	for _, drop := range []string{"25 technicians", "certified"} {
		if strings.Contains(out, drop) {
			t.Errorf("ungrounded %q kept: %q", drop, out)
		}
	}
}

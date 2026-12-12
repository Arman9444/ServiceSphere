package bizai

import "testing"

func TestCheckGrounded(t *testing.T) {
	facts := []Fact{{Label: "Earnings last 30 days", Value: "৳12,500"}, {Label: "Completed bookings", Value: "42"}}
	for text, ok := range map[string]bool{
		"You earned ৳12,500 from 42 bookings.": true,
		"You earned ৳12500 this month.":        true, // separators ignored
		"আপনি ৳১২,৫০০ আয় করেছেন, ৪২টি বুকিং থেকে।": true, // Bangla digits
		"Here are 3 tips to grow.":         true,  // single digits are not checked
		"You earned ৳13,000 this month.":   false, // invented amount
		"আপনি ৳১৩,০০০ আয় করেছেন।":         false, // invented, in Bangla digits
		"Bookings grew by 25% last month.": false, // invented percentage
	} {
		err := checkGrounded(text, facts)
		if (err == nil) != ok {
			t.Errorf("checkGrounded(%q) error = %v, want ok=%v", text, err, ok)
		}
	}
}

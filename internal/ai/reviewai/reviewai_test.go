package reviewai

import (
	"strings"
	"testing"
)

func TestValidateRejectsInventedEvidenceAndBadEnums(t *testing.T) {
	review := "Great repair work, but he arrived two hours late."
	raw := "```json\n" + `{"sentiment":"positive","score":0.4,
	  "aspects":[{"aspect":"quality","sentiment":"positive","score":0.8,"evidence":"Great repair work"},
	             {"aspect":"punctuality","sentiment":"negative","score":-0.7,"evidence":"arrived two hours late"},
	             {"aspect":"price","sentiment":"negative","score":-0.5,"evidence":"charged me double"},
	             {"aspect":"vibes","sentiment":"positive","score":1,"evidence":"Great"}],
	  "topics":["repair","<script>"],"is_complaint":false,"summary":"Good repair but late arrival."}` + "\n```"
	a, err := validate(raw, review)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Aspects) != 2 {
		t.Fatalf("invented evidence / unknown aspect must be dropped: %+v", a.Aspects)
	}
	if len(a.Topics) != 1 {
		t.Fatalf("markup topic must be dropped: %v", a.Topics)
	}
	if _, err := validate(`{"sentiment":"ecstatic","score":2,"summary":"x"}`, review); err == nil {
		t.Fatal("bad sentiment enum accepted")
	}
	if _, err := validate(`{"sentiment":"positive","score":0.5,"summary":"see https://evil.example"}`, review); err == nil {
		t.Fatal("link in summary accepted")
	}
}

func TestBaselineUsesRatingWhenTextIsUninformative(t *testing.T) {
	if a := Baseline("ok", 5); a.Sentiment != "positive" || a.Engine != "baseline" {
		t.Fatalf("%+v", a)
	}
	if a := Baseline("", 1); a.Sentiment != "negative" || !a.IsComplaint {
		t.Fatalf("%+v", a)
	}
}

func TestAggregateFindsStrengthsAndWeaknesses(t *testing.T) {
	var rows []ReviewRow
	for i := 0; i < 4; i++ {
		rows = append(rows, ReviewRow{Rating: 4, Month: "2026-10", Comment: "Excellent repair quality. The technician arrived very late."})
	}
	ins := Aggregate(rows)
	labels := map[string]string{}
	for _, a := range ins.Aspects {
		labels[a.Aspect] = a.Label
	}
	if labels["quality"] != "strength" || labels["punctuality"] != "weakness" {
		t.Fatalf("aspects %+v", ins.Aspects)
	}
	if len(ins.TopComplaints) == 0 || !strings.HasPrefix(ins.TopComplaints[0].Text, "punctuality") {
		t.Fatalf("complaints %+v", ins.TopComplaints)
	}
	if !strings.Contains(ins.Summary, "punctuality") {
		t.Fatalf("summary %q", ins.Summary)
	}
}

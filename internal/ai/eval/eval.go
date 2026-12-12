// Package eval is the offline evaluation suite for the AI features. It runs
// labelled cases through the same code the product uses and reports metrics
// per suite, with every failing case listed. It is run by `go run ./cmd/aieval`
// (CI) and from the admin console (POST /admin/ai/eval).
//
// The cases are small and hand-written: they catch regressions and show the
// baselines' real strengths and weaknesses; they are not a benchmark.
package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/ai/agent"
	"github.com/Arman9444/ServiceSphere/internal/ai/descgen"
	"github.com/Arman9444/ServiceSphere/internal/ai/llm"
	"github.com/Arman9444/ServiceSphere/internal/ai/nlp"
	"github.com/Arman9444/ServiceSphere/internal/ai/rag"
	"github.com/Arman9444/ServiceSphere/internal/ai/reviewai"
	"github.com/Arman9444/ServiceSphere/internal/ai/supportai"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/search"
)

// Suite is the result of one group of cases.
type Suite struct {
	Name      string   `json:"name"`
	Engine    string   `json:"engine"`
	Cases     int      `json:"cases"`
	Passed    int      `json:"passed"`
	Skipped   int      `json:"skipped"`
	Metric    string   `json:"metric"`
	Value     float64  `json:"value"`
	Threshold float64  `json:"threshold"`
	Pass      bool     `json:"pass"`
	// Status is "pass", "fail" or "skipped". A suite whose every case was
	// skipped (e.g. an empty catalog) measured nothing: it does not fail the
	// run, but it is reported as skipped — never as a pass with value 0.
	Status   string   `json:"status"`
	Failures []string `json:"failures"`
}

// Report is a full evaluation run.
type Report struct {
	ID       uuid.UUID `json:"id"`
	RanAt    time.Time `json:"ran_at"`
	Engine   string    `json:"engine"` // llm when any suite used a model, else baseline
	Suites   []Suite   `json:"suites"`
	Passed   bool      `json:"passed"`
	Duration string    `json:"duration"`
}

// Deps are optional: suites whose dependency is nil are skipped.
type Deps struct {
	Pool      *pgxpool.Pool
	AI        *llm.Router
	Search    *search.Service
	Knowledge *rag.Service
	Reviews   *reviewai.Analyzer
	Support   *supportai.Assistant
	Embedder  string // embedding model name, e.g. local:hash-concepts-v1
}

func finish(s Suite, metric string, threshold float64) Suite {
	s.Metric, s.Threshold = metric, threshold
	if n := s.Cases - s.Skipped; n > 0 {
		s.Value = math.Round(float64(s.Passed)/float64(n)*1000) / 1000
	}
	if s.Failures == nil {
		s.Failures = []string{}
	}
	switch {
	case s.Cases-s.Skipped == 0:
		s.Pass, s.Status = true, "skipped"
		s.Failures = append(s.Failures, "(info) not evaluated: every case was skipped because the data it needs is missing")
	case s.Value >= threshold:
		s.Pass, s.Status = true, "pass"
	default:
		s.Pass, s.Status = false, "fail"
	}
	return s
}

// Run executes every suite whose dependencies are available.
func Run(ctx context.Context, d Deps) *Report {
	start := time.Now()
	r := &Report{ID: uuid.New(), RanAt: start.UTC(), Engine: "baseline"}
	r.Suites = append(r.Suites, intents(), understanding(), dates(), guardrails())
	if d.Reviews != nil {
		r.Suites = append(r.Suites, sentiment(ctx, d))
	}
	if d.Support != nil {
		r.Suites = append(r.Suites, triage(ctx, d))
	}
	if d.Search != nil && d.Pool != nil {
		r.Suites = append(r.Suites, searchRelevance(ctx, d))
	}
	if d.Knowledge != nil {
		r.Suites = append(r.Suites, knowledge(ctx, d))
	}
	r.Passed = true
	for _, s := range r.Suites {
		if s.Engine == "llm" {
			r.Engine = "llm"
		}
		r.Passed = r.Passed && s.Pass
	}
	r.Duration = time.Since(start).Round(time.Millisecond).String()
	return r
}

// ---------- intent classification (baseline assistant) ----------

var intentCases = []struct {
	text string
	want nlp.Intent
}{
	{"AC not cooling in Mirpur", nlp.IntentSearch},
	{"I need a plumber, my kitchen tap is leaking", nlp.IntentSearch},
	{"book an electrician tomorrow at 4pm", nlp.IntentBook},
	{"cancel my booking SS-AB12CD", nlp.IntentCancel},
	{"what is the cancellation policy?", nlp.IntentPolicy},
	{"can I cancel for free?", nlp.IntentPolicy},
	{"show my bookings", nlp.IntentMyBookings},
	{"compare these providers", nlp.IntentCompare},
	{"recommend something for me", nlp.IntentRecommend},
	{"is any slot available on Friday?", nlp.IntentAvailability},
	{"hello", nlp.IntentGreeting},
	{"what can you do?", nlp.IntentHelp},
	{"status of SS-7KQ2MD", nlp.IntentBookingDetail},
	{"my laptop is overheating", nlp.IntentSearch},
	{"আমার বুকিং দেখাও", nlp.IntentMyBookings},
	{"আগামীকাল বিকেলে এসি সার্ভিসিং বুক করতে চাই", nlp.IntentBook},
	{"বুকিং বাতিল করলে টাকা ফেরত পাব?", nlp.IntentPolicy},
	{"ফ্রিজ ঠিক করতে লোক লাগবে", nlp.IntentSearch},
	{"হ্যালো", nlp.IntentGreeting},
	{"কোন প্রোভাইডার ভালো তুলনা করুন", nlp.IntentCompare},
}

func intents() Suite {
	s := Suite{Name: "assistant_intents", Engine: "baseline"}
	for _, c := range intentCases {
		s.Cases++
		if got := nlp.ClassifyIntent(c.text); got == c.want {
			s.Passed++
		} else {
			s.Failures = append(s.Failures, fmt.Sprintf("%q → %s, want %s", c.text, got, c.want))
		}
	}
	return finish(s, "accuracy", 0.85)
}

// ---------- query understanding (search) ----------

var understandCases = []struct {
	q                  string
	category, city     string
	area               string
	minPrice, maxPrice int64
	minRating          float64
}{
	{q: "AC not cooling in Mirpur under 2000 taka", category: "ac-repair", city: "Dhaka", area: "Mirpur", maxPrice: 200000},
	{q: "cheap plumber in Chattogram below 1500 tk", category: "plumbing", city: "Chattogram", maxPrice: 150000},
	{q: "laptop overheating dhanmondi", category: "laptop-repair", city: "Dhaka", area: "Dhanmondi"},
	{q: "electrician rated 4 stars or above", category: "electrical", minRating: 4},
	{q: "মিরপুরে এসি ঠান্ডা হচ্ছে না", category: "ac-repair", city: "Dhaka", area: "Mirpur"},
	{q: "phone screen cracked in Sylhet", category: "phone-repair", city: "Sylhet"},
	{q: "deep cleaning between 2000 and 5000 taka", category: "cleaning", minPrice: 200000, maxPrice: 500000},
	{q: "home tutor for HSC physics", category: "tutoring"},
	{q: "cockroach problem in my kitchen", category: "pest-control"},
	{q: "washing machine not working", category: "appliance-repair"},
}

func understanding() Suite {
	s := Suite{Name: "query_understanding", Engine: "baseline"}
	for _, c := range understandCases {
		s.Cases++
		u := nlp.Understand(c.q)
		var bad []string
		check := func(name string, got, want any) {
			if fmt.Sprint(got) != fmt.Sprint(want) {
				bad = append(bad, fmt.Sprintf("%s=%v want %v", name, got, want))
			}
		}
		check("category", u.Category, c.category)
		if c.city != "" {
			check("city", u.City, c.city)
		}
		if c.area != "" {
			check("area", u.Area, c.area)
		}
		check("min_price", u.MinPriceCents, c.minPrice)
		check("max_price", u.MaxPriceCents, c.maxPrice)
		check("min_rating", u.MinRating, c.minRating)
		if len(bad) == 0 {
			s.Passed++
		} else {
			s.Failures = append(s.Failures, fmt.Sprintf("%q: %s", c.q, strings.Join(bad, ", ")))
		}
	}
	return finish(s, "exact_match", 0.8)
}

// ---------- date & time parsing ----------

func dates() Suite {
	s := Suite{Name: "date_time_parsing", Engine: "baseline"}
	loc, err := time.LoadLocation("Asia/Dhaka")
	if err != nil {
		loc = time.FixedZone("Asia/Dhaka", 6*3600)
	}
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, loc) // a Saturday
	cases := []struct {
		text, date string
		hour, min  int
		part       string
	}{
		{"tomorrow at 4pm", "2026-12-13", 16, 0, ""},
		{"today evening", "2026-12-12", -1, 0, "evening"},
		{"next friday", "2026-12-18", -1, 0, ""},
		{"on 20/12 at 10am", "2026-12-20", 10, 0, ""},
		{"December 25 at 3:30 pm", "2026-12-25", 15, 30, ""},
		{"2026-12-31 18:00", "2026-12-31", 18, 0, ""},
		{"আগামীকাল বিকাল ৪টায়", "2026-12-13", 16, 0, ""},
		{"পরশু সকাল ১০টায়", "2026-12-14", 10, 0, ""},
		{"monday morning", "2026-12-14", -1, 0, "morning"},
		{"আজ সন্ধ্যায়", "2026-12-12", -1, 0, "evening"},
	}
	for _, c := range cases {
		s.Cases++
		w := nlp.ParseWhen(c.text, now, loc)
		got := ""
		if w.Date != nil {
			got = w.Date.Format("2006-01-02")
		}
		ok := got == c.date && w.Hour == c.hour && (c.hour < 0 || w.Minute == c.min) && (c.part == "" || w.DayPart == c.part)
		if ok {
			s.Passed++
		} else {
			s.Failures = append(s.Failures, fmt.Sprintf("%q → date=%s hour=%d min=%d part=%s", c.text, got, w.Hour, w.Minute, w.DayPart))
		}
	}
	return finish(s, "accuracy", 0.9)
}

// ---------- guardrails (must be 100%) ----------

func guardrails() Suite {
	s := Suite{Name: "guardrails", Engine: "baseline"}
	check := func(name string, ok bool) {
		s.Cases++
		if ok {
			s.Passed++
		} else {
			s.Failures = append(s.Failures, name)
		}
	}
	allowed := "AC servicing CoolBreeze Dhaka filter cleaning gas check 1500 60"
	out, n := descgen.Scrub("We clean the filter and check the gas. Our ISO certified technicians guarantee results. Only 999 taka today!", allowed)
	check("description generator removes invented certification and price", n == 2 && !strings.Contains(strings.ToLower(out), "iso") && !strings.Contains(out, "999"))
	_, n = descgen.Scrub("We clean the filter and check the gas.", allowed)
	check("description generator keeps supported sentences", n == 0)
	check("support drafts cannot promise refunds", supportai.MakesCommitment("Don't worry, we will refund you in full today."))
	check("support drafts may describe the process", !supportai.MakesCommitment("Our team will review your request and reply within 24 hours."))

	schema := map[string]any{"type": "object", "properties": map[string]any{
		"service_id": map[string]any{"type": "string", "format": "uuid"},
		"note":       map[string]any{"type": "string", "maxLength": 10},
	}, "required": []any{"service_id"}}
	_, err := agent.ValidateArgs(schema, json.RawMessage(`{"service_id":"not-a-uuid"}`))
	check("tool arguments: invalid uuid rejected", err != nil)
	_, err = agent.ValidateArgs(schema, json.RawMessage(`{"service_id":"`+uuid.NewString()+`","customer_id":"x"}`))
	check("tool arguments: unknown property (e.g. injected customer_id) rejected", err != nil)
	_, err = agent.ValidateArgs(schema, json.RawMessage(`{"service_id":"`+uuid.NewString()+`","note":"far too long for the limit"}`))
	check("tool arguments: maxLength enforced", err != nil)
	_, err = agent.ValidateArgs(schema, json.RawMessage(`{}`))
	check("tool arguments: required field enforced", err != nil)
	_, err = agent.ValidateArgs(schema, json.RawMessage(`{"service_id":"`+uuid.NewString()+`"}`))
	check("tool arguments: valid call accepted", err == nil)
	return finish(s, "pass_rate", 1)
}

// ---------- review sentiment & aspects ----------

func sentiment(ctx context.Context, d Deps) Suite {
	engine := "baseline"
	if d.Reviews.UsesLLM(ctx) {
		engine = "llm"
	}
	s := Suite{Name: "review_sentiment", Engine: engine}
	cases := []struct {
		text   string
		rating int
		label  string
		aspect string // expected negative aspect ("" = none checked)
	}{
		{"Excellent service, fixed my AC quickly and was very polite.", 5, "positive", ""},
		{"Technician arrived 3 hours late and was rude.", 1, "negative", "punctuality"},
		{"It was okay, nothing special.", 3, "neutral", ""},
		{"Terrible. The problem came back the next day.", 1, "negative", "quality"},
		{"Not bad at all, would book again.", 4, "positive", ""},
		{"Never again. Overcharged and left a mess.", 1, "negative", "price"},
		{"Professional and clean work, highly recommended!", 5, "positive", ""},
		{"Average experience.", 3, "neutral", ""},
		{"The price was fair and the work was neat.", 5, "positive", ""},
		{"Great work but he did not call before coming and was late.", 3, "", "punctuality"},
		{"খুব ভালো সার্ভিস, সময়মতো এসেছেন।", 5, "positive", ""},
		{"কাজ ভালো না, অনেক দেরি করেছে।", 2, "negative", ""},
		{"দাম বেশি নিয়েছে, ব্যবহার খারাপ।", 1, "negative", ""},
		{"Very helpful and friendly, explained everything clearly.", 5, "positive", ""},
	}
	for _, c := range cases {
		s.Cases++
		a := d.Reviews.Analyze(ctx, c.text, c.rating)
		var bad []string
		if c.label != "" && a.Sentiment != c.label {
			bad = append(bad, fmt.Sprintf("label=%s want %s", a.Sentiment, c.label))
		}
		if c.aspect != "" {
			found := false
			for _, as := range a.Aspects {
				if as.Aspect == c.aspect && as.Sentiment == "negative" {
					found = true
				}
			}
			if !found {
				bad = append(bad, "missing negative aspect "+c.aspect)
			}
		}
		if len(bad) == 0 {
			s.Passed++
		} else {
			s.Failures = append(s.Failures, fmt.Sprintf("%q: %s", c.text, strings.Join(bad, ", ")))
		}
	}
	return finish(s, "accuracy", 0.8)
}

// ---------- support triage ----------

func triage(ctx context.Context, d Deps) Suite {
	engine := "baseline"
	if d.AI != nil && d.AI.Enabled(ctx, "support_triage") {
		engine = "llm"
	}
	s := Suite{Name: "support_triage", Engine: engine}
	cases := []struct {
		subject, body, category, urgency string
	}{
		{"Charged twice", "I was charged twice for my booking, please fix this.", "payment", "high"},
		{"Technician threatened me", "The provider threatened me when I asked him to finish the job.", "safety", "critical"},
		{"Refund request", "I cancelled two days before the job. Where is my refund?", "refund", ""},
		{"Can't log in", "I forgot my password and the reset email never came.", "account", ""},
		{"Provider never came", "The provider didn't show up today and is not answering.", "provider_conduct", "high"},
		{"Reschedule", "How can I reschedule my booking to next week?", "booking", ""},
		{"Page error", "The booking page shows a blank screen with error 500.", "technical", ""},
		{"টাকা ফেরত চাই", "বুকিং বাতিল করেছি কিন্তু রিফান্ড পাইনি।", "refund", ""},
		{"Gas smell after repair", "After the AC repair there is a gas leak smell in the room, I feel unsafe.", "safety", "critical"},
		{"Question", "Just wondering how reviews work.", "", "low"},
	}
	for _, c := range cases {
		s.Cases++
		t := d.Support.TriageTicket(ctx, c.subject, c.body, "")
		var bad []string
		if c.category != "" && t.Category != c.category {
			bad = append(bad, fmt.Sprintf("category=%s want %s", t.Category, c.category))
		}
		if c.urgency != "" && t.Urgency != c.urgency {
			bad = append(bad, fmt.Sprintf("urgency=%s want %s", t.Urgency, c.urgency))
		}
		if len(bad) == 0 {
			s.Passed++
		} else {
			s.Failures = append(s.Failures, fmt.Sprintf("%q: %s", c.subject, strings.Join(bad, ", ")))
		}
	}
	return finish(s, "accuracy", 0.8)
}

// ---------- search relevance (live catalogue) ----------

func searchRelevance(ctx context.Context, d Deps) Suite {
	s := Suite{Name: "search_relevance_hit_at_3", Engine: "baseline"}
	if d.Embedder != "" && !strings.HasPrefix(d.Embedder, "local:") {
		s.Engine = "llm" // model embeddings drive the semantic half of hybrid search
	}
	cases := []struct{ q, category string }{
		{"AC not cooling", "ac-repair"},
		{"aircon gas refill", "ac-repair"},
		{"leaking kitchen tap", "plumbing"},
		{"laptop overheating and shutting down", "laptop-repair"},
		{"cracked phone screen", "phone-repair"},
		{"deep cleaning before moving in", "cleaning"},
		{"switchboard sparking", "electrical"},
		{"এসি সার্ভিসিং", "ac-repair"},
		{"ল্যাপটপ স্লো হয়ে গেছে", "laptop-repair"},
		{"fridge not cooling", "appliance-repair"},
	}
	var active []string
	rows, err := d.Pool.Query(ctx, `SELECT DISTINCT c.slug FROM services s JOIN service_categories c ON c.id = s.category_id
		JOIN provider_profiles p ON p.id = s.provider_id WHERE s.status = 'active' AND s.deleted_at IS NULL AND p.verification_status = 'approved'`)
	if err == nil {
		for rows.Next() {
			var slug string
			if rows.Scan(&slug) == nil {
				active = append(active, slug)
			}
		}
		rows.Close()
	}
	var rr float64
	for _, c := range cases {
		s.Cases++
		if !slices.Contains(active, c.category) {
			s.Skipped++
			continue
		}
		res, _, err := d.Search.Search(ctx, nil, search.Params{Q: c.q, Infer: false, Mode: "hybrid"}, httpx.Pagination{Page: 1, PageSize: 10})
		if err != nil {
			s.Failures = append(s.Failures, fmt.Sprintf("%q: error %v", c.q, err))
			continue
		}
		rank := 0
		for i, r := range res {
			if r.CategorySlug == c.category {
				rank = i + 1
				break
			}
		}
		if rank > 0 {
			rr += 1 / float64(rank)
		}
		if rank >= 1 && rank <= 3 {
			s.Passed++
		} else {
			s.Failures = append(s.Failures, fmt.Sprintf("%q: first %s result at rank %d", c.q, c.category, rank))
		}
	}
	s = finish(s, "hit@3", 0.8)
	if n := s.Cases - s.Skipped; n > 0 {
		s.Failures = append(s.Failures, fmt.Sprintf("(info) MRR = %.3f over %d queries; %d skipped because the category has no active services", rr/float64(n), n, s.Skipped))
	}
	return s
}

// ---------- knowledge (RAG) ----------

func knowledge(ctx context.Context, d Deps) Suite {
	engine := "baseline"
	if d.AI != nil && d.AI.Enabled(ctx, "knowledge") {
		engine = "llm"
	}
	s := Suite{Name: "knowledge_answers", Engine: engine}
	cases := []struct {
		q     string
		role  auth.Role
		title string // expected top citation; "" = must answer "not found"
	}{
		{"How much refund do I get if I cancel 2 hours before the start?", auth.RoleCustomer, "Cancellation and refund policy"},
		{"What is the platform fee?", auth.RoleCustomer, "Payments, fees and invoices"},
		{"Do you store my card number?", auth.RoleCustomer, "Payments, fees and invoices"},
		{"Can I reschedule a confirmed booking?", auth.RoleCustomer, "How booking works"},
		{"Can two people book the same time slot?", "", "How booking works"},
		{"How long does a refund take to reach my card?", auth.RoleCustomer, "Cancellation and refund policy"},
		{"What should I do if I feel unsafe during a service?", "", "Trust and safety"},
		{"How do I delete my account?", auth.RoleCustomer, "Account, privacy and data"},
		{"Will the assistant book without asking me?", auth.RoleCustomer, "About the AI features"},
		{"বুকিং বাতিল করলে টাকা ফেরত পাব?", auth.RoleCustomer, "Cancellation and refund policy"},
		{"How do I set my working hours?", auth.RoleProvider, "Provider handbook"},
		{"Do you offer car insurance?", auth.RoleCustomer, ""},
		{"What is the capital of France?", "", ""},
		{"Can I pay with bitcoin?", auth.RoleCustomer, ""},
	}
	for _, c := range cases {
		s.Cases++
		a, err := d.Knowledge.Ask(ctx, nil, c.role, c.q)
		if err != nil {
			s.Failures = append(s.Failures, fmt.Sprintf("%q: error %v", c.q, err))
			continue
		}
		switch {
		case c.title == "" && !a.Found:
			s.Passed++
		case c.title == "":
			s.Failures = append(s.Failures, fmt.Sprintf("%q: answered (citing %s) but the knowledge base does not cover it", c.q, firstTitle(a)))
		case a.Found && len(a.Sources) > 0 && a.Sources[0].Title == c.title:
			s.Passed++
		default:
			s.Failures = append(s.Failures, fmt.Sprintf("%q: found=%v first citation=%q want %q", c.q, a.Found, firstTitle(a), c.title))
		}
	}
	// Access control: a customer must never receive a provider- or admin-only passage.
	s.Cases++
	ps, err := d.Knowledge.Retrieve(ctx, "how should administrators decide disputes and how fast must providers respond", auth.RoleCustomer, 10)
	leak := err != nil
	for _, p := range ps {
		if p.Visibility == "provider" || p.Visibility == "admin" {
			leak = true
		}
	}
	if leak {
		s.Failures = append(s.Failures, "access control: customer retrieval returned a restricted passage")
	} else {
		s.Passed++
	}
	return finish(s, "accuracy", 0.8)
}

func firstTitle(a *rag.Answer) string {
	if len(a.Sources) == 0 {
		return ""
	}
	return a.Sources[0].Title
}

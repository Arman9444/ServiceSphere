package server_test

// API-level tests: the whole application (every module, the real router and
// its middleware) runs against a fresh PostgreSQL database behind httptest.
// They check the rules that must hold at the HTTP boundary — authentication,
// role checks, CSRF, ownership of resources and the assistant's
// confirm-before-acting flow — rather than individual functions.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/app"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/payment"
	"github.com/Arman9444/ServiceSphere/internal/platform/config"
	"github.com/Arman9444/ServiceSphere/internal/server"
	"github.com/Arman9444/ServiceSphere/internal/testutil"
)

const testPassword = "Correct-Horse-42!"

type env struct {
	t    *testing.T
	srv  *httptest.Server
	pool *pgxpool.Pool
	fx   *testutil.Fixtures
	app  *app.App
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool, dbURL := testutil.NewDBURL(t)
	// Bind the port first: the sandbox PSP delivers its signed webhooks to
	// API_URL, which must be this test server (not a developer's local API).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"API_URL": "http://" + ln.Addr().String(), "PUBLIC_URL": "http://localhost:3000",
		"APP_ENV": "test", "DATABASE_URL": dbURL, "REDIS_URL": "", "SMTP_HOST": "",
		"AI_PROVIDER": "none", "GEMINI_API_KEY": "", "OPENAI_API_KEY": "", "AI_EMBEDDING_PROVIDER": "local",
		"PAYMENT_GATEWAY": "sandbox", "UPLOAD_DIR": t.TempDir(), "COOKIE_SECURE": "false",
		"ARGON2_MEMORY_KIB": "8192", "ARGON2_ITERATIONS": "1", "ARGON2_PARALLELISM": "1",
		"DB_MAX_CONNS": "10",
	} {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	a, err := app.New(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: server.New(a)}}
	srv.Start()
	t.Cleanup(func() { srv.Close(); a.Close() })
	return &env{t: t, srv: srv, pool: pool, fx: testutil.NewFixtures(t, pool), app: a}
}

// account gives a fixture user a real password so it can log in.
func (e *env) account(id uuid.UUID) string {
	e.t.Helper()
	hash, err := auth.NewPasswordHasher(8192, 1, 1).Hash(testPassword)
	if err != nil {
		e.t.Fatal(err)
	}
	var email string
	if err := e.pool.QueryRow(context.Background(), `UPDATE users SET password_hash = $2 WHERE id = $1 RETURNING email`, id, hash).Scan(&email); err != nil {
		e.t.Fatalf("set password: %v", err)
	}
	return email
}

// client is a browser-like client: it keeps cookies and echoes the CSRF cookie
// in the X-CSRF-Token header unless told not to.
type client struct {
	e      *env
	http   *http.Client
	noCSRF bool
}

func (e *env) anon() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
}

func (e *env) login(id uuid.UUID) *client {
	e.t.Helper()
	c := e.anon()
	st, body := c.do("POST", "/auth/login", map[string]string{"email": e.account(id), "password": testPassword})
	if st != http.StatusOK {
		e.t.Fatalf("login: %d %s", st, body)
	}
	return c
}

func (c *client) csrf() string {
	u, _ := url.Parse(c.e.srv.URL)
	for _, ck := range c.http.Jar.Cookies(u) {
		if ck.Name == auth.CSRFCookie {
			return ck.Value
		}
	}
	return ""
}

func (c *client) do(method, path string, body any, hdr ...string) (int, []byte) {
	c.e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.e.srv.URL+"/api/v1"+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if !c.noCSRF {
		req.Header.Set(auth.CSRFHeader, c.csrf())
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func errCode(b []byte) string {
	var v struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(b, &v)
	return v.Error.Code
}

func TestRoleChecksAreEnforcedByTheServer(t *testing.T) {
	e := newEnv(t)
	cust := e.login(e.fx.User("customer"))
	provUser, _ := e.fx.Provider()
	prov := e.login(provUser)
	admin := e.login(e.fx.User("admin"))
	anon := e.anon()

	cases := []struct {
		name string
		c    *client
		path string
		want int
	}{
		{"anonymous me", anon, "/me", http.StatusUnauthorized},
		{"anonymous bookings", anon, "/bookings", http.StatusUnauthorized},
		{"anonymous admin", anon, "/admin/dashboard", http.StatusUnauthorized},
		{"customer -> admin dashboard", cust, "/admin/dashboard", http.StatusForbidden},
		{"customer -> admin AI settings", cust, "/admin/ai/settings", http.StatusForbidden},
		{"customer -> admin fraud flags", cust, "/admin/fraud/flags", http.StatusForbidden},
		{"customer -> provider insights", cust, "/provider/insights", http.StatusForbidden},
		{"provider -> admin users", prov, "/admin/users", http.StatusForbidden},
		{"provider -> admin audit log", prov, "/admin/audit-logs", http.StatusForbidden},
		{"provider -> customer assistant", prov, "/assistant/conversations", http.StatusForbidden},
		{"admin -> customer assistant", admin, "/assistant/conversations", http.StatusForbidden},
		{"customer own dashboard", cust, "/me/dashboard", http.StatusOK},
		{"provider own dashboard", prov, "/provider/dashboard", http.StatusOK},
		{"provider insights", prov, "/provider/insights", http.StatusOK},
		{"admin dashboard", admin, "/admin/dashboard", http.StatusOK},
		{"admin bookings", admin, "/admin/bookings", http.StatusOK},
		{"admin bookings via /bookings", admin, "/bookings", http.StatusOK},
		{"provider bookings", prov, "/bookings", http.StatusOK},
		{"customer bookings", cust, "/bookings", http.StatusOK},
		{"admin AI overview", admin, "/admin/ai/overview", http.StatusOK},
		{"admin jobs", admin, "/admin/jobs", http.StatusOK},
		{"admin system", admin, "/admin/system", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, body := tc.c.do("GET", tc.path, nil)
			if st != tc.want {
				t.Fatalf("GET %s = %d (%s), want %d", tc.path, st, body, tc.want)
			}
		})
	}
}

func TestCSRFRequiredForCookieAuthenticatedWrites(t *testing.T) {
	e := newEnv(t)
	c := e.login(e.fx.User("customer"))

	c.noCSRF = true
	st, body := c.do("POST", "/assistant/conversations", map[string]string{})
	if st != http.StatusForbidden || errCode(body) != "csrf_failed" {
		t.Fatalf("write without CSRF header = %d %s, want 403 csrf_failed", st, body)
	}
	st, body = c.do("POST", "/assistant/conversations", map[string]string{}, auth.CSRFHeader, "forged-value")
	if st != http.StatusForbidden || errCode(body) != "csrf_failed" {
		t.Fatalf("write with wrong CSRF header = %d %s, want 403 csrf_failed", st, body)
	}
	// Reads are not CSRF-checked; writes with the matching header succeed.
	if st, body = c.do("GET", "/assistant/conversations", nil); st != http.StatusOK {
		t.Fatalf("GET without CSRF = %d %s", st, body)
	}
	c.noCSRF = false
	if st, body = c.do("POST", "/assistant/conversations", map[string]string{}); st != http.StatusCreated {
		t.Fatalf("write with CSRF = %d %s", st, body)
	}
}

type reply struct {
	Data struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Cards []struct {
			Type string `json:"type"`
		} `json:"cards"`
		Actions []struct {
			ID   uuid.UUID `json:"id"`
			Kind string    `json:"kind"`
		} `json:"actions"`
	} `json:"data"`
}

func (c *client) say(conv uuid.UUID, text string) reply {
	c.e.t.Helper()
	st, body := c.do("POST", "/assistant/conversations/"+conv.String()+"/messages", map[string]string{"content": text})
	if st != http.StatusOK {
		c.e.t.Fatalf("say %q: %d %s", text, st, body)
	}
	var r reply
	if err := json.Unmarshal(body, &r); err != nil {
		c.e.t.Fatalf("decode reply: %v", err)
	}
	return r
}

func (c *client) conversation() uuid.UUID {
	c.e.t.Helper()
	st, body := c.do("POST", "/assistant/conversations", map[string]string{})
	if st != http.StatusCreated {
		c.e.t.Fatalf("create conversation: %d %s", st, body)
	}
	var v struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &v)
	return v.Data.ID
}

// proposeBooking walks the baseline assistant from search to a prepared booking.
func proposeBooking(t *testing.T, c *client, conv uuid.UUID, hour int) uuid.UUID {
	t.Helper()
	if r := c.say(conv, "AC repair"); !hasCard(r, "services") {
		t.Fatalf("search reply has no services card: %q", r.Data.Message.Content)
	}
	r := c.say(conv, fmt.Sprintf("book the first one tomorrow at %d:00", hour))
	if len(r.Data.Actions) == 0 {
		r = c.say(conv, "book it")
	}
	if len(r.Data.Actions) != 1 || r.Data.Actions[0].Kind != "create_booking" {
		t.Fatalf("expected one create_booking action, got %+v (%q)", r.Data.Actions, r.Data.Message.Content)
	}
	return r.Data.Actions[0].ID
}

func hasCard(r reply, typ string) bool {
	for _, c := range r.Data.Cards {
		if c.Type == typ {
			return true
		}
	}
	return false
}

func countBookings(t *testing.T, pool *pgxpool.Pool, customer uuid.UUID) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM bookings WHERE customer_id = $1`, customer).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestAssistantBookingNeedsConfirmation checks the human-in-the-loop rule: the
// assistant only prepares a booking; nothing is written until the customer
// confirms, a confirmation works exactly once, and nobody else can confirm it.
func TestAssistantBookingNeedsConfirmation(t *testing.T) {
	e := newEnv(t)
	_, providerID := e.fx.Provider()
	e.fx.Service(providerID, e.fx.Category(), "AC Repair")
	aliceID, bobID := e.fx.User("customer"), e.fx.User("customer")
	alice, bob := e.login(aliceID), e.login(bobID)

	conv := alice.conversation()
	action := proposeBooking(t, alice, conv, 10)
	if n := countBookings(t, e.pool, aliceID); n != 0 {
		t.Fatalf("a booking exists before confirmation (%d)", n)
	}

	// Another customer can neither read the conversation nor confirm the action.
	if st, body := bob.do("GET", "/assistant/conversations/"+conv.String(), nil); st != http.StatusNotFound {
		t.Fatalf("other customer reading conversation = %d %s, want 404", st, body)
	}
	if st, body := bob.do("POST", "/assistant/actions/"+action.String()+"/confirm", map[string]string{}); st != http.StatusNotFound {
		t.Fatalf("other customer confirming = %d %s, want 404", st, body)
	}

	st, body := alice.do("POST", "/assistant/actions/"+action.String()+"/confirm", map[string]string{})
	if st != http.StatusOK {
		t.Fatalf("confirm = %d %s", st, body)
	}
	var res struct {
		Data struct {
			Status string `json:"status"`
			Result struct {
				ID     uuid.UUID `json:"id"`
				Status string    `json:"status"`
			} `json:"result"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &res)
	if res.Data.Status != "executed" || res.Data.Result.Status != "pending" {
		t.Fatalf("confirm result = %s", body)
	}
	var source string
	if err := e.pool.QueryRow(context.Background(), `SELECT source FROM bookings WHERE id = $1 AND customer_id = $2`, res.Data.Result.ID, aliceID).Scan(&source); err != nil || source != "assistant" {
		t.Fatalf("booking source = %q, %v", source, err)
	}

	// Exactly once.
	st, body = alice.do("POST", "/assistant/actions/"+action.String()+"/confirm", map[string]string{})
	if st != http.StatusConflict || errCode(body) != "action_already_confirmed" {
		t.Fatalf("second confirm = %d %s, want 409 action_already_confirmed", st, body)
	}
	if n := countBookings(t, e.pool, aliceID); n != 1 {
		t.Fatalf("bookings after double confirm = %d, want 1", n)
	}

	// The booking itself is private to its customer and provider.
	if st, body := bob.do("GET", "/bookings/"+res.Data.Result.ID.String(), nil); st != http.StatusNotFound && st != http.StatusForbidden {
		t.Fatalf("other customer reading booking = %d %s, want 403/404", st, body)
	}

	// Every tool call was audited.
	var audited int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM ai_tool_calls WHERE user_id = $1`, aliceID).Scan(&audited)
	if audited == 0 {
		t.Fatal("no ai_tool_calls rows were written")
	}
}

// TestAssistantConfirmRevalidatesTheSlot: the slot was free when the assistant
// proposed it, but someone else booked it before the customer pressed Confirm.
// The booking engine — not the stored proposal — decides, so confirm must fail.
func TestAssistantConfirmRevalidatesTheSlot(t *testing.T) {
	e := newEnv(t)
	_, providerID := e.fx.Provider()
	svc := e.fx.Service(providerID, e.fx.Category(), "AC Repair")
	aliceID, bobID := e.fx.User("customer"), e.fx.User("customer")
	alice, bob := e.login(aliceID), e.login(bobID)

	action := proposeBooking(t, alice, alice.conversation(), 11)

	var params struct {
		StartsAt time.Time `json:"starts_at"`
	}
	var raw []byte
	if err := e.pool.QueryRow(context.Background(), `SELECT args FROM ai_pending_actions WHERE id = $1`, action).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &params)
	if params.StartsAt.IsZero() {
		t.Fatalf("stored action has no start time: %s", raw)
	}
	st, body := bob.do("POST", "/bookings", map[string]any{"service_id": svc, "starts_at": params.StartsAt}, "Idempotency-Key", uuid.NewString())
	if st != http.StatusCreated {
		t.Fatalf("bob books the slot first: %d %s", st, body)
	}

	st, body = alice.do("POST", "/assistant/actions/"+action.String()+"/confirm", map[string]string{})
	if st != http.StatusConflict || errCode(body) != "slot_unavailable" {
		t.Fatalf("confirm on taken slot = %d %s, want 409 slot_unavailable", st, body)
	}
	var status string
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM ai_pending_actions WHERE id = $1`, action).Scan(&status)
	if status != "failed" {
		t.Fatalf("action status = %q, want failed", status)
	}
	if n := countBookings(t, e.pool, aliceID); n != 0 {
		t.Fatalf("alice has %d bookings, want 0", n)
	}
}

func TestKnowledgeAnswersAreCitedAndScopedByRole(t *testing.T) {
	e := newEnv(t)
	anon := e.anon()
	st, body := anon.do("POST", "/knowledge/ask", map[string]string{"question": "How much refund do I get if I cancel less than 24 hours before?"})
	if st != http.StatusOK {
		t.Fatalf("ask = %d %s", st, body)
	}
	var a struct {
		Data struct {
			Found     bool   `json:"found"`
			Answer    string `json:"answer"`
			Citations []struct {
				Source string `json:"source"`
			} `json:"citations"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &a)
	if !a.Data.Found || len(a.Data.Citations) == 0 || !strings.Contains(a.Data.Answer, "50%") {
		t.Fatalf("expected a cited answer mentioning 50%%: %s", body)
	}
	for _, c := range a.Data.Citations {
		if strings.Contains(c.Source, "admin-operations") || strings.Contains(c.Source, "provider-handbook") {
			t.Fatalf("anonymous answer cites a restricted document: %s", c.Source)
		}
	}

	// Admin-only knowledge management is not reachable by customers.
	cust := e.login(e.fx.User("customer"))
	if st, _ := cust.do("GET", "/admin/knowledge/documents", nil); st != http.StatusForbidden {
		t.Fatalf("customer listing knowledge docs = %d, want 403", st)
	}
}

func TestAIRateLimit(t *testing.T) {
	e := newEnv(t)
	c := e.anon()
	limited := false
	for i := 0; i < 25; i++ {
		st, _ := c.do("POST", "/knowledge/ask", map[string]string{"question": "What payment methods are accepted?"})
		if st == http.StatusTooManyRequests {
			limited = true
			if i < 20 {
				t.Fatalf("rate limited after %d requests, limit is 20/min", i)
			}
			break
		}
	}
	if !limited {
		t.Fatal("knowledge ask was never rate limited")
	}
}

// decode unmarshals {"data": ...} into v and fails the test on a bad status.
func decode(t *testing.T, want, st int, body []byte, v any) {
	t.Helper()
	if st != want {
		t.Fatalf("status %d, want %d: %s", st, want, body)
	}
	if v == nil {
		return
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if err := json.Unmarshal(env.Data, v); err != nil {
		t.Fatalf("decode data: %v (%s)", err, env.Data)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// TestPaidBookingDisputeAndRefund runs the money path end to end through the
// HTTP API and the background workers: book → provider accepts → sandbox
// checkout → signed webhook (delivered by the job queue) confirms → job done →
// customer disputes → admin decides a 50% refund → refund job pays it out.
// The AI only drafts a brief; the refund happens because a human decided it.
func TestPaidBookingDisputeAndRefund(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.app.RunWorkers(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	provUser, providerID := e.fx.Provider()
	svc := e.fx.Service(providerID, e.fx.Category(), "Deep cleaning")
	aliceID := e.fx.User("customer")
	alice, bob := e.login(aliceID), e.login(e.fx.User("customer"))
	prov, admin := e.login(provUser), e.login(e.fx.User("admin"))

	loc, _ := time.LoadLocation("Asia/Dhaka")
	d := time.Now().In(loc).AddDate(0, 0, 3)
	start := time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, loc)

	var bk struct {
		ID     uuid.UUID `json:"id"`
		Status string    `json:"status"`
	}
	st, body := alice.do("POST", "/bookings", map[string]any{"service_id": svc, "starts_at": start}, "Idempotency-Key", uuid.NewString())
	decode(t, http.StatusCreated, st, body, &bk)
	b := "/bookings/" + bk.ID.String()

	// Customers cannot accept their own booking; the provider can.
	st, body = alice.do("POST", b+"/status", map[string]string{"status": "accepted"})
	if st != http.StatusForbidden && st != http.StatusConflict {
		t.Fatalf("customer accepting = %d %s", st, body)
	}
	st, body = prov.do("POST", b+"/status", map[string]string{"status": "accepted"})
	decode(t, http.StatusOK, st, body, nil)
	// Nobody can mark it confirmed by hand: only a verified payment does that.
	if st, body = prov.do("POST", b+"/status", map[string]string{"status": "confirmed"}); st != http.StatusConflict && st != http.StatusForbidden {
		t.Fatalf("provider confirming without payment = %d %s", st, body)
	}

	var pay struct {
		ID          uuid.UUID `json:"id"`
		CheckoutURL string    `json:"checkout_url"`
		AmountCents int64     `json:"amount_cents"`
	}
	st, body = alice.do("POST", b+"/payments", map[string]any{}, "Idempotency-Key", uuid.NewString())
	decode(t, http.StatusCreated, st, body, &pay)
	session := pay.CheckoutURL[strings.LastIndex(pay.CheckoutURL, "/")+1:]
	if !strings.HasPrefix(session, "cs_sbx_") {
		t.Fatalf("unexpected checkout URL %q", pay.CheckoutURL)
	}
	// Another customer cannot complete someone else's checkout.
	if st, body = bob.do("POST", "/payments/sandbox/sessions/"+session+"/complete", map[string]string{"outcome": "succeed"}); st != http.StatusNotFound {
		t.Fatalf("other customer completing checkout = %d %s", st, body)
	}
	st, body = alice.do("POST", "/payments/sandbox/sessions/"+session+"/complete", map[string]string{"outcome": "succeed"})
	decode(t, http.StatusAccepted, st, body, nil)

	bookingStatus := func() string {
		var s string
		_ = e.pool.QueryRow(context.Background(), `SELECT status FROM bookings WHERE id = $1`, bk.ID).Scan(&s)
		return s
	}
	waitFor(t, "webhook to confirm the booking", func() bool { return bookingStatus() == "confirmed" })

	// Time travel: move the job to start in one hour so the provider may begin.
	if _, err := e.pool.Exec(context.Background(), `UPDATE bookings SET starts_at = now() + interval '1 hour', ends_at = now() + interval '2 hours' WHERE id = $1`, bk.ID); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"in_progress", "completed"} {
		st, body = prov.do("POST", b+"/status", map[string]string{"status": to})
		decode(t, http.StatusOK, st, body, nil)
	}

	var disp struct {
		ID       uuid.UUID  `json:"id"`
		Status   string     `json:"status"`
		TicketID *uuid.UUID `json:"ticket_id"`
		AIBrief  any        `json:"ai_brief"`
	}
	st, body = bob.do("POST", b+"/dispute", map[string]string{"reason": "poor_quality", "details": "Not my booking at all."})
	if st != http.StatusNotFound {
		t.Fatalf("other customer disputing = %d %s, want 404", st, body)
	}
	st, body = alice.do("POST", b+"/dispute", map[string]string{"reason": "poor_quality", "details": "The kitchen was left greasy and two rooms were skipped."})
	decode(t, http.StatusCreated, st, body, &disp)
	if disp.AIBrief != nil {
		t.Fatal("the customer must not see the admin-only AI brief")
	}
	if bookingStatus() != "disputed" {
		t.Fatalf("booking status = %s, want disputed", bookingStatus())
	}
	dp := "/disputes/" + disp.ID.String()
	if st, _ = bob.do("GET", dp, nil); st != http.StatusNotFound {
		t.Fatalf("other customer reading dispute = %d, want 404", st)
	}
	st, body = prov.do("POST", dp+"/response", map[string]string{"body": "We cleaned every room listed on the booking; happy to return."})
	decode(t, http.StatusOK, st, body, nil)

	// The admin sees the AI brief, writes an internal note the customer cannot see, then decides.
	st, body = admin.do("GET", "/admin"+dp, nil)
	decode(t, http.StatusOK, st, body, &disp)
	if disp.AIBrief == nil {
		t.Fatal("admin dispute view has no AI brief")
	}
	if disp.TicketID == nil {
		t.Fatal("dispute has no linked ticket")
	}
	tk := "/tickets/" + disp.TicketID.String()
	st, body = admin.do("POST", "/admin"+tk+"/messages", map[string]any{"body": "INTERNAL: provider has 3 similar complaints", "internal": true})
	decode(t, http.StatusOK, st, body, nil)
	st, body = alice.do("GET", "/support"+tk, nil)
	decode(t, http.StatusOK, st, body, nil)
	if strings.Contains(string(body), "INTERNAL:") {
		t.Fatal("customer can read an internal staff note")
	}

	if st, body = prov.do("POST", "/admin"+dp+"/resolution", map[string]any{"outcome": "refund", "refund_percent": 50, "note": "Partial refund"}); st != http.StatusForbidden {
		t.Fatalf("provider resolving = %d %s, want 403", st, body)
	}
	st, body = admin.do("POST", "/admin"+dp+"/resolution", map[string]any{"outcome": "refund", "refund_percent": 50, "note": "Two rooms skipped per both accounts; half refunded."})
	decode(t, http.StatusOK, st, body, &disp)
	if disp.Status != "resolved_refund" {
		t.Fatalf("dispute status = %s", disp.Status)
	}
	if st, body = admin.do("POST", "/admin"+dp+"/resolution", map[string]any{"outcome": "no_refund", "note": "second decision"}); st != http.StatusConflict {
		t.Fatalf("second resolution = %d %s, want 409", st, body)
	}
	if bookingStatus() != "completed" {
		t.Fatalf("booking status after partial refund = %s, want completed", bookingStatus())
	}
	waitFor(t, "refund job to pay out", func() bool {
		var refunded int64
		var status string
		_ = e.pool.QueryRow(context.Background(), `SELECT refunded_cents, status FROM payments WHERE id = $1`, pay.ID).Scan(&refunded, &status)
		return refunded == pay.AmountCents/2 && status == "partially_refunded"
	})
	var audited int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE action = 'dispute.resolved' AND entity_id = $1`, disp.ID.String()).Scan(&audited)
	if audited != 1 {
		t.Fatalf("dispute.resolved audit rows = %d, want 1", audited)
	}
}

func TestSupportTicketTriageAndPrivacy(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.login(e.fx.User("customer")), e.login(e.fx.User("customer"))
	admin := e.login(e.fx.User("admin"))

	var tk struct {
		ID       uuid.UUID `json:"id"`
		Category string    `json:"category"`
		Urgency  string    `json:"urgency"`
		AIEngine string    `json:"ai_engine"`
		AI       any       `json:"ai"`
	}
	st, body := alice.do("POST", "/support/tickets", map[string]string{"subject": "Charged twice", "body": "I was charged twice for the same booking and need my money back urgently."})
	decode(t, http.StatusCreated, st, body, &tk)
	if tk.Category != "payment" && tk.Category != "refund" {
		t.Fatalf("triage category = %q, want payment or refund", tk.Category)
	}
	if tk.AIEngine != "baseline" {
		t.Fatalf("ai_engine = %q, want baseline (no provider configured)", tk.AIEngine)
	}
	if tk.AI != nil {
		t.Fatal("customer view includes the admin-only AI panel")
	}
	if st, _ = bob.do("GET", "/support/tickets/"+tk.ID.String(), nil); st != http.StatusNotFound {
		t.Fatalf("other customer reading ticket = %d, want 404", st)
	}

	// The suggested reply is a draft for a human; it does not post or change anything.
	var before, after int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM ticket_messages WHERE ticket_id = $1`, tk.ID).Scan(&before)
	var draft struct {
		Reply  string `json:"reply"`
		Engine string `json:"engine"`
	}
	st, body = admin.do("POST", "/admin/tickets/"+tk.ID.String()+"/suggest-reply", map[string]any{})
	decode(t, http.StatusOK, st, body, &draft)
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM ticket_messages WHERE ticket_id = $1`, tk.ID).Scan(&after)
	if after != before {
		t.Fatalf("suggest-reply posted a message (%d -> %d)", before, after)
	}
	if st, _ = alice.do("POST", "/admin/tickets/"+tk.ID.String()+"/suggest-reply", map[string]any{}); st != http.StatusForbidden {
		t.Fatalf("customer requesting a staff draft = %d, want 403", st)
	}

	// Assign to an admin, refuse a non-admin assignee, then unassign.
	adminID := e.fx.User("admin")
	var upd struct {
		AssigneeID *uuid.UUID `json:"assignee_id"`
	}
	path := "/admin/tickets/" + tk.ID.String()
	st, body = admin.do("PATCH", path, map[string]any{"assignee_id": adminID})
	decode(t, http.StatusOK, st, body, &upd)
	if upd.AssigneeID == nil || *upd.AssigneeID != adminID {
		t.Fatalf("assign = %s", body)
	}
	if st, body = admin.do("PATCH", path, map[string]any{"assignee_id": e.fx.User("customer")}); st != http.StatusUnprocessableEntity && st != http.StatusBadRequest {
		t.Fatalf("assigning a customer = %d %s", st, body)
	}
	st, body = admin.do("PATCH", path, map[string]any{"unassign": true})
	decode(t, http.StatusOK, st, body, &upd)
	if upd.AssigneeID != nil {
		t.Fatalf("unassign = %s", body)
	}
}

func TestAdminSeesInactiveCategories(t *testing.T) {
	e := newEnv(t)
	cat := e.fx.Category()
	if _, err := e.pool.Exec(context.Background(), `UPDATE service_categories SET is_active = false WHERE id = $1`, cat); err != nil {
		t.Fatal(err)
	}
	has := func(c *client, path string) bool {
		st, body := c.do("GET", path, nil)
		if st != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, st, body)
		}
		return strings.Contains(string(body), cat.String())
	}
	if has(e.anon(), "/categories") {
		t.Fatal("public category list includes an inactive category")
	}
	if !has(e.login(e.fx.User("admin")), "/admin/categories") {
		t.Fatal("admin category list misses the inactive category")
	}
}

// pastBookings inserts finished bookings spread over the last n weeks (direct
// SQL: history cannot be created through the API, which only books the future).
func pastBookings(t *testing.T, pool *pgxpool.Pool, providerID, serviceID, customerID uuid.UUID, weeks int) {
	t.Helper()
	for w := 1; w <= weeks; w++ {
		for i := 0; i < 2+w%3; i++ {
			status := "completed"
			if (w+i)%7 == 0 {
				status = "cancelled"
			}
			_, err := pool.Exec(context.Background(), `INSERT INTO bookings (reference, customer_id, provider_id, service_id, service_title, starts_at, ends_at, status, price_cents, platform_fee_cents, completed_at, cancelled_at)
				SELECT $1, $2, $3, $4, 'Deep cleaning', s, s + interval '1 hour', $5, 150000, 15000,
				       CASE WHEN $5 = 'completed' THEN s + interval '1 hour' END, CASE WHEN $5 = 'cancelled' THEN s - interval '1 day' END
				FROM (SELECT date_trunc('hour', now()) - make_interval(days => $6) + make_interval(hours => $7) AS s) x`,
				fmt.Sprintf("SS-T%02d%02d", w, i), customerID, providerID, serviceID, status, w*7, i*2)
			if err != nil {
				t.Fatalf("past booking: %v", err)
			}
		}
	}
}

func TestProviderAndAdminAI(t *testing.T) {
	e := newEnv(t)
	provUser, providerID := e.fx.Provider()
	cat := e.fx.Category()
	svc := e.fx.Service(providerID, cat, "Deep cleaning")
	pastBookings(t, e.pool, providerID, svc, e.fx.User("customer"), 12)
	prov, admin := e.login(provUser), e.login(e.fx.User("admin"))

	// Forecasts keep actual and predicted values apart and say how good they are.
	var an struct {
		History  []map[string]any `json:"history"`
		Forecast struct {
			Kind   string           `json:"kind"`
			Points []map[string]any `json:"points"`
		} `json:"forecast"`
	}
	st, body := prov.do("GET", "/provider/analytics?weeks=12", nil)
	decode(t, http.StatusOK, st, body, &an)
	if len(an.History) == 0 || an.Forecast.Kind != "predicted" || len(an.Forecast.Points) == 0 {
		t.Fatalf("analytics = %s", body)
	}

	// Insights and answers are computed from this provider's own data.
	var ins struct {
		Engine   string           `json:"engine"`
		Insights []map[string]any `json:"insights"`
	}
	st, body = prov.do("GET", "/provider/insights", nil)
	decode(t, http.StatusOK, st, body, &ins)
	if ins.Engine != "baseline" || len(ins.Insights) == 0 {
		t.Fatalf("insights = %s", body)
	}
	var ans struct {
		Engine string `json:"engine"`
		Answer string `json:"answer"`
	}
	st, body = prov.do("POST", "/provider/insights/ask", map[string]string{"question": "How did my revenue change this month?"})
	decode(t, http.StatusOK, st, body, &ans)
	if !strings.Contains(ans.Answer, "৳") {
		t.Fatalf("revenue answer has no amount: %q", ans.Answer)
	}

	// The description generator never adds qualifications and warns about claimed ones.
	var gen struct {
		Description string   `json:"description"`
		Warnings    []string `json:"warnings"`
	}
	st, body = prov.do("POST", "/provider/ai/service-description", map[string]any{
		"title": "Deep cleaning", "category_id": cat, "highlights": []string{"ISO certified team", "Eco-friendly products"},
		"duration_minutes": 180, "price_cents": 450000, "location_type": "on_site", "tone": "professional", "language": "en",
	})
	decode(t, http.StatusOK, st, body, &gen)
	if len(gen.Warnings) == 0 {
		t.Fatalf("claimed certification produced no warning: %s", body)
	}
	low := strings.ToLower(gen.Description)
	for _, w := range []string{"licensed", "insured", "guarantee", "award"} {
		if strings.Contains(low, w) {
			t.Fatalf("description invents %q: %s", w, gen.Description)
		}
	}

	// Admin: the evaluation runs and is stored; settings are validated.
	var rep struct {
		Passed bool `json:"passed"`
		Suites []struct {
			Name   string `json:"name"`
			Pass   bool   `json:"pass"`
			Status string `json:"status"`
		} `json:"suites"`
	}
	st, body = admin.do("POST", "/admin/ai/eval", map[string]any{})
	decode(t, http.StatusOK, st, body, &rep)
	if !rep.Passed || len(rep.Suites) < 8 {
		t.Fatalf("eval = %s", body)
	}
	for _, s := range rep.Suites {
		// This database has one service, so the search suite cannot be measured.
		if s.Name == "search_relevance_hit_at_3" && s.Status != "skipped" {
			t.Fatalf("search suite on a near-empty catalog reported %q, want skipped", s.Status)
		}
	}
	st, body = admin.do("GET", "/admin/ai/eval", nil)
	decode(t, http.StatusOK, st, body, nil)
	if st, body = admin.do("PUT", "/admin/ai/settings", map[string]any{"daily_budget_usd": -5}); st != http.StatusUnprocessableEntity && st != http.StatusBadRequest {
		t.Fatalf("negative budget accepted: %d %s", st, body)
	}
	if st, body = admin.do("PUT", "/admin/ai/settings", map[string]any{"features": map[string]bool{"launch_missiles": true}}); st != http.StatusUnprocessableEntity && st != http.StatusBadRequest {
		t.Fatalf("unknown feature accepted: %d %s", st, body)
	}

	// Turning a feature off is honoured at once.
	st, body = admin.do("PUT", "/admin/ai/settings", map[string]any{"features": map[string]bool{"provider_insights": false}})
	decode(t, http.StatusOK, st, body, nil)
	st, body = prov.do("POST", "/provider/insights/ask", map[string]string{"question": "How many bookings did I get?"})
	if st == http.StatusOK {
		_ = json.Unmarshal(body, &struct{}{})
	}
	var off struct {
		Engine string `json:"engine"`
	}
	if st == http.StatusOK {
		decode(t, http.StatusOK, st, body, &off)
		if off.Engine == "llm" {
			t.Fatalf("disabled feature still used the LLM: %s", body)
		}
	} else if st != http.StatusServiceUnavailable && st != http.StatusForbidden {
		t.Fatalf("disabled feature returned %d %s", st, body)
	}
}

func TestProviderCreatesServiceWithoutOptionalFields(t *testing.T) {
	e := newEnv(t)
	provUser, _ := e.fx.Provider()
	prov := e.login(provUser)
	cat := e.fx.Category()
	// No tags, city or status: the server fills the defaults.
	st, body := prov.do("POST", "/provider/services", map[string]any{
		"category_id": cat, "title": "Kitchen deep cleaning", "description": "Degreasing of hob, chimney, tiles and cabinets, using our own equipment.",
		"price_cents": 350000, "duration_minutes": 120,
	})
	var svc struct {
		ID     uuid.UUID `json:"id"`
		Status string    `json:"status"`
		Tags   []string  `json:"tags"`
	}
	decode(t, http.StatusCreated, st, body, &svc)
	if svc.Status != "draft" || svc.Tags == nil {
		t.Fatalf("created service = %s", body)
	}
	// Customers cannot create services.
	cust := e.login(e.fx.User("customer"))
	if st, _ := cust.do("POST", "/provider/services", map[string]any{"category_id": cat, "title": "x"}); st != http.StatusForbidden {
		t.Fatalf("customer creating a service = %d, want 403", st)
	}
}

func TestPaymentWebhookSignatures(t *testing.T) {
	e := newEnv(t)
	post := func(body []byte, sig string) (int, []byte) {
		req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/webhooks/payments/sandbox", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Sandbox-Signature", sig)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out
	}
	body := []byte(`{"id":"evt_test_1","type":"checkout.completed","session_id":"cs_sbx_unknown","payment_id":"pi_x","created":0}`)

	// Unsigned, wrongly signed, or signed with another secret: rejected.
	for _, sig := range []string{"", "t=1,v1=deadbeef", payment.Sign("some-other-secret", time.Now(), body)} {
		if st, out := post(body, sig); st != http.StatusUnauthorized {
			t.Fatalf("signature %q accepted: %d %s", sig, st, out)
		}
	}
	// Replayed outside the tolerance window: rejected.
	if st, out := post(body, payment.Sign(e.app.Cfg.SandboxWebhookSecret, time.Now().Add(-time.Hour), body)); st != http.StatusUnauthorized {
		t.Fatalf("stale signature accepted: %d %s", st, out)
	}
	// Correctly signed but for a session this deployment never created:
	// acknowledged (so the PSP stops retrying) and recorded, nothing applied.
	if st, out := post(body, payment.Sign(e.app.Cfg.SandboxWebhookSecret, time.Now(), body)); st != http.StatusOK {
		t.Fatalf("unknown session webhook = %d %s, want 200", st, out)
	}
	var errText string
	if err := e.pool.QueryRow(context.Background(), `SELECT coalesce(error, '') FROM webhook_events WHERE event_id = 'evt_test_1'`).Scan(&errText); err != nil || errText == "" {
		t.Fatalf("ignored webhook not recorded: %q %v", errText, err)
	}
}

func TestAccessTokenErrors(t *testing.T) {
	e := newEnv(t)
	uid := e.fx.User("customer")
	c := e.login(uid)
	var me struct {
		SessionID uuid.UUID `json:"session_id"`
	}
	st, body := c.do("GET", "/auth/me", nil)
	decode(t, http.StatusOK, st, body, &me)
	p := auth.Principal{UserID: uid, Role: auth.RoleCustomer, SessionID: me.SessionID}

	bearer := func(tok string) (int, []byte) {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/me/profile", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out
	}
	valid, _, err := auth.NewTokenIssuer(e.app.Cfg.JWTSecret, time.Minute).Issue(p)
	if err != nil {
		t.Fatal(err)
	}
	if st, body := bearer(valid); st != http.StatusOK {
		t.Fatalf("valid bearer token = %d %s", st, body)
	}
	// Expired: clients refresh on this code.
	expired, _, _ := auth.NewTokenIssuer(e.app.Cfg.JWTSecret, -time.Minute).Issue(p)
	if st, body := bearer(expired); st != http.StatusUnauthorized || errCode(body) != "token_expired" {
		t.Fatalf("expired token = %d %s, want 401 token_expired", st, body)
	}
	// Signed with another key, or tampered: invalid, never expired.
	forged, _, _ := auth.NewTokenIssuer("another-secret-another-secret-another-secret", time.Minute).Issue(p)
	if st, body := bearer(forged); st != http.StatusUnauthorized || errCode(body) != "token_invalid" {
		t.Fatalf("forged token = %d %s, want 401 token_invalid", st, body)
	}
	if st, body := bearer(valid[:len(valid)-2] + "xx"); st != http.StatusUnauthorized || errCode(body) != "token_invalid" {
		t.Fatalf("tampered token = %d %s, want 401 token_invalid", st, body)
	}
	// A valid token for a revoked session is refused.
	st, body = c.do("POST", "/auth/logout", map[string]any{})
	if st != http.StatusNoContent && st != http.StatusOK {
		t.Fatalf("logout = %d %s", st, body)
	}
	if st, body := bearer(valid); st != http.StatusUnauthorized || errCode(body) != "session_revoked" {
		t.Fatalf("token of a logged-out session = %d %s, want 401 session_revoked", st, body)
	}
}

// TestRetentionAndAccountDeletion checks the data-retention job and that
// deleting an account removes or unlinks the person's AI and activity data.
func TestRetentionAndAccountDeletion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, providerID := e.fx.Provider()
	serviceID := e.fx.Service(providerID, e.fx.Category(), "AC Repair")
	userID := e.fx.User("customer")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := e.pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}

	// Old and fresh rows in each table the job prunes.
	exec(`INSERT INTO ai_tool_calls (user_id, tool, args, status, created_at) VALUES
		($1, 'search_services', '{"q":"old"}', 'ok', now() - interval '91 days'),
		($1, 'search_services', '{"q":"new"}', 'ok', now())`, userID)
	exec(`INSERT INTO recommendation_events (user_id, service_id, event, created_at) VALUES
		($1, $2, 'click', now() - interval '181 days'), ($1, $2, 'click', now())`, userID, serviceID)
	exec(`INSERT INTO jobs (kind, status, updated_at) VALUES ('test.old', 'dead', now() - interval '31 days'), ('test.new', 'dead', now())`)
	exec(`INSERT INTO webhook_events (gateway, event_id, event_type, payload, processed_at) VALUES
		('test', 'old', 'x', '{}', now() - interval '91 days'), ('test', 'new', 'x', '{}', now()),
		('test', 'unprocessed', 'x', '{}', NULL)`)
	var typ string
	if err := e.pool.QueryRow(ctx, `SELECT format_type(atttypid, atttypmod) FROM pg_attribute
		WHERE attrelid = 'embeddings'::regclass AND attname = 'embedding'`).Scan(&typ); err != nil {
		t.Fatal(err)
	}
	zeros := strings.TrimSuffix(strings.Repeat("0,", 768), ",")
	vec := "{" + zeros + "}"
	if strings.HasPrefix(typ, "vector") {
		vec = "[" + zeros + "]"
	}
	exec(`INSERT INTO embeddings (entity_type, entity_id, model, content_hash, embedding) VALUES
		('service', gen_random_uuid(), 'test', '\x00', $1), ('service', $2, 'test', '\x00', $1)
		ON CONFLICT DO NOTHING`, vec, serviceID)

	if err := e.app.EnforceRetention(ctx); err != nil {
		t.Fatalf("retention: %v", err)
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM ai_tool_calls WHERE user_id = $1`:                                                        1,
		`SELECT count(*) FROM recommendation_events WHERE user_id = $1`:                                                1,
		`SELECT count(*) FROM jobs WHERE kind LIKE 'test.%'`:                                                           1,
		`SELECT count(*) FROM webhook_events WHERE gateway = 'test'`:                                                   2,
		`SELECT count(*) FROM embeddings WHERE entity_type = 'service' AND entity_id NOT IN (SELECT id FROM services)`: 0,
		`SELECT count(*) FROM embeddings WHERE entity_type = 'service' AND entity_id = $1`:                             1,
	} {
		var got int
		if strings.Contains(q, "$1") {
			arg := any(userID)
			if strings.Contains(q, "entity_id = $1") {
				arg = serviceID
			}
			got = count(q, arg)
		} else {
			got = count(q)
		}
		if got != want {
			t.Errorf("after retention %q = %d, want %d", q, got, want)
		}
	}

	// Account deletion: personal activity is removed, tool-call audit rows
	// lose their arguments and the link to the person.
	c := e.login(userID)
	if st, body := c.do("POST", "/me/delete-account", map[string]string{"password": testPassword}); st != http.StatusNoContent {
		t.Fatalf("delete account = %d %s", st, body)
	}
	if n := count(`SELECT count(*) FROM ai_tool_calls WHERE user_id = $1 OR args::text LIKE '%new%'`, userID); n != 0 {
		t.Errorf("tool calls still linked or carrying arguments after deletion: %d", n)
	}
	if n := count(`SELECT count(*) FROM recommendation_events WHERE user_id = $1`, userID); n != 0 {
		t.Errorf("recommendation events kept after deletion: %d", n)
	}
	if n := count(`SELECT count(*) FROM users WHERE id = $1 AND status = 'deleted' AND full_name = 'Deleted user'`, userID); n != 1 {
		t.Error("user was not anonymised")
	}
}

// TestSearchAndRecommendationSwitches: the admin switches for the two
// non-LLM AI features really change behaviour.
func TestSearchAndRecommendationSwitches(t *testing.T) {
	e := newEnv(t)
	_, providerID := e.fx.Provider()
	e.fx.Service(providerID, e.fx.Category(), "AC Repair")
	admin := e.login(e.fx.User("admin"))
	cust := e.login(e.fx.User("customer"))

	searchMeta := func() (mode, notice string) {
		t.Helper()
		st, body := cust.do("GET", "/services?q=ac+repair", nil)
		if st != http.StatusOK {
			t.Fatalf("search = %d %s", st, body)
		}
		var v struct {
			Meta struct {
				Mode   string `json:"mode"`
				Notice string `json:"notice"`
			} `json:"meta"`
		}
		_ = json.Unmarshal(body, &v)
		return v.Meta.Mode, v.Meta.Notice
	}
	if mode, _ := searchMeta(); mode != "hybrid" {
		t.Fatalf("default search mode = %q, want hybrid", mode)
	}
	if st, body := admin.do("PUT", "/admin/ai/settings", map[string]any{"features": map[string]bool{"search": false, "recommendations": false}}); st != http.StatusOK {
		t.Fatalf("save settings = %d %s", st, body)
	}
	if mode, notice := searchMeta(); mode != "keyword" || !strings.Contains(notice, "turned off") {
		t.Fatalf("search with switch off: mode %q notice %q, want keyword + notice", mode, notice)
	}
	st, body := cust.do("GET", "/recommendations", nil)
	if st != http.StatusOK {
		t.Fatalf("recommendations = %d %s", st, body)
	}
	var rec struct {
		Meta struct {
			Strategy  string `json:"strategy"`
			ColdStart bool   `json:"cold_start"`
		} `json:"meta"`
	}
	_ = json.Unmarshal(body, &rec)
	if rec.Meta.Strategy != "popularity" || rec.Meta.ColdStart {
		t.Fatalf("recommendations with switch off = %+v, want popularity without cold start", rec.Meta)
	}
}

// TestRefreshTokenReuseRevokesTheSession: refresh tokens rotate, and
// presenting an already-used one (a sign of theft) ends the whole session.
func TestRefreshTokenReuseRevokesTheSession(t *testing.T) {
	e := newEnv(t)
	email := e.account(e.fx.User("customer"))
	c := e.anon()
	c.noCSRF = true
	refresh := func(token string) (int, string) {
		t.Helper()
		c.http.Jar, _ = cookiejar.New(nil) // token in the body only, like a mobile client
		st, body := c.do("POST", "/auth/refresh", map[string]string{"refresh_token": token}, "X-Client", "api")
		var v struct {
			Data struct {
				RefreshToken string `json:"refresh_token"`
			} `json:"data"`
		}
		_ = json.Unmarshal(body, &v)
		return st, v.Data.RefreshToken
	}
	st, body := c.do("POST", "/auth/login", map[string]string{"email": email, "password": testPassword}, "X-Client", "api")
	var login struct {
		Data struct {
			RefreshToken string `json:"refresh_token"`
		} `json:"data"`
	}
	decode(t, http.StatusOK, st, body, nil)
	_ = json.Unmarshal(body, &login)
	r1 := login.Data.RefreshToken
	if r1 == "" {
		t.Fatalf("login with X-Client: api returned no refresh token: %s", body)
	}

	st, r2 := refresh(r1)
	if st != http.StatusOK || r2 == "" || r2 == r1 {
		t.Fatalf("first refresh = %d (rotated %v)", st, r2 != r1)
	}
	if st, _ := refresh(r1); st != http.StatusUnauthorized {
		t.Fatalf("reusing a rotated refresh token = %d, want 401", st)
	}
	// The reuse revoked the session, so the legitimate newer token is dead too.
	if st, _ := refresh(r2); st != http.StatusUnauthorized {
		t.Fatalf("refresh after reuse detection = %d, want 401 (session revoked)", st)
	}
	if st, _ := refresh("not-a-token"); st != http.StatusUnauthorized {
		t.Fatalf("garbage refresh token = %d, want 401", st)
	}
}

// TestLoginLockout: repeated wrong passwords lock the account for a while,
// and while locked even the right password is refused.
func TestLoginLockout(t *testing.T) {
	e := newEnv(t)
	email := e.account(e.fx.User("customer"))
	c := e.anon()
	for i := 0; i < 10; i++ {
		if st, body := c.do("POST", "/auth/login", map[string]string{"email": email, "password": "wrong-password-1"}); st != http.StatusUnauthorized {
			t.Fatalf("wrong password #%d = %d %s, want 401", i+1, st, body)
		}
	}
	st, body := c.do("POST", "/auth/login", map[string]string{"email": email, "password": testPassword})
	if st != http.StatusTooManyRequests || errCode(body) != "account_locked" {
		t.Fatalf("correct password while locked = %d %s, want 429 account_locked", st, body)
	}
	// After the lock expires the right password works again.
	if _, err := e.pool.Exec(context.Background(), `UPDATE users SET locked_until = now() - interval '1 second' WHERE email = $1`, email); err != nil {
		t.Fatal(err)
	}
	if st, body := c.do("POST", "/auth/login", map[string]string{"email": email, "password": testPassword}); st != http.StatusOK {
		t.Fatalf("login after the lock expired = %d %s", st, body)
	}
}

// TestIdempotentBookingReplay: a retried POST /bookings with the same
// Idempotency-Key returns the stored response instead of booking twice.
func TestIdempotentBookingReplay(t *testing.T) {
	e := newEnv(t)
	_, providerID := e.fx.Provider()
	svc := e.fx.Service(providerID, e.fx.Category(), "Deep cleaning")
	custID := e.fx.User("customer")
	c := e.login(custID)
	loc, _ := time.LoadLocation("Asia/Dhaka")
	d := time.Now().In(loc).AddDate(0, 0, 3)
	start := time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, loc)

	post := func(key string, starts time.Time) (int, []byte, http.Header) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"service_id": svc, "starts_at": starts})
		req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/bookings", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(auth.CSRFHeader, c.csrf())
		req.Header.Set("Idempotency-Key", key)
		res, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out, res.Header
	}
	key := uuid.NewString()
	st1, body1, h1 := post(key, start)
	if st1 != http.StatusCreated || h1.Get("Idempotent-Replayed") != "" {
		t.Fatalf("first request = %d %s (replayed=%q)", st1, body1, h1.Get("Idempotent-Replayed"))
	}
	st2, body2, h2 := post(key, start)
	if st2 != st1 || !bytes.Equal(body1, body2) || h2.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay = %d replayed=%q, want the stored %d response", st2, h2.Get("Idempotent-Replayed"), st1)
	}
	if n := countBookings(t, e.pool, custID); n != 1 {
		t.Fatalf("bookings after a replay = %d, want 1", n)
	}
	// Same key, different request: a client bug, rejected.
	if st, body, _ := post(key, start.Add(2*time.Hour)); st != http.StatusUnprocessableEntity || errCode(body) != "idempotency_key_reused" {
		t.Fatalf("key reused for another request = %d %s, want 422 idempotency_key_reused", st, body)
	}
	if st, body, _ := post("short", start.Add(4*time.Hour)); st != http.StatusBadRequest && st != http.StatusUnprocessableEntity {
		t.Fatalf("too-short key = %d %s, want 400/422", st, body)
	}
}

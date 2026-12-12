package payment

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
)

// Gateway abstracts a payment service provider (PSP). ServiceSphere never sees
// card numbers: customers pay on the gateway's hosted page and the gateway
// reports the result through a signed webhook.
type Gateway interface {
	Name() string
	CreateCheckout(ctx context.Context, req CheckoutRequest) (*CheckoutSession, error)
	Refund(ctx context.Context, req RefundRequest) (gatewayRefundID string, err error)
	FetchStatus(ctx context.Context, sessionID string) (*GatewayStatus, error)
	// ParseWebhook verifies the signature and decodes the event.
	ParseWebhook(header http.Header, body []byte) (*WebhookEvent, error)
}

type CheckoutRequest struct {
	PaymentID   string
	AmountCents int64
	Currency    string
	Description string
	SuccessURL  string
	CancelURL   string
}

type CheckoutSession struct {
	SessionID string
	URL       string
}

type RefundRequest struct {
	SessionID        string
	GatewayPaymentID string
	AmountCents      int64
	IdempotencyKey   string
}

type GatewayStatus struct {
	Paid             bool
	Failed           bool
	GatewayPaymentID string
}

type WebhookEvent struct {
	ID               string
	Type             string
	SessionID        string
	GatewayPaymentID string
	Outcome          string // "succeeded" | "failed" | "" (ignored event type)
	Raw              json.RawMessage
}

var ErrBadSignature = errors.New("invalid webhook signature")

// ---------- signatures (shared scheme: "t=<unix>,v1=<hex hmac>") ----------

// Sign computes the signature header for a payload (used by the sandbox and by tests).
func Sign(secret string, ts time.Time, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.", ts.Unix())
	mac.Write(body)
	return fmt.Sprintf("t=%d,v1=%s", ts.Unix(), hex.EncodeToString(mac.Sum(nil)))
}

// VerifySignature checks an HMAC-SHA256 signature and rejects stale timestamps
// (replay protection). hmac.Equal compares in constant time.
func VerifySignature(secret, header string, body []byte, tolerance time.Duration, now time.Time) error {
	var ts int64
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts, _ = strconv.ParseInt(v, 10, 64)
		case "v1":
			sigs = append(sigs, v)
		}
	}
	if ts == 0 || len(sigs) == 0 {
		return ErrBadSignature
	}
	if d := now.Sub(time.Unix(ts, 0)); d > tolerance || d < -tolerance {
		return fmt.Errorf("%w: timestamp outside tolerance", ErrBadSignature)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.", ts)
	mac.Write(body)
	expected := mac.Sum(nil)
	for _, s := range sigs {
		got, err := hex.DecodeString(s)
		if err == nil && hmac.Equal(got, expected) {
			return nil
		}
	}
	return ErrBadSignature
}

func randomID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// ---------- Sandbox ----------

// Sandbox is an in-repo simulated PSP for development and demos. It stores its
// own sessions, renders a hosted checkout page in the frontend (/pay/sandbox/{id})
// and delivers HMAC-signed webhooks to our real webhook endpoint.
type Sandbox struct {
	pool      *pgxpool.Pool
	secret    string
	publicURL string
}

func NewSandbox(pool *pgxpool.Pool, secret, publicURL string) *Sandbox {
	return &Sandbox{pool: pool, secret: secret, publicURL: publicURL}
}

func (s *Sandbox) Name() string { return "sandbox" }

func (s *Sandbox) CreateCheckout(ctx context.Context, req CheckoutRequest) (*CheckoutSession, error) {
	id := randomID("cs_sbx_")
	if _, err := s.pool.Exec(ctx, `INSERT INTO sandbox_checkout_sessions (id, amount_cents, currency, reference, description) VALUES ($1, $2, $3, $4, $5)`,
		id, req.AmountCents, req.Currency, req.PaymentID, req.Description); err != nil {
		return nil, err
	}
	return &CheckoutSession{SessionID: id, URL: s.publicURL + "/pay/sandbox/" + id}, nil
}

func (s *Sandbox) Refund(ctx context.Context, req RefundRequest) (string, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE sandbox_checkout_sessions SET refunded_cents = refunded_cents + $2
		WHERE id = $1 AND status = 'paid' AND refunded_cents + $2 <= amount_cents`, req.SessionID, req.AmountCents)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", fmt.Errorf("sandbox: refund rejected for session %s", req.SessionID)
	}
	return randomID("re_sbx_"), nil
}

func (s *Sandbox) FetchStatus(ctx context.Context, sessionID string) (*GatewayStatus, error) {
	var status string
	if err := s.pool.QueryRow(ctx, `SELECT status FROM sandbox_checkout_sessions WHERE id = $1`, sessionID).Scan(&status); err != nil {
		return nil, err
	}
	return &GatewayStatus{Paid: status == "paid", Failed: status == "failed" || status == "expired", GatewayPaymentID: "pi_" + sessionID}, nil
}

type sandboxEvent struct {
	ID        string `json:"id"`
	Type      string `json:"type"` // checkout.completed | checkout.failed
	SessionID string `json:"session_id"`
	PaymentID string `json:"payment_intent"`
	Created   int64  `json:"created"`
}

func (s *Sandbox) ParseWebhook(header http.Header, body []byte) (*WebhookEvent, error) {
	if err := VerifySignature(s.secret, header.Get("X-Sandbox-Signature"), body, 5*time.Minute, time.Now()); err != nil {
		return nil, err
	}
	var e sandboxEvent
	if err := json.Unmarshal(body, &e); err != nil {
		return nil, fmt.Errorf("decode sandbox event: %w", err)
	}
	out := &WebhookEvent{ID: e.ID, Type: e.Type, SessionID: e.SessionID, GatewayPaymentID: e.PaymentID, Raw: body}
	switch e.Type {
	case "checkout.completed":
		out.Outcome = "succeeded"
	case "checkout.failed":
		out.Outcome = "failed"
	}
	return out, nil
}

type SandboxSession struct {
	ID          string    `json:"id"`
	AmountCents int64     `json:"amount_cents"`
	Currency    string    `json:"currency"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	PaymentID   string    `json:"payment_id"`
	CreatedAt   time.Time `json:"created_at"`
}

func (s *Sandbox) Session(ctx context.Context, id string) (*SandboxSession, error) {
	var ss SandboxSession
	err := s.pool.QueryRow(ctx, `SELECT id, amount_cents, currency, description, status, reference, created_at
		FROM sandbox_checkout_sessions WHERE id = $1`, id).Scan(&ss.ID, &ss.AmountCents, &ss.Currency, &ss.Description, &ss.Status, &ss.PaymentID, &ss.CreatedAt)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("checkout session")
	}
	return &ss, err
}

// Complete simulates the customer finishing (or failing) payment on the hosted
// page and returns the signed webhook that the PSP would send.
func (s *Sandbox) Complete(ctx context.Context, id string, succeed bool) (body []byte, signature string, err error) {
	status := "failed"
	typ := "checkout.failed"
	if succeed {
		status, typ = "paid", "checkout.completed"
	}
	tag, err := s.pool.Exec(ctx, `UPDATE sandbox_checkout_sessions SET status = $2, completed_at = now() WHERE id = $1 AND status = 'open'`, id, status)
	if err != nil {
		return nil, "", err
	}
	if tag.RowsAffected() == 0 {
		return nil, "", apperr.Conflict("session_closed", "This checkout session is no longer open.")
	}
	body, _ = json.Marshal(sandboxEvent{ID: randomID("evt_sbx_"), Type: typ, SessionID: id, PaymentID: "pi_" + id, Created: time.Now().Unix()})
	return body, Sign(s.secret, time.Now(), body), nil
}

// ---------- Stripe ----------

// Stripe implements Gateway using Stripe Checkout Sessions over plain HTTPS
// (no SDK, to keep the integration visible). It requires real test-mode keys;
// see docs/PROJECT_STATUS.md for what has and has not been verified live.
type Stripe struct {
	secretKey     string
	webhookSecret string
	baseURL       string
	client        *http.Client
}

func NewStripe(secretKey, webhookSecret string) *Stripe {
	return &Stripe{secretKey: secretKey, webhookSecret: webhookSecret, baseURL: "https://api.stripe.com/v1",
		client: &http.Client{Timeout: 20 * time.Second}}
}

// WithBaseURL points the adapter at a test server (contract tests).
func (s *Stripe) WithBaseURL(u string) *Stripe { s.baseURL = u; return s }

func (s *Stripe) Name() string { return "stripe" }

func (s *Stripe) post(ctx context.Context, path string, form url.Values, idemKey string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.SetBasicAuth(s.secretKey, "")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	return s.do(req, out)
}

func (s *Stripe) do(req *http.Request, out any) error {
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		return fmt.Errorf("stripe %s: %d %s", req.URL.Path, resp.StatusCode, e.Error.Message)
	}
	return json.Unmarshal(body, out)
}

func (s *Stripe) CreateCheckout(ctx context.Context, req CheckoutRequest) (*CheckoutSession, error) {
	f := url.Values{}
	f.Set("mode", "payment")
	f.Set("success_url", req.SuccessURL)
	f.Set("cancel_url", req.CancelURL)
	f.Set("client_reference_id", req.PaymentID)
	f.Set("metadata[payment_id]", req.PaymentID)
	f.Set("line_items[0][quantity]", "1")
	f.Set("line_items[0][price_data][currency]", strings.ToLower(req.Currency))
	f.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(req.AmountCents, 10))
	f.Set("line_items[0][price_data][product_data][name]", req.Description)
	var out struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := s.post(ctx, "/checkout/sessions", f, "checkout-"+req.PaymentID, &out); err != nil {
		return nil, err
	}
	return &CheckoutSession{SessionID: out.ID, URL: out.URL}, nil
}

func (s *Stripe) Refund(ctx context.Context, req RefundRequest) (string, error) {
	f := url.Values{}
	f.Set("payment_intent", req.GatewayPaymentID)
	f.Set("amount", strconv.FormatInt(req.AmountCents, 10))
	var out struct {
		ID string `json:"id"`
	}
	if err := s.post(ctx, "/refunds", f, req.IdempotencyKey, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

func (s *Stripe) FetchStatus(ctx context.Context, sessionID string) (*GatewayStatus, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/checkout/sessions/"+url.PathEscape(sessionID), nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(s.secretKey, "")
	var out struct {
		Status        string `json:"status"`
		PaymentStatus string `json:"payment_status"`
		PaymentIntent string `json:"payment_intent"`
	}
	if err := s.do(req, &out); err != nil {
		return nil, err
	}
	return &GatewayStatus{Paid: out.PaymentStatus == "paid", Failed: out.Status == "expired", GatewayPaymentID: out.PaymentIntent}, nil
}

func (s *Stripe) ParseWebhook(header http.Header, body []byte) (*WebhookEvent, error) {
	if err := VerifySignature(s.webhookSecret, header.Get("Stripe-Signature"), body, 5*time.Minute, time.Now()); err != nil {
		return nil, err
	}
	var e struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Data struct {
			Object struct {
				ID            string `json:"id"`
				PaymentStatus string `json:"payment_status"`
				PaymentIntent string `json:"payment_intent"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return nil, err
	}
	out := &WebhookEvent{ID: e.ID, Type: e.Type, SessionID: e.Data.Object.ID, GatewayPaymentID: e.Data.Object.PaymentIntent, Raw: body}
	switch e.Type {
	case "checkout.session.completed", "checkout.session.async_payment_succeeded":
		if e.Data.Object.PaymentStatus == "paid" {
			out.Outcome = "succeeded"
		}
	case "checkout.session.expired", "checkout.session.async_payment_failed":
		out.Outcome = "failed"
	}
	return out, nil
}

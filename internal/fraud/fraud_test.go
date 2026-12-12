package fraud_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/booking"
	"github.com/Arman9444/ServiceSphere/internal/fraud"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/testutil"
)

// TestScanFlagsExplainsAndNeverPunishes builds a customer who books six slots
// in a few minutes and cancels five of them, then checks that:
//   - both the velocity and the cancellation rules fire, with explanations;
//   - a second scan updates the open flags instead of duplicating them;
//   - a human must write a note to dismiss a flag, and the dismissal sticks;
//   - nothing is done to the account itself (no automatic suspension).
func TestScanFlagsExplainsAndNeverPunishes(t *testing.T) {
	ctx := context.Background()
	pool := testutil.NewDB(t)
	fx := testutil.NewFixtures(t, pool)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	_, providerID := fx.Provider()
	svc := fx.Service(providerID, fx.Category(), "AC repair")
	custID := fx.User("customer")
	cust := auth.Principal{UserID: custID, Role: auth.RoleCustomer}
	admin := auth.Principal{UserID: fx.User("admin"), Role: auth.RoleAdmin}
	bs := booking.NewService(pool, log, 1000)

	loc, _ := time.LoadLocation("Asia/Dhaka")
	day := time.Now().In(loc).AddDate(0, 0, 2)
	for i := 0; i < 6; i++ {
		start := time.Date(day.Year(), day.Month(), day.Day(), 9+i, 0, 0, 0, loc)
		b, err := bs.Create(ctx, cust, booking.CreateInput{ServiceID: svc, StartsAt: start})
		if err != nil {
			t.Fatalf("create booking %d: %v", i, err)
		}
		if i < 5 {
			if _, err := bs.Cancel(ctx, cust, b.ID, "changed my mind"); err != nil {
				t.Fatalf("cancel booking %d: %v", i, err)
			}
		}
	}

	fs := fraud.NewService(pool, log)
	res, err := fs.Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) > 0 {
		t.Fatalf("rules failed: %v", res.Errors)
	}
	flags, _, err := fs.List(ctx, "open", "", httpx.Pagination{Page: 1, PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	byRule := map[string]fraud.Flag{}
	for _, f := range flags {
		if f.SubjectID == custID {
			byRule[f.Rule] = f
		}
	}
	for _, rule := range []string{"booking_velocity", "customer_cancellation_abuse"} {
		f, ok := byRule[rule]
		if !ok {
			t.Fatalf("rule %s did not flag the customer; flags: %+v", rule, flags)
		}
		if f.Score <= 0 || f.Severity == "" {
			t.Fatalf("flag %s has no score/severity: %+v", rule, f)
		}
		if exp, _ := f.Details["explanation"].(string); exp == "" {
			t.Fatalf("flag %s has no explanation: %+v", rule, f.Details)
		}
	}

	// Re-scanning updates the open flags rather than piling up duplicates.
	res2, err := fs.Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Created != 0 {
		t.Fatalf("second scan created %d new flags, want 0 (updates only)", res2.Created)
	}

	// A decision needs a reason.
	flag := byRule["customer_cancellation_abuse"]
	if _, err := fs.Review(ctx, admin, flag.ID, "dismissed", ""); !apperr.IsKind(err, apperr.KindValidation) {
		t.Fatalf("dismiss without note: err = %v, want validation error", err)
	}
	if _, err := fs.Review(ctx, admin, flag.ID, "dismissed", "Customer explained: moving house"); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Review(ctx, admin, flag.ID, "confirmed", "changed my mind"); !apperr.IsKind(err, apperr.KindConflict) {
		t.Fatalf("second review: err = %v, want conflict", err)
	}
	if _, err := fs.Review(ctx, admin, uuid.New(), "dismissed", "no such flag"); !apperr.IsKind(err, apperr.KindNotFound) {
		t.Fatalf("unknown flag: err = %v, want not found", err)
	}

	// The same evidence does not re-open a dismissed flag.
	res3, err := fs.Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res3.Skipped == 0 {
		t.Fatalf("dismissed subject was not skipped: %+v", res3)
	}
	var reopened int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM fraud_flags WHERE subject_id = $1 AND rule = 'customer_cancellation_abuse' AND status = 'open'`, custID).Scan(&reopened)
	if reopened != 0 {
		t.Fatalf("dismissed flag re-opened (%d open)", reopened)
	}

	// The review is audited and the account is untouched.
	var audited int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE action = 'fraud.flag_dismissed' AND entity_id = $1`, flag.ID.String()).Scan(&audited)
	if audited != 1 {
		t.Fatalf("audit rows = %d, want 1", audited)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, custID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "active" {
		t.Fatalf("customer status = %q: fraud rules must never change an account", status)
	}
}

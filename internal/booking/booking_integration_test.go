package booking_test

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/booking"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/testutil"
)

func customer(id uuid.UUID) auth.Principal {
	return auth.Principal{UserID: id, Role: auth.RoleCustomer}
}

// nextSlot returns tomorrow 10:00 in Asia/Dhaka (inside the fixture's 09:00–17:00 hours).
func nextSlot() time.Time {
	loc, _ := time.LoadLocation("Asia/Dhaka")
	t := time.Now().In(loc).AddDate(0, 0, 1)
	return time.Date(t.Year(), t.Month(), t.Day(), 10, 0, 0, 0, loc)
}

// TestConcurrentBookingsForSameSlot is the headline concurrency test: many
// customers try to book the same provider slot at the same instant. Exactly
// one must succeed; every other request must get a clean 409 conflict.
func TestConcurrentBookingsForSameSlot(t *testing.T) {
	pool := testutil.NewDB(t)
	fx := testutil.NewFixtures(t, pool)
	_, providerID := fx.Provider()
	svcID := fx.Service(providerID, fx.Category(), "AC repair")
	bs := booking.NewService(pool, slog.New(slog.NewTextHandler(io.Discard, nil)), 1000)

	const N = 20
	customers := make([]uuid.UUID, N)
	for i := range customers {
		customers[i] = fx.User("customer")
	}
	start := nextSlot()

	var wg sync.WaitGroup
	var mu sync.Mutex
	successes, conflicts := 0, 0
	var unexpected []error
	gate := make(chan struct{})
	for i := 0; i < N; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-gate // release all goroutines at once
			_, err := bs.Create(context.Background(), customer(customers[i]), booking.CreateInput{ServiceID: svcID, StartsAt: start})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case apperr.IsKind(err, apperr.KindConflict):
				conflicts++
			default:
				unexpected = append(unexpected, err)
			}
		}(i)
	}
	close(gate)
	wg.Wait()

	if len(unexpected) > 0 {
		t.Fatalf("unexpected errors: %v", unexpected)
	}
	if successes != 1 || conflicts != N-1 {
		t.Fatalf("successes=%d conflicts=%d, want 1 and %d", successes, conflicts, N-1)
	}
	var held int
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM bookings WHERE provider_id = $1 AND status = 'pending'`, providerID).Scan(&held)
	if held != 1 {
		t.Fatalf("database holds %d bookings for the slot, want 1", held)
	}
}

// TestExclusionConstraintIsFinalGuard bypasses the service (and its row lock)
// and proves PostgreSQL itself rejects overlapping active bookings.
func TestExclusionConstraintIsFinalGuard(t *testing.T) {
	pool := testutil.NewDB(t)
	fx := testutil.NewFixtures(t, pool)
	_, providerID := fx.Provider()
	svcID := fx.Service(providerID, fx.Category(), "Plumbing")
	c1, c2 := fx.User("customer"), fx.User("customer")
	start := nextSlot()
	insert := func(customer uuid.UUID, ref string, s, e time.Time, status string) error {
		_, err := pool.Exec(context.Background(), `INSERT INTO bookings (reference, customer_id, provider_id, service_id, service_title,
			starts_at, ends_at, status, price_cents) VALUES ($1, $2, $3, $4, 'x', $5, $6, $7, 100)`, ref, customer, providerID, svcID, s, e, status)
		return err
	}
	if err := insert(c1, "T-1", start, start.Add(time.Hour), "confirmed"); err != nil {
		t.Fatal(err)
	}
	err := insert(c2, "T-2", start.Add(30*time.Minute), start.Add(90*time.Minute), "pending")
	if !database.IsExclusionViolation(err) {
		t.Fatalf("overlapping insert error = %v, want exclusion violation 23P01", err)
	}
	// Adjacent booking is fine; cancelled bookings never block.
	if err := insert(c2, "T-3", start.Add(time.Hour), start.Add(2*time.Hour), "pending"); err != nil {
		t.Fatalf("adjacent booking rejected: %v", err)
	}
	if err := insert(c2, "T-4", start, start.Add(time.Hour), "cancelled"); err != nil {
		t.Fatalf("cancelled booking blocked by constraint: %v", err)
	}
}

func TestLifecycleAndAuthorization(t *testing.T) {
	pool := testutil.NewDB(t)
	fx := testutil.NewFixtures(t, pool)
	provUser, providerID := fx.Provider()
	svcID := fx.Service(providerID, fx.Category(), "Deep cleaning")
	cust, stranger := fx.User("customer"), fx.User("customer")
	_, otherProviderID := fx.Provider()
	_ = otherProviderID
	bs := booking.NewService(pool, slog.New(slog.NewTextHandler(io.Discard, nil)), 1000)
	ctx := context.Background()
	prov := auth.Principal{UserID: provUser, Role: auth.RoleProvider}

	b, err := bs.Create(ctx, customer(cust), booking.CreateInput{ServiceID: svcID, StartsAt: nextSlot(), CustomerNotes: "gate code 42"})
	if err != nil {
		t.Fatal(err)
	}
	if b.Status != booking.StatusPending || b.PriceCents != 150000 || b.PlatformFeeCents != 15000 {
		t.Fatalf("unexpected booking: %+v", b)
	}

	// Another customer cannot see it (404, not 403).
	if _, err := bs.Get(ctx, customer(stranger), b.ID); !apperr.IsKind(err, apperr.KindNotFound) {
		t.Fatalf("stranger access: %v, want not found", err)
	}
	// Customer cannot accept their own booking.
	if _, err := bs.Transition(ctx, customer(cust), b.ID, booking.StatusAccepted, ""); !apperr.IsKind(err, apperr.KindConflict) {
		t.Fatalf("customer accept: %v, want conflict", err)
	}
	// Provider accepts.
	b, err = bs.Transition(ctx, prov, b.ID, booking.StatusAccepted, "")
	if err != nil || b.Status != booking.StatusAccepted {
		t.Fatalf("accept: %v %v", err, b)
	}
	// Provider cannot confirm (payment does that).
	if _, err := bs.Transition(ctx, prov, b.ID, booking.StatusConfirmed, ""); !apperr.IsKind(err, apperr.KindForbidden) {
		t.Fatalf("provider confirm: %v", err)
	}
	// System confirms (as the payment webhook would).
	if err := database.WithTx(ctx, pool, func(tx pgx.Tx) error {
		return booking.SystemTransition(ctx, bs, tx, b.ID, booking.StatusConfirmed, auth.SystemPrincipal, "payment succeeded")
	}); err != nil {
		t.Fatal(err)
	}
	// Starting a job is only allowed close to its start time: move the clock forward.
	if _, err := bs.Transition(ctx, prov, b.ID, booking.StatusInProgress, ""); !apperr.IsKind(err, apperr.KindConflict) {
		t.Fatalf("early start: %v, want conflict", err)
	}
	bs.SetClock(func() time.Time { return b.StartsAt.Add(-30 * time.Minute) })
	if b, err = bs.Transition(ctx, prov, b.ID, booking.StatusInProgress, ""); err != nil {
		t.Fatalf("start: %v", err)
	}
	b, err = bs.Transition(ctx, prov, b.ID, booking.StatusCompleted, "")
	if err != nil || b.Status != booking.StatusCompleted {
		t.Fatalf("complete: %v", err)
	}
	hist, err := bs.History(ctx, customer(cust), b.ID)
	if err != nil || len(hist) != 5 {
		t.Fatalf("history len=%d err=%v, want 5", len(hist), err)
	}
	var completed int
	_ = pool.QueryRow(ctx, `SELECT completed_bookings FROM provider_profiles WHERE id = $1`, providerID).Scan(&completed)
	if completed != 1 {
		t.Fatalf("completed counter = %d", completed)
	}
	var outbox int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE aggregate_id = $1`, b.ID.String()).Scan(&outbox)
	if outbox != 5 {
		t.Fatalf("outbox events = %d, want 5 (created + 4 transitions)", outbox)
	}
}

func TestSlotsReflectBookingsAndRescheduleCancel(t *testing.T) {
	pool := testutil.NewDB(t)
	fx := testutil.NewFixtures(t, pool)
	_, providerID := fx.Provider()
	svcID := fx.Service(providerID, fx.Category(), "Electrician")
	cust := fx.User("customer")
	bs := booking.NewService(pool, slog.New(slog.NewTextHandler(io.Discard, nil)), 1000)
	ctx := context.Background()
	start := nextSlot()
	date := start.Format("2006-01-02")

	before, err := bs.AvailableSlots(ctx, svcID, date)
	if err != nil {
		t.Fatal(err)
	}
	b, err := bs.Create(ctx, customer(cust), booking.CreateInput{ServiceID: svcID, StartsAt: start})
	if err != nil {
		t.Fatal(err)
	}
	after, _ := bs.AvailableSlots(ctx, svcID, date)
	// A 60-min booking at 10:00 on a 30-min grid removes 09:30, 10:00 and 10:30 starts.
	if len(before.Slots)-len(after.Slots) != 3 {
		t.Fatalf("slots before=%d after=%d, want a difference of 3", len(before.Slots), len(after.Slots))
	}
	b, err = bs.Reschedule(ctx, customer(cust), b.ID, start.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("reschedule: %v", err)
	}
	if !b.StartsAt.Equal(start.Add(3 * time.Hour)) {
		t.Fatalf("starts_at not moved: %v", b.StartsAt)
	}
	b, err = bs.Cancel(ctx, customer(cust), b.ID, "plans changed")
	if err != nil || b.Status != booking.StatusCancelled {
		t.Fatalf("cancel: %v", err)
	}
	final, _ := bs.AvailableSlots(ctx, svcID, date)
	if len(final.Slots) != len(before.Slots) {
		t.Fatalf("cancelled booking must free its slot: %d vs %d", len(final.Slots), len(before.Slots))
	}
}

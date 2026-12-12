package testutil

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Fixtures inserts minimal rows directly with SQL. Tests that exercise a
// module's own write paths should use the module's service instead.
type Fixtures struct {
	T    testing.TB
	Pool *pgxpool.Pool
	n    int
}

func NewFixtures(t testing.TB, pool *pgxpool.Pool) *Fixtures { return &Fixtures{T: t, Pool: pool} }

func (f *Fixtures) seq() int { f.n++; return f.n }

// User creates a user with role and a placeholder password hash (not loginable).
func (f *Fixtures) User(role string) uuid.UUID {
	f.T.Helper()
	var id uuid.UUID
	n := f.seq()
	err := f.Pool.QueryRow(context.Background(), `INSERT INTO users (email, password_hash, role, full_name, email_verified_at)
		VALUES ($1, '!', $2, $3, now()) RETURNING id`, fmt.Sprintf("%s%d-%s@test.local", role, n, uuid.NewString()[:6]), role, fmt.Sprintf("Test %s %d", role, n)).Scan(&id)
	if err != nil {
		f.T.Fatalf("fixture user: %v", err)
	}
	if role == "customer" {
		_, _ = f.Pool.Exec(context.Background(), `INSERT INTO customer_profiles (user_id, city) VALUES ($1, 'Dhaka')`, id)
	}
	return id
}

// Provider creates an approved provider with Mon–Sun 09:00–17:00 hours and no notice period.
func (f *Fixtures) Provider() (userID, providerID uuid.UUID) {
	f.T.Helper()
	ctx := context.Background()
	userID = f.User("provider")
	err := f.Pool.QueryRow(ctx, `INSERT INTO provider_profiles (user_id, business_name, slug, city, verification_status, verified_at, min_notice_minutes)
		VALUES ($1, $2, $3, 'Dhaka', 'approved', now(), 0) RETURNING id`, userID, fmt.Sprintf("Provider %d", f.seq()), "p-"+uuid.NewString()).Scan(&providerID)
	if err != nil {
		f.T.Fatalf("fixture provider: %v", err)
	}
	for wd := 0; wd < 7; wd++ {
		if _, err := f.Pool.Exec(ctx, `INSERT INTO provider_availability (provider_id, weekday, start_time, end_time) VALUES ($1, $2, '09:00', '17:00')`, providerID, wd); err != nil {
			f.T.Fatalf("fixture availability: %v", err)
		}
	}
	return userID, providerID
}

func (f *Fixtures) Category() uuid.UUID {
	f.T.Helper()
	var id uuid.UUID
	n := f.seq()
	if err := f.Pool.QueryRow(context.Background(), `INSERT INTO service_categories (slug, name, keywords) VALUES ($1, $2, '{repair}') RETURNING id`,
		fmt.Sprintf("cat-%d-%s", n, uuid.NewString()[:4]), fmt.Sprintf("Category %d", n)).Scan(&id); err != nil {
		f.T.Fatalf("fixture category: %v", err)
	}
	return id
}

// Service creates an active 60-minute listing priced at 1,500.00 BDT.
func (f *Fixtures) Service(providerID, categoryID uuid.UUID, title string) uuid.UUID {
	f.T.Helper()
	var id uuid.UUID
	if err := f.Pool.QueryRow(context.Background(), `INSERT INTO services (provider_id, category_id, title, slug, description, price_cents, duration_minutes, status, city)
		VALUES ($1, $2, $3, $4, $5, 150000, 60, 'active', 'Dhaka') RETURNING id`, providerID, categoryID, title, "s-"+uuid.NewString(), title+" description").Scan(&id); err != nil {
		f.T.Fatalf("fixture service: %v", err)
	}
	return id
}

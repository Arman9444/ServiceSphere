// Command seed loads clearly-labelled DEMO data: categories, an admin,
// providers with services and working hours, customers, and ~150 days of
// historical bookings, payments and reviews so dashboards, recommendations and
// AI analytics have something real to compute on.
//
//	go run ./cmd/seed            # refuses if demo data already exists
//	go run ./cmd/seed -force     # seed anyway (adds another batch of history)
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	_ "time/tzdata"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/config"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/logger"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
	"github.com/Arman9444/ServiceSphere/migrations"
)

const DemoPassword = "ServiceSphere#2026"

func main() {
	force := flag.Bool("force", false, "seed even if demo data exists")
	flag.Parse()
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if cfg.IsProduction() {
		// The demo accounts share a password that is published in this
		// repository, including an administrator. Never create them in production.
		fmt.Fprintln(os.Stderr, "seed: refusing to run with APP_ENV=production (demo accounts use a public password)")
		os.Exit(1)
	}
	log := logger.New(os.Stdout, "info", "text")
	ctx := context.Background()
	pool, err := database.Connect(ctx, cfg.DatabaseURL, 4, 1)
	if err != nil {
		log.Error("connect", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	if _, err := database.Migrate(ctx, pool, migrations.FS, log); err != nil {
		log.Error("migrate", "err", err)
		os.Exit(1)
	}
	var exists bool
	_ = pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE email = 'admin@demo.servicesphere.local')`).Scan(&exists)
	if exists && !*force {
		log.Info("demo data already present; use -force to add more")
		return
	}
	hasher := auth.NewPasswordHasher(cfg.Argon2MemoryKiB, cfg.Argon2Iterations, cfg.Argon2Parallelism)
	hash, err := hasher.Hash(DemoPassword)
	if err != nil {
		log.Error("hash", "err", err)
		os.Exit(1)
	}
	err = database.WithTx(ctx, pool, func(tx pgx.Tx) error { return seed(ctx, tx, hash, log, exists) })
	if err != nil {
		log.Error("seed failed", "err", err)
		os.Exit(1)
	}
	fmt.Println()
	fmt.Println("Demo data loaded. All demo accounts use the password:", DemoPassword)
	fmt.Println("  admin     admin@demo.servicesphere.local")
	fmt.Println("  customer  ayesha@demo.servicesphere.local (and 7 more)")
	fmt.Println("  provider  coolbreeze@demo.servicesphere.local, techmedic@demo.servicesphere.local, ...")
}

type seeder struct {
	ctx  context.Context
	tx   pgx.Tx
	rng  *rand.Rand
	loc  *time.Location
	hash string
}

func seed(ctx context.Context, tx pgx.Tx, hash string, log *slog.Logger, again bool) error {
	seed2 := uint64(2026)
	if again {
		seed2 = uint64(time.Now().UnixNano()) // a second batch must not repeat booking references
	}
	s := &seeder{ctx: ctx, tx: tx, rng: rand.New(rand.NewPCG(42, seed2)), hash: hash}
	s.loc, _ = time.LoadLocation("Asia/Dhaka")

	catIDs := map[string]uuid.UUID{}
	for i, c := range categories {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `INSERT INTO service_categories (slug, name, name_bn, icon, description, keywords, sort_order)
			VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (slug) DO UPDATE SET keywords = EXCLUDED.keywords RETURNING id`,
			c.Slug, c.Name, c.NameBN, c.Icon, c.Description, c.Keywords, i).Scan(&id)
		if err != nil {
			return fmt.Errorf("category %s: %w", c.Slug, err)
		}
		catIDs[c.Slug] = id
	}

	if !again {
		if _, err := s.user("admin@demo.servicesphere.local", "Platform Admin", "admin"); err != nil {
			return err
		}
	}
	var customerIDs []uuid.UUID
	for _, c := range customers {
		id, err := s.user(c.Email, c.Name, "customer")
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO customer_profiles (user_id, city) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, c.City); err != nil {
			return err
		}
		customerIDs = append(customerIDs, id)
	}

	type svcRef struct {
		id, provider uuid.UUID
		title        string
		price        int64
		minutes      int
		prov         providerSeed
	}
	var services []svcRef
	for _, p := range providers {
		uid, err := s.user(p.Email, p.Owner, "provider")
		if err != nil {
			return err
		}
		var pid uuid.UUID
		err = tx.QueryRow(ctx, `INSERT INTO provider_profiles (user_id, business_name, slug, bio, city, service_areas, years_experience,
			verification_status, verified_at, min_notice_minutes) VALUES ($1,$2,$3,$4,$5,$6,$7,'approved', now() - interval '200 days', 60)
			ON CONFLICT (user_id) DO UPDATE SET bio = EXCLUDED.bio RETURNING id`,
			uid, p.Business, validate.Slugify(p.Business), p.Bio, p.City, p.Areas, p.Years).Scan(&pid)
		if err != nil {
			return fmt.Errorf("provider %s: %w", p.Business, err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM provider_availability WHERE provider_id = $1`, pid); err != nil {
			return err
		}
		// Bangladesh work week: Saturday–Thursday, Friday off.
		for _, wd := range []int{0, 1, 2, 3, 4, 6} {
			if _, err := tx.Exec(ctx, `INSERT INTO provider_availability (provider_id, weekday, start_time, end_time) VALUES ($1,$2,'09:00','13:00'),($1,$2,'14:00','19:00')`, pid, wd); err != nil {
				return err
			}
		}
		for _, sv := range p.Services {
			var sid uuid.UUID
			slug := validate.Slugify(p.Business + " " + sv.Title)
			err := tx.QueryRow(ctx, `INSERT INTO services (provider_id, category_id, title, slug, description, price_cents, duration_minutes,
				location_type, city, tags, status, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'active', now() - interval '190 days')
				ON CONFLICT (slug) DO UPDATE SET description = EXCLUDED.description RETURNING id`,
				pid, catIDs[sv.Category], sv.Title, slug, sv.Description, sv.PriceTaka*100, sv.Minutes, sv.Location, p.City, sv.Tags).Scan(&sid)
			if err != nil {
				return fmt.Errorf("service %s: %w", sv.Title, err)
			}
			services = append(services, svcRef{sid, pid, sv.Title, sv.PriceTaka * 100, sv.Minutes, p})
		}
	}

	// ---- ~150 days of history with growth and weekly seasonality ----
	now := time.Now().In(s.loc)
	bookings := 0
	for _, sv := range services {
		for day := 150; day >= 1; day-- {
			date := now.AddDate(0, 0, -day)
			if date.Weekday() == time.Friday {
				continue
			}
			// Demand grows over time (+ weekend-before bump on Thursday/Saturday).
			p := 0.06 + 0.10*float64(150-day)/150
			if date.Weekday() == time.Thursday || date.Weekday() == time.Saturday {
				p *= 1.5
			}
			if s.rng.Float64() > p {
				continue
			}
			hour := []int{9, 10, 14, 15, 16, 17}[s.rng.IntN(6)]
			start := time.Date(date.Year(), date.Month(), date.Day(), hour, 0, 0, 0, s.loc)
			end := start.Add(time.Duration(sv.minutes) * time.Minute)
			cust := customerIDs[s.rng.IntN(len(customerIDs))]
			status := "completed"
			r := s.rng.Float64()
			switch {
			case r < 0.10:
				status = "cancelled"
			case r < 0.14:
				status = "expired"
			case r < 0.17:
				status = "rejected"
			}
			fee := sv.price / 10
			var bid uuid.UUID
			created := start.Add(-time.Duration(24+s.rng.IntN(96)) * time.Hour)
			err := tx.QueryRow(ctx, `INSERT INTO bookings (reference, customer_id, provider_id, service_id, service_title, starts_at, ends_at, status,
				price_cents, platform_fee_cents, accepted_at, confirmed_at, completed_at, cancelled_at, cancellation_reason, created_at)
				VALUES ($1,$2,$3,$4,$5,$6::timestamptz,$7::timestamptz,$8::text,$9,$10,
				        CASE WHEN $8 IN ('completed','cancelled') THEN $11::timestamptz + interval '2 hours' END,
				        CASE WHEN $8 = 'completed' THEN $11::timestamptz + interval '5 hours' END,
				        CASE WHEN $8 = 'completed' THEN $7::timestamptz END,
				        CASE WHEN $8 = 'cancelled' THEN $11::timestamptz + interval '20 hours' END,
				        CASE WHEN $8 = 'cancelled' THEN 'Plans changed' END, $11)
				RETURNING id`,
				ref(s.rng), cust, sv.provider, sv.id, sv.title, start, end, status, sv.price, fee, created).Scan(&bid)
			if err != nil {
				return fmt.Errorf("history booking: %w", err)
			}
			bookings++
			if _, err := tx.Exec(ctx, `INSERT INTO booking_status_history (booking_id, from_status, to_status, actor_role, reason, created_at)
				VALUES ($1, NULL, 'pending', 'customer', 'booking requested (demo history)', $2), ($1, 'pending', $3, 'system', 'demo history', $4)`,
				bid, created, status, end); err != nil {
				return err
			}
			if status != "completed" {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO payments (booking_id, customer_id, amount_cents, status, gateway, gateway_session_id, paid_at, created_at)
				VALUES ($1,$2,$3,'succeeded','sandbox',$4,$5,$5)`, bid, cust, sv.price, "cs_demo_"+bid.String(), created.Add(5*time.Hour)); err != nil {
				return err
			}
			if s.rng.Float64() < 0.7 {
				rating, text := s.review(sv.prov)
				if _, err := tx.Exec(ctx, `INSERT INTO reviews (booking_id, customer_id, provider_id, service_id, rating, comment, created_at)
					VALUES ($1,$2,$3,$4,$5,$6,$7)`, bid, cust, sv.provider, sv.id, rating, text, end.Add(3*time.Hour)); err != nil {
					return err
				}
			}
		}
	}

	// Favourites and search history give the recommender real signals.
	for i, c := range customerIDs {
		sv := services[(i*3)%len(services)]
		_, _ = tx.Exec(ctx, `INSERT INTO favorite_services (user_id, service_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, c, sv.id)
		_, _ = tx.Exec(ctx, `INSERT INTO favorite_providers (user_id, provider_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, c, sv.provider)
		for _, q := range []string{"ac not cooling", "laptop overheating", "kitchen sink leak", "deep cleaning apartment"}[i%4:] {
			_, _ = tx.Exec(ctx, `INSERT INTO search_history (user_id, query, results_count, created_at) VALUES ($1,$2,3, now() - interval '3 days')`, c, q)
		}
	}

	// Aggregates (normally maintained incrementally by the review module).
	for _, q := range []string{
		`UPDATE provider_profiles p SET rating_avg = coalesce(r.avg, 0), rating_count = coalesce(r.cnt, 0)
		 FROM (SELECT provider_id, round(avg(rating)::numeric, 2) avg, count(*) cnt FROM reviews WHERE status = 'published' GROUP BY provider_id) r
		 WHERE r.provider_id = p.id`,
		`UPDATE services s SET rating_avg = coalesce(r.avg, 0), rating_count = coalesce(r.cnt, 0)
		 FROM (SELECT service_id, round(avg(rating)::numeric, 2) avg, count(*) cnt FROM reviews WHERE status = 'published' GROUP BY service_id) r
		 WHERE r.service_id = s.id`,
		`UPDATE provider_profiles p SET completed_bookings = (SELECT count(*) FROM bookings b WHERE b.provider_id = p.id AND b.status = 'completed')`,
		`UPDATE services s SET booking_count = (SELECT count(*) FROM bookings b WHERE b.service_id = s.id AND b.status = 'completed')`,
	} {
		if _, err := tx.Exec(ctx, q); err != nil {
			return err
		}
	}
	// Index new/changed services for semantic search (handled by the worker).
	if _, err := tx.Exec(ctx, `INSERT INTO outbox_events (event_type, aggregate_type, aggregate_id, payload)
		SELECT 'service.changed', 'service', id::text, json_build_object('service_id', id) FROM services`); err != nil {
		return err
	}
	log.Info("seeded", "categories", len(categories), "providers", len(providers), "services", len(services),
		"customers", len(customerIDs), "historical_bookings", bookings)
	return nil
}

func (s *seeder) user(email, name, role string) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.tx.QueryRow(s.ctx, `INSERT INTO users (email, password_hash, role, full_name, email_verified_at, created_at)
		VALUES ($1,$2,$3,$4, now(), now() - interval '200 days')
		ON CONFLICT (email) DO UPDATE SET full_name = EXCLUDED.full_name RETURNING id`, email, s.hash, role, name).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("user %s: %w", email, err)
	}
	return id, nil
}

// review composes a review biased by the provider's strengths/weaknesses.
func (s *seeder) review(p providerSeed) (int, string) {
	rating := int(p.Quality + s.rng.NormFloat64()*0.8 + 0.5)
	rating = max(1, min(5, rating))
	var parts []string
	pick := func(list []string) string { return list[s.rng.IntN(len(list))] }
	if len(p.Strengths) > 0 && rating >= 3 {
		parts = append(parts, pick(praise[p.Strengths[s.rng.IntN(len(p.Strengths))]]))
	}
	if len(p.Weaknesses) > 0 && (rating <= 3 || s.rng.Float64() < 0.35) {
		parts = append(parts, pick(complaints[p.Weaknesses[s.rng.IntN(len(p.Weaknesses))]]))
	}
	if rating <= 2 && len(parts) < 2 {
		parts = append(parts, pick(complaints["quality"]))
	}
	if len(parts) == 0 {
		parts = append(parts, "Good service overall.")
	}
	if s.rng.Float64() < 0.3 {
		parts = append(parts, pick([]string{"Would book again.", "Recommended.", "Thanks!"}))
	}
	return rating, strings.Join(parts, " ")
}

const refAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func ref(r *rand.Rand) string {
	b := make([]byte, 6)
	for i := range b {
		b[i] = refAlphabet[r.IntN(len(refAlphabet))]
	}
	return "SS-" + string(b)
}

// Package testutil provides helpers for integration tests that need a real
// PostgreSQL database. Tests call NewDB; if TEST_DATABASE_URL is not set the
// test is skipped with an explanatory message (CI always sets it).
package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/migrations"
)

// NewDB creates a fresh, fully migrated database for one test and drops it at cleanup.
func NewDB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, _ := NewDBURL(t)
	return pool
}

// NewDBURL is NewDB that also returns the database's connection URL, for tests
// that build the whole application (app.New opens its own pool).
func NewDBURL(t testing.TB) (*pgxpool.Pool, string) {
	t.Helper()
	admin := os.Getenv("TEST_DATABASE_URL")
	if admin == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping integration test (see docs/learning-guide/14_TESTING_AND_DEBUGGING.md)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "ss_test_" + hex.EncodeToString(b)

	adminConn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("connect admin db: %v", err)
	}
	if _, err := adminConn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		adminConn.Close(ctx)
		t.Fatalf("create test database: %v", err)
	}
	adminConn.Close(ctx)

	u, err := url.Parse(admin)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	u.Path = "/" + name
	pool, err := database.Connect(ctx, u.String(), 10, 1)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	if _, err := database.Migrate(ctx, pool, migrations.FS, nil); err != nil {
		pool.Close()
		t.Fatalf("migrate: %v", err)
	}

	t.Cleanup(func() {
		pool.Close()
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		conn, err := pgx.Connect(c, admin)
		if err != nil {
			return
		}
		defer conn.Close(c)
		_, _ = conn.Exec(c, fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE)", pgx.Identifier{name}.Sanitize()))
	})
	return pool, u.String()
}

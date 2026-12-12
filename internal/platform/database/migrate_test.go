package database_test

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/testutil"
	"github.com/Arman9444/ServiceSphere/migrations"
)

func TestLoadMigrationsOrdersAndRejectsDuplicates(t *testing.T) {
	fsys := fstest.MapFS{
		"0002_b.up.sql": {Data: []byte("SELECT 2")},
		"0001_a.up.sql": {Data: []byte("SELECT 1")},
		"README.md":     {Data: []byte("ignored")},
	}
	ms, err := database.LoadMigrations(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].Version != 1 || ms[1].Version != 2 {
		t.Fatalf("unexpected order: %+v", ms)
	}

	fsys["0002_c.up.sql"] = &fstest.MapFile{Data: []byte("SELECT 3")}
	if _, err := database.LoadMigrations(fsys); err == nil {
		t.Fatal("expected duplicate version error")
	}
}

func TestMigrationsApplyAndAreIdempotent(t *testing.T) {
	pool := testutil.NewDB(t) // already migrated once
	n, err := database.Migrate(context.Background(), pool, migrations.FS, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("second run applied %d migrations, want 0", n)
	}
	var tables int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables < 30 {
		t.Fatalf("expected at least 30 tables, got %d", tables)
	}
}

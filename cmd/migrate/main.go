// Command migrate applies database migrations or prints their status.
//
//	go run ./cmd/migrate          # apply pending migrations
//	go run ./cmd/migrate status   # list migrations and whether they are applied
//	go run ./cmd/migrate createdb # create the database in DATABASE_URL if missing (no psql needed)
package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"log/slog"
	"os"
	"time"

	"github.com/Arman9444/ServiceSphere/internal/platform/config"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/logger"
	"github.com/Arman9444/ServiceSphere/migrations"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	log := logger.New(os.Stdout, "info", "text")
	slog.SetDefault(log)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if len(os.Args) > 1 && os.Args[1] == "createdb" {
		if err := createDB(ctx, cfg.DatabaseURL); err != nil {
			log.Error("createdb", "err", err)
			os.Exit(1)
		}
		return
	}
	pool, err := database.Connect(ctx, cfg.DatabaseURL, 2, 1)
	if err != nil {
		log.Error("connect", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if len(os.Args) > 1 && os.Args[1] == "status" {
		lines, err := database.MigrationStatus(ctx, pool, migrations.FS)
		if err != nil {
			log.Error("status", "err", err)
			os.Exit(1)
		}
		for _, l := range lines {
			fmt.Println(l)
		}
		return
	}
	n, err := database.Migrate(ctx, pool, migrations.FS, log)
	if err != nil {
		log.Error("migrate", "err", err)
		os.Exit(1)
	}
	log.Info("done", "applied", n)
}

// createDB connects to the "postgres" maintenance database with the same
// credentials and creates the target database when it does not exist.
func createDB(ctx context.Context, dsn string) error {
	u, err := url.Parse(dsn)
	if err != nil {
		return err
	}
	name := strings.TrimPrefix(u.Path, "/")
	u.Path = "/postgres"
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	var exists bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists); err != nil {
		return err
	}
	if exists {
		fmt.Println("database already exists:", name)
		return nil
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		return err
	}
	fmt.Println("created database:", name)
	return nil
}

// Command worker runs only the background workers (job queue, outbox
// dispatcher, scheduler) so they can be scaled independently of the API.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	_ "time/tzdata"

	"github.com/Arman9444/ServiceSphere/internal/app"
	"github.com/Arman9444/ServiceSphere/internal/platform/config"
	"github.com/Arman9444/ServiceSphere/internal/platform/logger"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	log := logger.New(os.Stdout, cfg.LogLevel, cfg.LogFormat)
	slog.SetDefault(log)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a, err := app.New(ctx, cfg, log)
	if err != nil {
		log.Error("startup", "err", err)
		os.Exit(1)
	}
	defer a.Close()
	a.RunWorkers(ctx)
}

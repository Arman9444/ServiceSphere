// Command api runs the ServiceSphere HTTP API (and, by default, the background
// workers in the same process).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	_ "time/tzdata" // embed timezone data: provider schedules need Asia/Dhaka even on minimal images

	"github.com/Arman9444/ServiceSphere/internal/app"
	"github.com/Arman9444/ServiceSphere/internal/platform/config"
	"github.com/Arman9444/ServiceSphere/internal/platform/logger"
	"github.com/Arman9444/ServiceSphere/internal/server"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := logger.New(os.Stdout, cfg.LogLevel, cfg.LogFormat)
	slog.SetDefault(log)

	// ctx is cancelled on SIGINT/SIGTERM — the start of graceful shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a, err := app.New(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer a.Close()

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           server.New(a),
		ReadHeaderTimeout: 5 * time.Second,  // slowloris protection
		ReadTimeout:       30 * time.Second, // uploads up to a few MB
		WriteTimeout:      60 * time.Second, // streaming endpoints lift this per request
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	var wg sync.WaitGroup
	workerCtx, stopWorkers := context.WithCancel(context.Background())
	if cfg.WorkersEnabled {
		wg.Add(1)
		go func() { defer wg.Done(); a.RunWorkers(workerCtx) }()
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("api listening", "addr", cfg.HTTPAddr, "env", cfg.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		stopWorkers()
		return err
	case <-ctx.Done():
	}

	// Graceful shutdown: stop accepting connections, let in-flight requests
	// finish, then stop workers (in-flight jobs complete), then close the pool.
	log.Info("shutting down", "timeout", cfg.ShutdownTimeout)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("http shutdown", "err", err)
	}
	stopWorkers()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-shutdownCtx.Done():
		log.Warn("workers did not stop before timeout")
	}
	log.Info("shutdown complete")
	return nil
}

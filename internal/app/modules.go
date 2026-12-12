package app

import (
	"context"

	"github.com/Arman9444/ServiceSphere/internal/jobs"
)

// modules holds services added on top of the core marketplace.
type modules struct{}

func (a *App) buildModules(_ context.Context) error { return nil }

func (a *App) registerModuleJobs() {}

func (a *App) modulePeriodicTasks() []jobs.Periodic { return nil }

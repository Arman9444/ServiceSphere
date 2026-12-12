// Command aieval runs the AI evaluation suites and exits non-zero if any suite
// is below its threshold, so CI can gate on it.
//
//	go run ./cmd/aieval            # offline suites + DB-backed suites (needs DATABASE_URL)
//	go run ./cmd/aieval -offline   # offline suites only, no database
//	go run ./cmd/aieval -json      # machine-readable report
//
// The DB-backed suites (search relevance, knowledge answers) measure the data
// in DATABASE_URL: run them against a seeded database (go run ./cmd/seed),
// otherwise they report "skipped" rather than a meaningless score.
//
// Without GEMINI_API_KEY / OPENAI_API_KEY every suite measures the
// deterministic baselines. The cases are hand-written by the project and serve
// as a regression guard, not as an independent benchmark.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	_ "time/tzdata"

	"github.com/Arman9444/ServiceSphere/internal/ai/eval"
	"github.com/Arman9444/ServiceSphere/internal/ai/reviewai"
	"github.com/Arman9444/ServiceSphere/internal/ai/supportai"
	"github.com/Arman9444/ServiceSphere/internal/app"
	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/platform/config"
)

func main() {
	offline := flag.Bool("offline", false, "run only the suites that need no database")
	asJSON := flag.Bool("json", false, "print the report as JSON")
	verbose := flag.Bool("v", false, "print failing cases")
	backfill := flag.Bool("backfill", true, "embed services that have no vector yet before measuring search (normally the workers do this)")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Offline: the review and support baselines need neither a database nor a
	// model provider, so they are measured too.
	deps := eval.Deps{Reviews: reviewai.New(nil), Support: supportai.New(nil)}
	if !*offline {
		cfg, err := config.Load()
		if err != nil {
			fail("config: %v", err)
		}
		cfg.WorkersEnabled = false
		a, err := app.New(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			fail("connect (use -offline to skip DB-backed suites): %v", err)
		}
		defer a.Close()
		deps = a.Ops.EvalDeps()
		// A freshly seeded database has no service vectors until the workers
		// run; without them search is keyword-only and the suite would measure
		// a state production never serves.
		if *backfill && deps.Search != nil {
			if err := deps.Search.BackfillJob(ctx, jobs.Job{}); err != nil {
				fail("embedding backfill: %v", err)
			}
		}
	}
	r := eval.Run(ctx, deps)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(r)
	} else {
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "SUITE\tENGINE\tCASES\tSKIPPED\tMETRIC\tVALUE\tTHRESHOLD\tSTATUS")
		for _, s := range r.Suites {
			fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%s\t%.3f\t%.2f\t%s\n", s.Name, s.Engine, s.Cases, s.Skipped, s.Metric, s.Value, s.Threshold, strings.ToUpper(s.Status))
		}
		_ = tw.Flush()
		if *verbose {
			for _, s := range r.Suites {
				for _, f := range s.Failures {
					fmt.Printf("  [%s] %s\n", s.Name, f)
				}
			}
		}
		fmt.Printf("\nengine=%s duration=%s passed=%v\n", r.Engine, r.Duration, r.Passed)
	}
	if !r.Passed {
		os.Exit(1)
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "aieval: "+format+"\n", args...)
	os.Exit(2)
}

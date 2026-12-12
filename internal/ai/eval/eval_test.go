package eval

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/Arman9444/ServiceSphere/internal/ai/embedding"
	"github.com/Arman9444/ServiceSphere/internal/ai/rag"
	"github.com/Arman9444/ServiceSphere/internal/ai/reviewai"
	"github.com/Arman9444/ServiceSphere/internal/ai/supportai"
	"github.com/Arman9444/ServiceSphere/internal/testutil"
	kbdocs "github.com/Arman9444/ServiceSphere/knowledge"
)

func logSuite(t *testing.T, s Suite) {
	t.Logf("%-28s %-8s %s=%.3f (threshold %.2f) %d/%d skipped=%d pass=%v", s.Name, s.Engine, s.Metric, s.Value, s.Threshold, s.Passed, s.Cases-s.Skipped, s.Skipped, s.Pass)
	for _, f := range s.Failures {
		t.Logf("    - %s", f)
	}
}

// The offline suites must meet their thresholds: they guard the baselines
// against regressions.
func TestOfflineSuites(t *testing.T) {
	ctx := context.Background()
	d := Deps{Reviews: reviewai.New(nil), Support: supportai.New(nil)}
	r := Run(ctx, d)
	for _, s := range r.Suites {
		logSuite(t, s)
		if !s.Pass {
			t.Errorf("suite %s below threshold: %.3f < %.2f", s.Name, s.Value, s.Threshold)
		}
	}
}

func TestKnowledgeSuite(t *testing.T) {
	pool := testutil.NewDB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := embedding.NewStore(ctx, pool, log, embedding.Local{})
	if err != nil {
		t.Fatal(err)
	}
	kb := rag.NewService(pool, log, nil, store)
	if _, err := kb.SyncBuiltins(ctx, kbdocs.Docs, "docs"); err != nil {
		t.Fatal(err)
	}
	s := knowledge(ctx, Deps{Knowledge: kb})
	logSuite(t, s)
	if !s.Pass {
		t.Errorf("knowledge suite below threshold: %.3f", s.Value)
	}
}

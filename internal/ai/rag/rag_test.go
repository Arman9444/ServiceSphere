package rag

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/Arman9444/ServiceSphere/internal/ai/embedding"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/testutil"
	"github.com/Arman9444/ServiceSphere/knowledge"
)

func TestParseFrontMatter(t *testing.T) {
	meta, body := ParseFrontMatter("---\ntitle: Refunds\nvisibility: provider  # who can read\n---\n# Refunds\nText")
	if meta["title"] != "Refunds" || meta["visibility"] != "provider" {
		t.Fatalf("meta = %v", meta)
	}
	if !strings.HasPrefix(body, "# Refunds") {
		t.Fatalf("body = %q", body)
	}
}

func TestChunkMarkdownRespectsHeadingsAndSize(t *testing.T) {
	long := strings.Repeat("This sentence talks about refunds and payments in detail. ", 60)
	md := "# Policy\nIntro paragraph.\n\n## Refunds\n" + long + "\n\n" + long + "\n\n## Fees\nThe fee is ten percent.\n```\n# not a heading\n```\n"
	chunks := ChunkMarkdown("Policy", md, 200, 60)
	if len(chunks) < 4 {
		t.Fatalf("expected the long section to be split, got %d chunks", len(chunks))
	}
	var sawFees bool
	for _, c := range chunks {
		if c.Tokens > 260 {
			t.Errorf("chunk too large: %d tokens", c.Tokens)
		}
		if c.Heading == "Fees" {
			sawFees = true
			if strings.Contains(c.Content, "refunds") {
				t.Error("a chunk crossed a heading boundary")
			}
			if !strings.Contains(c.Content, "# not a heading") {
				t.Error("heading inside a code block must stay content")
			}
		}
	}
	if !sawFees {
		t.Error("missing Fees chunk")
	}
	if chunks[0].Heading != "Policy" {
		t.Errorf("intro heading = %q, want the title", chunks[0].Heading)
	}
}

func TestVisibleTo(t *testing.T) {
	if got := VisibleTo(""); len(got) != 1 || got[0] != "public" {
		t.Errorf("anonymous = %v", got)
	}
	for _, v := range VisibleTo(auth.RoleCustomer) {
		if v == "provider" || v == "admin" {
			t.Errorf("customer can see %s", v)
		}
	}
	if len(VisibleTo(auth.RoleAdmin)) != 4 {
		t.Error("admin must see everything")
	}
}

func TestCitationRegexAndCoverage(t *testing.T) {
	ps := []Passage{{Title: "Cancellation and refund policy", Content: "If the customer cancels less than 24 hours before the start time, the customer receives a 50% refund."}}
	if c := coverage("what refund do I get if I cancel late?", ps); c < 0.5 {
		t.Errorf("coverage = %.2f, want >= 0.5", c)
	}
	if c := coverage("do you sell car insurance?", ps); c >= 0.5 {
		t.Errorf("off-topic coverage = %.2f, want < 0.5", c)
	}
}

// Integration: ingest the real knowledge base and check retrieval, access control and answers.
func TestKnowledgeBaseIntegration(t *testing.T) {
	pool := testutil.NewDB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := embedding.NewStore(ctx, pool, log, embedding.Local{})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool, log, nil, store)
	n, err := svc.SyncBuiltins(ctx, knowledge.Docs, "docs")
	if err != nil {
		t.Fatal(err)
	}
	if n < 8 {
		t.Fatalf("indexed %d documents, want >= 8", n)
	}
	// A second sync with unchanged files is a no-op.
	if n2, err := svc.SyncBuiltins(ctx, knowledge.Docs, "docs"); err != nil || n2 != 0 {
		t.Fatalf("resync indexed %d (err %v), want 0", n2, err)
	}

	t.Run("answers with citations", func(t *testing.T) {
		a, err := svc.Ask(ctx, nil, auth.RoleCustomer, "How much refund do I get if I cancel less than 24 hours before?")
		if err != nil {
			t.Fatal(err)
		}
		if !a.Found || a.Engine != "baseline" || len(a.Sources) == 0 {
			t.Fatalf("answer = %+v", a)
		}
		if !strings.Contains(a.Answer, "50%") || !strings.Contains(a.Answer, "[") {
			t.Errorf("answer should state 50%% with a citation: %s", a.Answer)
		}
	})

	t.Run("bangla question retrieves english policy", func(t *testing.T) {
		a, err := svc.Ask(ctx, nil, auth.RoleCustomer, "বুকিং বাতিল করলে টাকা ফেরত পাব?")
		if err != nil {
			t.Fatal(err)
		}
		if !a.Found || a.Language != "bn" || a.Sources[0].Title != "Cancellation and refund policy" {
			t.Fatalf("answer = %+v", a)
		}
	})

	t.Run("admits missing information", func(t *testing.T) {
		a, err := svc.Ask(ctx, nil, auth.RoleCustomer, "Do you offer car insurance for my vehicle?")
		if err != nil {
			t.Fatal(err)
		}
		if a.Found || len(a.Sources) != 0 {
			t.Fatalf("expected not found, got %+v", a)
		}
	})

	t.Run("visibility is enforced", func(t *testing.T) {
		q := "how should an administrator resolve disputes and fraud flags?"
		for _, role := range []auth.Role{"", auth.RoleCustomer, auth.RoleProvider} {
			ps, err := svc.Retrieve(ctx, q, role, 10)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range ps {
				if p.Visibility == "admin" || (role != auth.RoleProvider && p.Visibility == "provider") {
					t.Fatalf("role %q retrieved a %s passage: %s", role, p.Visibility, p.Title)
				}
			}
		}
		ps, err := svc.Retrieve(ctx, q, auth.RoleAdmin, 10)
		if err != nil {
			t.Fatal(err)
		}
		var sawAdmin bool
		for _, p := range ps {
			sawAdmin = sawAdmin || p.Visibility == "admin"
		}
		if !sawAdmin {
			t.Error("admin should retrieve the admin operations guide")
		}
	})

	t.Run("builtin documents are read-only", func(t *testing.T) {
		docs, _, err := svc.ListDocuments(ctx, httpxPage())
		if err != nil {
			t.Fatal(err)
		}
		admin := auth.Principal{Role: auth.RoleAdmin}
		if err := svc.DeleteDocument(ctx, admin, docs[0].ID); err == nil {
			t.Fatal("deleting a builtin document must fail")
		}
	})
}

func httpxPage() httpx.Pagination { return httpx.Pagination{Page: 1, PageSize: 50} }

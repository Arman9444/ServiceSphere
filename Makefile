# ServiceSphere developer commands. Run `make help` for the list (GNU make 4+).
# Integration tests need TEST_DATABASE_URL (a PostgreSQL server where the
# tests may create and drop databases), e.g. the compose postgres:
#   export TEST_DATABASE_URL=postgres://servicesphere:servicesphere@localhost:5432/postgres?sslmode=disable

# Recipes start with ">" instead of a tab.
.RECIPEPREFIX = >
.DEFAULT_GOAL := help
GO ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GODIRS := cmd internal knowledge

.PHONY: help
help: ## list targets
> @grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-14s %s\n", $$1, $$2}'

.PHONY: run worker migrate seed
run: ## run the API (with workers) against DATABASE_URL
> $(GO) run ./cmd/api
worker: ## run only the background workers
> $(GO) run ./cmd/worker
migrate: ## apply database migrations
> $(GO) run ./cmd/migrate
seed: ## load labelled demo data
> $(GO) run ./cmd/seed

.PHONY: fmt vet lint test test-short eval
fmt: ## format Go code
> gofmt -w $(GODIRS)
vet: ## gofmt check + go vet
> @test -z "$$(gofmt -l $(GODIRS))" || (gofmt -l $(GODIRS); echo "run: make fmt"; exit 1)
> $(GO) vet ./...
lint: vet ## vet plus staticcheck/govulncheck when installed
> -command -v staticcheck >/dev/null && staticcheck ./...
> -command -v govulncheck >/dev/null && govulncheck ./...
test: ## all Go tests (integration tests skip without TEST_DATABASE_URL)
> $(GO) test -count=1 ./...
test-short: ## tests that need no database (integration tests skip without TEST_DATABASE_URL)
> TEST_DATABASE_URL= $(GO) test -count=1 ./...
eval: ## AI evaluation suites against DATABASE_URL (exit 1 below threshold)
> $(GO) run ./cmd/aieval -v

.PHONY: web-install web-dev web-check
web-install: ## install frontend dependencies
> cd frontend && npm ci
web-dev: ## run the Next.js dev server
> cd frontend && npm run dev
web-check: ## frontend typecheck, lint, tests and build
> cd frontend && npm run typecheck && npm run lint && npm test && npm run build

.PHONY: build up down logs demo backup
build: ## build backend binaries into ./bin
> mkdir -p bin
> for c in api worker migrate seed aieval healthcheck; do $(GO) build -ldflags "-X github.com/Arman9444/ServiceSphere/internal/ops.Version=$(VERSION)" -o bin/$$c ./cmd/$$c || exit 1; done
up: ## start the full local stack in Docker
> VERSION=$(VERSION) docker compose up --build -d
down: ## stop the local stack (data volumes are kept)
> docker compose down
logs: ## follow API and worker logs
> docker compose logs -f api worker
demo: ## load demo data into the Docker stack (one-off seed container)
> docker compose --profile demo up seed
backup: ## dump the local Docker database into ./backups
> mkdir -p backups
> docker compose exec -T postgres pg_dump -U servicesphere -Fc servicesphere > backups/servicesphere_$$(date -u +%Y%m%dT%H%M%SZ).dump

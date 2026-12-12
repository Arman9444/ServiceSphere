# 15 — Docker and DevOps

> **Honesty note: read this first.**
>
> - **Has run:** the CI workflow. It passes on GitHub Actions, and part of it builds both Docker images and validates both compose files with `docker compose config`. The first two runs failed, and those failures are described under "Common mistakes" below.
> - **Has not run:** the compose stacks, the Makefile and the backup scripts. Docker and `make` are not installed on the development machine, and CI does not start the stacks.
>
> Read the compose and Makefile sections as a careful first draft, described from the files themselves.

## What problem it solves

To run ServiceSphere you need all of these, with the right versions and settings:

- PostgreSQL 17 with the `pgvector` extension
- Redis
- a mail catcher
- the migrations
- the Go API
- the Go worker
- the Next.js web app

Setting this up by hand on every laptop and server is slow and error-prone. Docker solves that problem: it is the "works on my machine" fix.

DevOps tooling also answers two more questions:

- **"Is this commit safe to merge?"** Continuous Integration (CI) builds and tests every push automatically.
- **"Are our dependencies still safe?"** Dependabot and `govulncheck` warn you when they are not.

This chapter covers building and running locally, plus CI. Chapter 16 covers production deployment and monitoring.

## How ServiceSphere does it

### 1. The map of DevOps files

| File | What it is for |
|---|---|
| `Dockerfile` | Builds **one** backend image that contains all the Go programs |
| `.dockerignore` | Keeps secrets and unrelated folders out of the backend build |
| `cmd/healthcheck/main.go` | A tiny Go HTTP probe, because the runtime image has no `curl` |
| `frontend/Dockerfile` | Builds the Next.js image |
| `docker-compose.yml` | The complete **local** stack |
| `Makefile` | Short names for common commands |
| `.env.example`, `frontend/.env.example` | Every configuration variable, documented |
| `.github/workflows/ci.yml` | CI: format, vet, build, tests, AI eval, vulnerability scan, frontend checks, image builds |
| `.github/dependabot.yml` | Automatic dependency-update pull requests |
| `deploy/`, `scripts/`, `.github/workflows/deploy.yml` | Production: see chapter 16 |

### 2. The backend image (`Dockerfile`)

The Dockerfile is a **multi-stage build**. The first stage has the full Go toolchain and compiles the programs. The second stage starts from an almost empty image and copies in only the compiled binaries.

```mermaid
flowchart LR
    subgraph build["Stage 1: golang:1.27-alpine (full toolchain)"]
        A[go.mod + go.sum] --> B[go mod download]
        C[source code] --> D["go build x6<br/>api worker migrate seed aieval healthcheck"]
        B --> D
    end
    subgraph runtime["Stage 2: distroless/static:nonroot"]
        E["/app/api (ENTRYPOINT)<br/>/app/worker<br/>/app/migrate<br/>/app/seed<br/>/app/aieval<br/>/app/healthcheck"]
    end
    D -- "COPY --from=build" --> E
```

Here is the build stage. The module path inside `-X` is shortened to `<module>` here; you can find the real one in `go.mod`.

```dockerfile
ARG GO_VERSION=1.27

FROM golang:${GO_VERSION}-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    for cmd in api worker migrate seed aieval healthcheck; do \
      go build -ldflags "-s -w -X <module>/internal/ops.Version=${VERSION}" -o /out/$cmd ./cmd/$cmd || exit 1; \
    done
RUN mkdir -p /out/data/uploads && chown -R 65532:65532 /out/data
```

Each line has a reason:

- **`CGO_ENABLED=0`** builds fully static binaries. They need no C library, which is why they can run on a "static" base image.
- **`-trimpath`** removes your local file paths from the binary. The build becomes more reproducible, and it does not leak your folder names.
- **`go.mod`/`go.sum` are copied before the source.** Docker caches each step. If only your `.go` files change, the slow `go mod download` step is reused from the cache.
- **`--mount=type=cache`** (BuildKit) keeps Go's module and build caches *between* builds, without putting them into the image.
- **`-s -w`** strips the symbol table and debug info, which makes the binaries smaller.
- **`-X …/internal/ops.Version=${VERSION}`** overwrites a Go variable at *link time*. In `internal/ops/ops.go`:

  ```go
  // Version is set at build time: -ldflags "-X <module>/internal/ops.Version=v1.2.3".
  var Version = "dev"
  ```

  This version is shown by the public `GET /api/v1/meta` and by the admin `GET /api/v1/admin/system` (chapter 16). Both read the same variable. CI passes the commit SHA, and the release workflow passes the git tag.
- **The `chown 65532`** prepares the uploads folder for the non-root user. When Docker mounts a fresh named volume there, the volume takes over that ownership, so the API can write uploaded images.

The runtime stage:

```dockerfile
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/api /out/worker /out/migrate /out/seed /out/aieval /out/healthcheck /app/
COPY --from=build --chown=65532:65532 /out/data /data
ENV HTTP_ADDR=:8080 \
    LOG_FORMAT=json \
    UPLOAD_DIR=/data/uploads
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=5s --start-period=30s --retries=3 \
  CMD ["/app/healthcheck", "http://127.0.0.1:8080/readyz"]
ENTRYPOINT ["/app/api"]
```

**Distroless** images contain CA certificates and timezone data, and almost nothing else:

- no shell
- no package manager
- no `curl`

They run as user id 65532 (`nonroot`). An attacker who breaks into the process finds very few tools to use.

Timezones matter here because provider schedules use `Asia/Dhaka`. `cmd/api/main.go` (and worker, seed and aieval) import `_ "time/tzdata"`, which embeds timezone data into the binary itself. The comment there says why: "provider schedules need Asia/Dhaka even on minimal images".

**One image, six programs.** The default `ENTRYPOINT` is the API. Compose overrides it with `entrypoint: ["/app/worker"]` or `["/app/migrate"]` to run the other programs from the same image. The Dockerfile header sums it up: "one image, six static binaries".

### 3. The health check binary (`cmd/healthcheck`)

Docker's `HEALTHCHECK` normally runs something like `curl -f http://…`. Distroless has no curl and no shell, so the project ships its own tiny probe (about 30 lines):

```go
func main() {
	url := "http://127.0.0.1:8080/healthz"
	if len(os.Args) > 1 {
		url = os.Args[1]
	}
	c := &http.Client{Timeout: 4 * time.Second}
	res, err := c.Get(url)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "status", res.StatusCode)
		os.Exit(1)
	}
}
```

Exit code 0 means healthy and 1 means unhealthy. The image points it at `/readyz`, which pings PostgreSQL and Redis (chapter 16). So "healthy" means "can actually serve requests", not just "the process is alive".

### 4. `.dockerignore`

```text
.git
.github
.env
.env.*
!.env.example
bin
data
frontend
docs
deploy
*.log
*.out
*.test
coverage.*
```

Everything listed here is left out of the **build context**, the files sent to Docker before building. This matters for three reasons:

1. **Secrets:** `COPY . .` would otherwise copy your `.env` into the image layers.
2. **Speed:** `frontend/node_modules` alone can be hundreds of megabytes, and the frontend has its own image anyway.
3. **Cache hits:** editing a doc should not invalidate the Go build cache.

A subtle point: `docs` here matches only the **top-level** `docs/` folder. There is a different folder, `knowledge/docs/`, holding the help-centre articles. `knowledge/embed.go` compiles those into the binary with `//go:embed docs/*.md`. If someone "improved" the ignore file to `**/docs`, the Go build inside Docker would fail. Ignore patterns need the same care as code.

### 5. The frontend image (`frontend/Dockerfile`)

It has three stages:

| Stage | What happens |
|---|---|
| `deps` | `npm ci --no-audit --no-fund` installs exactly what `package-lock.json` says |
| `build` | `npm run build` runs `next build`; the `postbuild` script `scripts/prepare-standalone.mjs` then copies `.next/static` and `public/` into `.next/standalone` |
| `runner` | Copies only `.next/standalone`, runs as user `nextjs` (uid 1001), and starts with `node server.js` on port 3000 |

`next.config.ts` sets `output: "standalone"`. Next.js then traces which `node_modules` files the server really needs, and the runtime image skips the full dependency tree.

One trap is spelled out in the Dockerfile comment: **`API_ORIGIN` is needed at build time *and* at run time.**

- The `/api` and `/uploads` rewrites are compiled into the build.
- Server components and the streaming (SSE) route handlers read it on every request.

Both values must match. The compose files pass `API_ORIGIN=http://api:8080` as a build argument *and* as an environment variable.

The health check uses Node's built-in `fetch`, because this image also has no curl:

```dockerfile
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD node -e "fetch('http://127.0.0.1:'+(process.env.PORT||3000)+'/').then(r=>process.exit(r.ok?0:1)).catch(()=>process.exit(1))"
```

### 6. The local stack (`docker-compose.yml`)

```mermaid
flowchart TB
    PG[(postgres<br/>pgvector/pgvector:pg17)]
    RD[(redis<br/>redis:7-alpine, no persistence)]
    MP[mailpit<br/>catches all email]
    MIG[migrate<br/>one-shot]
    API[api<br/>WORKERS_ENABLED=false]
    WK[worker<br/>/app/worker]
    WEB[web<br/>Next.js]
    SEED[seed<br/>profile: demo]

    PG -- healthy --> MIG
    RD -- healthy --> MIG
    MIG -- completed_successfully --> API
    MIG -- completed_successfully --> WK
    MIG -- completed_successfully --> SEED
    API -- healthy --> WEB
    API -. SMTP .-> MP
    WK -. SMTP .-> MP
```

| Service | Image / command | Host port | Notes |
|---|---|---|---|
| `postgres` | `pgvector/pgvector:pg17` | `127.0.0.1:5432` | Health check `pg_isready`; data in the `pgdata` volume |
| `redis` | `redis:7-alpine`, `--save "" --appendonly no` | `127.0.0.1:6379` | No persistence: Redis only holds things that can be rebuilt (chapter 08) |
| `mailpit` | `axllent/mailpit:latest` | `127.0.0.1:8025` | Web UI showing every email the app "sent" |
| `migrate` | backend image, `/app/migrate` | — | Runs once and exits (`restart: "no"`) |
| `api` | backend image, `/app/api` | `127.0.0.1:8080` | `WORKERS_ENABLED: "false"` |
| `worker` | backend image, `/app/worker` | — | `healthcheck: disable: true` |
| `web` | built from `./frontend` | `127.0.0.1:3000` | Starts after the API is healthy |
| `seed` | backend image, `/app/seed` | — | Only with `--profile demo` |

**YAML anchors keep it DRY.** The backend settings are written once under `x-backend: &backend` and reused with `<<: *backend`:

```yaml
x-backend: &backend
  build:
    context: .
    args:
      VERSION: ${VERSION:-dev}
  image: servicesphere-api:${VERSION:-dev}
  env_file:
    - path: .env
      required: false
  environment: &backend-env
    APP_ENV: ${APP_ENV:-development}
    DATABASE_URL: postgres://servicesphere:${POSTGRES_PASSWORD:-servicesphere}@postgres:5432/servicesphere?sslmode=disable
    REDIS_URL: redis://redis:6379/0
    SMTP_HOST: mailpit
    SMTP_PORT: "1025"
    # ...
```

The design decisions in this file:

- **Values from `environment:` win over `env_file:`.** Your `.env` (copied from `.env.example`) says `DATABASE_URL=…@localhost:5432/…`. Inside a container, `localhost` is the container itself, not your laptop. So the compose file overrides the host name to `postgres`, the service name. Docker's internal DNS resolves service names.
- **Ports are bound to `127.0.0.1`.** Only your own machine can reach the database and the API, not other devices on the café Wi-Fi.
- **`depends_on` with conditions** replaces "sleep 10 and hope":
  - `service_healthy` waits for a health check to pass.
  - `service_completed_successfully` waits for a one-shot container to exit with code 0.

  If a migration fails, the API never starts, and you see the failure right away.
- **Migrations run twice, on purpose.** `app.New` in `internal/app/app.go` *also* calls `database.Migrate` on every start of the API and the worker. The advisory lock from chapter 04 makes that safe. The separate `migrate` service just makes the step explicit, and a failure shows up as a failed container.
- **The API and worker are separate containers.** The API runs with `WORKERS_ENABLED=false`, and `cmd/worker` runs only the job queue, outbox dispatcher and scheduler (chapter 09). Each can be restarted or scaled on its own.
- **Why the worker's health check is disabled.** The image's `HEALTHCHECK` probes port 8080, but the worker serves no HTTP. Without `disable: true`, Docker would mark a perfectly fine worker as "unhealthy".
- **Enough time to shut down.** The backend anchor sets `stop_grace_period: 30s # > SHUTDOWN_TIMEOUT (20 s), so shutdown is not cut short`. Docker's default is 10 seconds before `SIGKILL`, which is shorter than the app's own graceful-shutdown timeout (chapter 16).
- **Demo data is opt-in.** `seed` sits under `profiles: ["demo"]`, so a normal `docker compose up` never creates the demo accounts. `cmd/seed` also refuses to run when `APP_ENV=production` ("demo accounts use a public password").
- **The data lives in named volumes** (`pgdata`, `uploads`). `docker compose down` keeps them, while `docker compose down -v` **deletes your database**.

The commands from the file header and the root README:

```bash
cp .env.example .env
docker compose up --build -d                 # web :3000, API :8080, Mailpit :8025
docker compose --profile demo run --rm seed  # optional demo data
docker compose logs -f api worker
docker compose down                          # stop; volumes kept
```

Again: these commands have **not** been run on the development machine.

### 7. The Makefile

The `Makefile` is mostly documentation you can execute. `make help` prints every target that has a `## description` comment:

| Target | Runs |
|---|---|
| `run`, `worker`, `migrate`, `seed` | `go run ./cmd/<name>` |
| `fmt` | `gofmt -w cmd internal knowledge` |
| `vet` | Fails if any file is not gofmt'ed, then `go vet ./...` |
| `lint` | `vet` plus `staticcheck` and `govulncheck` **if installed** |
| `test` | `go test -count=1 ./...` (integration tests skip without `TEST_DATABASE_URL`) |
| `test-short` | `TEST_DATABASE_URL= go test -count=1 ./...`: "tests that need no database". Clearing the variable makes every database test skip itself (chapter 14). |
| `eval` | `go run ./cmd/aieval -v` |
| `web-install`, `web-dev`, `web-check` | `npm ci`, `npm run dev`, then typecheck + lint + test + build |
| `build` | All six binaries into `./bin`, with the version set by `-X` |
| `up`, `down`, `logs`, `demo` | Docker Compose wrappers |
| `backup` | `pg_dump -Fc` from the compose Postgres into `./backups/` |

Two details are worth knowing:

```make
# Recipes start with ">" instead of a tab.
.RECIPEPREFIX = >
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
```

- **`.RECIPEPREFIX = >`** avoids the classic "missing separator" error, which happens when an editor turns a tab into spaces. The catch: this feature needs GNU make 3.82 or newer, and the header asks for "GNU make 4+". The `make` that ships with macOS is older (3.81), so macOS users need a newer GNU make installed.
- **`VERSION`** comes from `git describe`. Outside a git checkout it falls back to `dev`.

**No make on Windows?** Every target is a plain shell command. Read the recipe and run it yourself, for example `go test -count=1 ./...`.

### 8. Configuration files

The Go programs read **only environment variables** (`internal/platform/config/config.go`). They never open a `.env` file themselves. Docker Compose is what reads `.env`, for two jobs:

- substituting values such as `${POSTGRES_PASSWORD:-servicesphere}` into the compose file
- passing variables into containers via `env_file`

`.env.example` documents every variable, grouped by area: app, database/cache, auth, email, uploads, payments, AI, and compose-only. Some are marked **REQUIRED IN PRODUCTION**:

- `JWT_SECRET`, at least 32 random characters
- `COOKIE_SECURE=true`
- `SANDBOX_WEBHOOK_SECRET`, when the sandbox gateway is used

It also documents `ALLOW_SANDBOX_PAYMENTS`. Production refuses to start without these (chapter 16 shows `Config.Validate`).

`frontend/.env.example` holds only `API_ORIGIN` and `NEXT_PUBLIC_APP_NAME`, under the rule "No secrets belong in the frontend". `.gitignore` excludes `.env` and `.env.*` but keeps `.env.example`.

### 9. Continuous Integration (`.github/workflows/ci.yml`)

CI runs on every push to `main`, on every pull request, and on demand (`workflow_dispatch`). A newer push to the same branch cancels the older run (`concurrency: … cancel-in-progress: true`).

```mermaid
flowchart LR
    subgraph backend["backend (Go) + Postgres service container"]
        F[gofmt check] --> V[go vet] --> B[go build] --> T["go test -race<br/>-coverprofile"] --> C[coverage summary] --> E["AI eval on a<br/>freshly seeded DB"] --> G[govulncheck]
    end
    subgraph frontend["frontend (Next.js)"]
        N1[npm ci] --> N2[typecheck] --> N3[lint] --> N4[test] --> N5[build] --> N6["npm audit<br/>(report only)"]
    end
    backend --> D
    frontend --> D
    D["docker: build API + web images (no push),<br/>validate both compose files"]
```

Important details:

- **Real PostgreSQL, with pgvector.** The backend job starts a `pgvector/pgvector:pg17` service container and sets:

  ```yaml
  TEST_DATABASE_URL: postgres://postgres:ci-only-password@localhost:5432/postgres?sslmode=disable
  AI_PROVIDER: none
  ```

  So in CI the integration and API tests really run instead of skipping (chapter 14). The pgvector code path runs too. The development machine never ran it, because its Postgres has no `vector` extension and uses the `real[]` fallback.
- **The race detector.** CI runs `go test -race`. The local runs were made on Windows *without* the race detector (root README), so the first `-race` results will come from CI.
- **No AI keys.** `AI_PROVIDER: none` means every AI feature runs on its deterministic baseline, the same as locally.
- **AI evaluation:** `go run ./cmd/migrate createdb`, then `go run ./cmd/seed`, then `go run ./cmd/aieval -v`, against a separate `aieval` database. `aieval` exits with code 1 if a suite falls below its threshold, which fails the job. Remember that these are hand-written regression cases, not a benchmark (chapter 10).
- **`govulncheck`** reports known vulnerabilities in functions your code actually calls.
- **Coverage is printed, not enforced.** There is no minimum percentage.
- **`npm audit … || true`** is *report only*. A high-severity advisory will not fail the build.
- **Docker job:** it builds both images without pushing them, using the GitHub Actions cache. Then it validates both compose files with `docker compose config --quiet`. The production file needs its required variables, so the job passes dummy ones (`DOMAIN=example.com`, `JWT_SECRET=x`, …). That only checks the YAML and the variable substitution; nothing is started.

### 10. Dependabot (`.github/dependabot.yml`)

| Ecosystem | Folder | Schedule | Grouping |
|---|---|---|---|
| `gomod` | `/` | weekly | minor + patch grouped into one PR (`go-minor`) |
| `npm` | `/frontend` | weekly | minor + patch grouped (`npm-minor`) |
| `github-actions` | `/` | monthly | — |
| `docker` | `/` and `/frontend` | monthly | base images in both Dockerfiles |

Every Dependabot PR goes through the CI above, so an update that breaks a test is caught before it is merged.

## Why this design (and not something else)

| Choice | Alternative | Why this one |
|---|---|---|
| Distroless runtime image | `alpine` or `ubuntu` | Fewer files, no shell, non-root by default: a smaller attack surface. **Cost:** you cannot `docker exec … sh` to poke around; you debug with logs, `/admin/system`, and `docker compose exec postgres psql`. |
| One backend image, six binaries | One image per program | One build, one version tag, no drift between API and worker. **Cost:** the production image also contains `seed` and `aieval` (seed refuses to run in production). |
| Separate `migrate` step **and** migrate-on-boot | Only one of them | The explicit step gives a visible failure and correct ordering; migrate-on-boot means `go run ./cmd/api` just works in development. The advisory lock makes running both safe. |
| Separate `worker` container | Workers inside the API (the default without Docker) | Restart and scale them independently; a slow job cannot starve HTTP handlers of CPU. |
| Docker Compose | Kubernetes | One host, one file, easy to read. Kubernetes is **not** part of this project, and nothing in the repo targets it. |
| CI with a real Postgres | Mocked database | The tests that matter most (exclusion constraint, `SKIP LOCKED`, migrations) need real SQL (chapter 14). |
| Makefile | Shell scripts, Taskfile | Universally known; `make help` lists the commands. **Cost:** not available on Windows by default. |

## Common mistakes

- **Using `localhost` inside a container** to reach another container. Use the service name (`postgres`, `redis`, `api`).
- **Copying secrets into the image.** Without `.dockerignore`, `COPY . .` would bake your `.env` into a layer, and anyone with the image could read it.
- **Building the web image without `API_ORIGIN`.** The rewrites are fixed at build time, so the image would call the wrong host.
- **Expecting Docker to restart an "unhealthy" container.** Plain Docker Engine only *marks* it unhealthy. `restart: unless-stopped` acts only when the process *exits*. Health status is used by `depends_on` and by you (chapter 16).
- **`docker compose down -v`** when you only meant to stop things. It deletes the `pgdata` volume, and your database with it.
- **An overly broad `.dockerignore`** that removes files the build embeds (`knowledge/docs/*.md`).
- **Trusting "it looks right".** The first real CI run here needed three fixes, and none of them showed up on the development machine:
  - `govulncheck` flagged standard-library vulnerabilities in Go 1.27.0. The fix was the `toolchain go1.27.5` line in `go.mod`.
  - On a fresh checkout `tsc` could not find the Next.js route types. The fix was to run `next typegen` before typechecking.
  - An E2E check assumed Arial is installed, which is not true on Ubuntu.

  The compose stacks are still unexecuted and may need similar fixes.
- **Treating `npm audit || true` as a pass.** It only reports; someone has to read the output.

## Try it yourself

1. **Read, don't run:** from the `Dockerfile`, list every file that ends up in `/app` and say which program starts by default. Then explain how the `worker` service starts a different one.
2. **Build like the Dockerfile does,** without Docker:

   ```bash
   CGO_ENABLED=0 go build -trimpath -o bin/api-full ./cmd/api
   CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/api-small ./cmd/api
   ls -l bin/
   ```

   (Add `.exe` to the names on Windows.) How much do `-s -w` save?
3. **Set the version at link time.** Find the module path in `go.mod`. Build with `-ldflags "-X <module path>/internal/ops.Version=lesson15"`. Run your own copy of the API (against your own database and port) and check that `GET /api/v1/meta` shows your version. No login is needed for that endpoint.
4. **Use the probe:** with your own API running, run `go run ./cmd/healthcheck http://127.0.0.1:8080/readyz; echo $?`. Then point it at a port where nothing listens and compare the exit codes.
5. **If you have Docker:** run `docker compose config` first. It prints the merged file (anchors resolved, variables filled in) without starting anything. Then `docker compose up --build`, open Mailpit on `:8025`, register an account, and find the verification email.
6. **Map CI to local commands:** for each step in `ci.yml`, write down the command you would run on your laptop to reproduce it.

## Self-check questions

1. Why does the runtime image need its own `healthcheck` binary, and why does it probe `/readyz` rather than `/healthz`?
2. Your `.env` says `DATABASE_URL=…@localhost:5432/…`, yet the containers connect fine. Why?
3. What do `service_healthy` and `service_completed_successfully` mean, and which services use each?
4. Name three things `.dockerignore` protects you from. Why would `**/docs` break the build?
5. Which CI steps can fail the build, and which only report? (Hint: look for `|| true` and for missing thresholds.)

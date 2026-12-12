# syntax=docker/dockerfile:1.7
# ServiceSphere backend image: one image, five static binaries.
#
#   /app/api          HTTP API (also runs workers unless WORKERS_ENABLED=false)
#   /app/worker       background workers only (job queue, outbox, scheduler)
#   /app/migrate      apply database migrations and exit
#   /app/seed         load clearly labelled demo data (development/demo only)
#   /app/aieval       run the AI evaluation suites (exit 1 on failure)
#   /app/healthcheck  tiny HTTP probe used by HEALTHCHECK (no shell in the image)
#
#   docker build -t servicesphere-api .
#   docker run --env-file .env -p 8080:8080 servicesphere-api

ARG GO_VERSION=1.27

# ---- build -----------------------------------------------------------------
FROM golang:${GO_VERSION}-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    for cmd in api worker migrate seed aieval healthcheck; do \
      go build -ldflags "-s -w -X github.com/Arman9444/ServiceSphere/internal/ops.Version=${VERSION}" -o /out/$cmd ./cmd/$cmd || exit 1; \
    done
# Upload directory owned by the runtime user, so a fresh named volume mounted
# here inherits writable ownership.
RUN mkdir -p /out/data/uploads && chown -R 65532:65532 /out/data

# ---- runtime ---------------------------------------------------------------
# distroless/static: CA certificates and tzdata (the binaries also embed tzdata),
# no shell, no package manager, runs as uid 65532.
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

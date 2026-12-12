# ServiceSphere Learning Guide

This guide teaches backend engineering by walking through one real codebase: **ServiceSphere**. It is a service-booking marketplace with a Go modular-monolith backend and a Next.js frontend.

It is written for a CSE student who knows basic Go (structs, functions, slices, maps, goroutines) but has never built a production backend.

## How to read it

Every topic chapter follows the same structure:

1. **What problem it solves**: why the topic exists at all.
2. **How ServiceSphere does it**: real files and functions, with short code excerpts.
3. **Why this design**: the alternatives, and why the project did not pick them.
4. **Common mistakes**: what beginners (and sometimes seniors) get wrong.
5. **Try it yourself**: small experiments you can run.
6. **Self-check questions**: 3 to 5 questions to test your understanding.

Every file path in this guide is relative to the repository root, for example `internal/booking/service.go`. Open the file next to the chapter and read along. The code is the source of truth, so if this guide and the code ever disagree, trust the code.

## Chapters

| # | Chapter | What you will learn |
|---|---|---|
| 00 | [Project overview](00_PROJECT_OVERVIEW.md) | What ServiceSphere does, the repo layout, how to run it |
| 01 | [System architecture](01_SYSTEM_ARCHITECTURE.md) | Modular monolith, composition root, request and event flows |
| 02 | [Go backend fundamentals](02_GO_BACKEND_FUNDAMENTALS.md) | context, interfaces, errors, generics, embed, graceful shutdown |
| 03 | [HTTP and REST API](03_HTTP_AND_REST_API.md) | chi router, middleware chain, JSON envelopes, status codes |
| 04 | [Database and PostgreSQL](04_DATABASE_AND_POSTGRESQL.md) | Schema design, constraints, indexes, migrations, pgx |
| 05 | [SQL transactions and concurrency](05_SQL_TRANSACTIONS_AND_CONCURRENCY.md) | Double-booking prevention, row locks, SKIP LOCKED, idempotency |
| 06 | [Authentication and security](06_AUTHENTICATION_AND_SECURITY.md) | Argon2id, JWT, refresh rotation, cookies, CSRF, RBAC |
| 07 | [Booking and business logic](07_BOOKING_AND_BUSINESS_LOGIC.md) | Slot engine, state machine, refunds, payments |
| 08 | [Redis and caching](08_REDIS_AND_CACHING.md) | Cache-aside, rate limiting, pub/sub, in-memory fallbacks |
| 09 | [Background jobs and events](09_BACKGROUND_JOBS_AND_EVENTS.md) | Transactional outbox, Postgres job queue, retries, scheduler |
| 10 | [AI integration fundamentals](10_AI_INTEGRATION_FUNDAMENTALS.md) | LLM router, quotas, fallbacks, baselines, evaluation |
| 11 | [RAG and vector databases](11_RAG_AND_VECTOR_DATABASES.md) | Chunking, embeddings, hybrid retrieval, citations |
| 12 | [AI agents and tool calling](12_AI_AGENTS_AND_TOOL_CALLING.md) | Agent loop, argument validation, human-in-the-loop actions |
| 13 | [Recommendation and ML](13_RECOMMENDATION_AND_ML.md) | Hybrid recommender, forecasting, logistic regression, fraud rules |
| 14 | [Testing and debugging](14_TESTING_AND_DEBUGGING.md) | Unit, integration and API tests; logs; debugging tips |
| 15 | [Docker and DevOps](15_DOCKER_AND_DEVOPS.md) | Dockerfile, docker-compose, Makefile, CI status |
| 16 | [Deployment and monitoring](16_DEPLOYMENT_AND_MONITORING.md) | Production compose, Caddy, health checks, backups, what to watch |
| 17 | [Complete code walkthrough](17_COMPLETE_CODE_WALKTHROUGH.md) | One AI-assisted booking traced from HTTP request to notification |
| 18 | [Backend interview preparation](18_BACKEND_INTERVIEW_PREPARATION.md) | Realistic interview questions answered with this codebase |
| 19 | [Practice exercises](19_PRACTICE_EXERCISES.md) | Easy, medium and hard exercises that extend ServiceSphere |
| 20 | [Glossary](20_GLOSSARY.md) | Every term used in this guide |

## A suggested path

- **Week 1:** chapters 00 to 04. Get the project running and understand how a request reaches the database.
- **Week 2:** chapters 05 to 09. These cover the "production" ideas: concurrency, security, caching and background work.
- **Week 3:** chapters 10 to 13. These cover the AI and data features. They all run without any API key.
- **Week 4:** chapters 14 to 20. Then test, deploy, trace a full request, prepare for interviews and practise.

## Honest notes about the AI parts

- In development, no LLM API key is configured. Every AI feature then runs on a **deterministic baseline** made of rules, lexicons and classic algorithms. Every AI response says which engine produced it: `"engine": "llm"` or `"engine": "baseline"`.
- The default local embedder, `local:hash-concepts-v1`, is a **hashing embedder** and not a neural network.
- **pgvector is optional.** When the extension is missing, vectors are stored as `real[]` and searched in Go.
- The AI evaluation cases in `internal/ai/eval` were **written by hand by the project developers**. They are a regression guard, not an independent benchmark.

## Honest notes about testing and DevOps

- Integration and API tests need `TEST_DATABASE_URL`. Each test creates and drops its own database. Without the variable, these tests are **skipped**, not failed (chapter 14).
- The CI workflow **runs and passes** on GitHub Actions, and it builds both Docker images. The compose stacks, Makefile, backup scripts and deploy workflow have **not** been run, because Docker and `make` are not installed on the development machine. Chapters 15 and 16 describe those files as written. ServiceSphere has never been deployed.

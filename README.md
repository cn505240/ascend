# Ascend: Approval Workflow Engine

A generic approval workflow engine with an agentic AI assistant. See [`SPEC.md`](SPEC.md) for the
brief, [`SOLUTION.md`](SOLUTION.md) for the specification and design decisions, and
[`PLAN.md`](PLAN.md) for the implementation plan.

## Prerequisites

- Go 1.26+
- Docker with Compose v2
- `make`, and `psql` (optional, for `make psql`)

## Quick start

```sh
make db-up     # Postgres on localhost:5433
make migrate   # apply migrations
make run       # API on :8080
curl -i localhost:8080/healthz
```

`make` on its own lists every target. Override the database with `DATABASE_URL`.

## Layout

```
cmd/api          HTTP server (REST API + /agent/chat)
cmd/migrate      applies embedded migrations
internal/        application code
migrations/      goose SQL migrations, embedded into binaries
```

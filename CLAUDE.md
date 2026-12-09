# CLAUDE.md

Take-home case study: an approval workflow engine plus an AI agent. The brief is in `SPEC.md`;
open questions for the Q&A are in `QUESTIONS.md`.

- Stack: Go, Postgres, pgx, goose migrations (embedded via `migrations/embed.go`).
- Run `make check` (vet, lint, tests) before calling work done; build contexts in tests with
  `t.Context()`. After editing `db/queries` or `api/openapi.yaml`, run `make generate`.
- The agent must act only through service-layer tools, never the database directly, and must
  confirm before any write.
- `SOLUTION.md` is the spec (what); `PLAN.md` is the implementation plan (how). Keep both
  current as decisions change: `SOLUTION.md` is a graded deliverable.

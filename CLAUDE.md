# CLAUDE.md

Take-home case study: an approval workflow engine plus an AI agent. The brief is in `SPEC.md`;
open questions for the Q&A are in `QUESTIONS.md`.

- Stack: Go, Postgres, pgx, goose migrations (embedded via `migrations/embed.go`).
- Run `make test` before calling work done; build contexts in tests with `t.Context()`.
- The agent must act only through service-layer tools, never the database directly, and must
  confirm before any write.
- Keep `SOLUTION.md` current as decisions are made: it's a graded deliverable.

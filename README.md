# Ascend: Approval Workflow Engine

A generic approval workflow engine with an AI assistant. Organizations define approval workflows
as data: ordered stages with conditions, parallel steps, and user or group approvers with
quorum rules. Requests are routed, decided, delegated and audited through a REST API, or in
plain English through an assistant that only acts after the user confirms.

## Deliverables

| The brief asks for | Where |
|---|---|
| Source code | `cmd/`, `internal/` ([layout](#layout)) |
| Database schema and migrations | [`migrations/00002_schema.sql`](migrations/00002_schema.sql), explained in [`docs/DATA_MODEL.md`](docs/DATA_MODEL.md) |
| Test suite | `*_test.go` throughout; run with `make test` ([Testing](#testing)) |
| Setup instructions | [Setup](#setup), below |
| Architecture, design decisions, AI usage, tradeoffs, production readiness, lessons learned | [`SOLUTION.md`](SOLUTION.md), with a table mapping every requirement to its section |
| API documentation | `http://localhost:8080/docs` once running; [`api/openapi.yaml`](api/openapi.yaml) |
| Example conversations | [`SOLUTION.md` §6.8](SOLUTION.md#68-example-conversations) |

The case study brief is in [`SPEC.md`](SPEC.md). The implementation plan is in [`PLAN.md`](PLAN.md).

## Setup

You need **Go 1.26+**, **Docker** with Compose v2, and **make**. `jq` is needed for
`make demo-rest`. An **Anthropic API key** is needed for the assistant only; everything else
works without one.

```sh
echo 'ANTHROPIC_API_KEY=sk-ant-...' > .env   # optional, for the assistant; .env is gitignored
make demo                                    # Postgres, fresh schema, demo data, API on :8080
```

Then, in another terminal:

```sh
make demo-rest       # walks a full approval over the REST API, checking each step
make chat AS=sarah   # chat with the assistant as a seeded user (bob, ada, vera, ...)
open http://localhost:8080/docs
```

In the chat, try:

- As **sarah**: "I need approval for a $5,000 laptop purchase."
- As **bob**: "What's waiting for me?", then "Approve Sarah's laptop request."
- As **ada**: "Create a workflow where purchases over $10,000 require Finance approval followed
  by VP approval."

Proposed actions appear as a y/n prompt; nothing happens until you answer `y`.

## Demo data

| Person | Role | Groups |
|---|---|---|
| Sarah Chen | member | |
| Bob Martin, Mia Lopez | member | Managers |
| Frank Osei, Fiona Walsh, Femi Adeyemi | member | Finance |
| Leo Novak | member | Legal |
| Vera Ivanova | member | VP |
| Ada Admin | admin | |

Three workflows are seeded:

- **Purchase Request**: a manager; then Finance (two of three) and Legal in parallel over $10,000;
  then the VP over $50,000.
- **Expense Report**: a manager, then Finance over $1,000.
- **Time Off**: a manager.

User IDs are fixed and printed by `make seed`. To call the API yourself:

```sh
TOKEN=$(curl -s -XPOST localhost:8080/dev/token -d '{"user_id":"01900000-0000-7000-8000-000000000001"}' | jq -r .token)
curl -s localhost:8080/tasks -H "Authorization: Bearer $TOKEN"
```

Money is in integer cents. Errors are `application/problem+json` documents. Lists take `limit` and
`cursor`. [`demo.http`](demo.http) has ready-made requests for IDE REST clients.

## Configuration

| Variable | Default | |
|---|---|---|
| `ANTHROPIC_API_KEY` | from `.env` | enables `/agent/*` (otherwise those routes return 503) |
| `AGENT_MODEL` | `claude-opus-5-5` | |
| `AGENT_EFFORT` | `low` | `medium` or higher gives more reasoning in traces, but is slower |
| `AGENT_TURNS_PER_HOUR` | `30` | per-user limit on assistant turns |
| `AGENT_REFUSAL_FALLBACK` | on | set `false` if your key can't use the server-side fallback beta |
| `DATABASE_URL` | local Postgres (Makefile) | |
| `DEV_ENDPOINTS` | `true` (Makefile) | enables `POST /dev/token` and a development JWT secret |
| `JWT_SECRET` | | required when `DEV_ENDPOINTS` is off |
| `HTTP_ADDR` | `:8080` | |

## Testing

```sh
make check       # go vet, golangci-lint and every test
make test-unit   # the domain engine only; no Docker needed
```

Database tests run against real Postgres via testcontainers, with an isolated database per test.
The agent is tested with a scripted model. CI runs the same checks with the race detector and
fails if generated code is stale. [`SOLUTION.md` §7](SOLUTION.md#7-testing) lists what each layer
covers.

`make` lists every target. After editing `db/queries` or `api/openapi.yaml`, run `make generate`.

## Layout

```
api/openapi.yaml       API contract; the HTTP server is generated from it
cmd/api                the server (REST + agent)
cmd/migrate, cmd/seed  schema and demo data
cmd/chat               terminal client for the assistant
db/queries             SQL for sqlc
migrations             goose migrations
internal/domain        pure engine: fields, conditions, routing, quorum, validation
internal/app           use cases: transactions, authorization, audit
internal/agent         assistant: loop, tools, confirmation, conversations, trace
internal/llm           model interface, Claude adapter, scripted test model
internal/httpapi       generated server, handlers, middleware, errors
internal/store         generated queries, transactions
scripts/demo.sh        REST walkthrough
```

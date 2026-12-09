# Ascend: Approval Workflow Engine

A generic approval workflow engine with an agentic assistant. Workflows are data: ordered stages
with conditions, parallel steps, user or group approvers and quorum rules. Requests are routed,
decided, delegated and audited through a REST API, or in plain English through an assistant
that can only act after the user confirms.

- [`SOLUTION.md`](SOLUTION.md): the specification and design decisions (what, and why), plus
  implementation notes, example conversations, AI usage, tradeoffs, production readiness and
  lessons learned.
- [`PLAN.md`](PLAN.md): the implementation plan (how).
- [`SPEC.md`](SPEC.md): the case study brief.

## Prerequisites

| Need | For |
|---|---|
| Go 1.26+ | building, running and testing |
| Docker with Compose v2 | Postgres for the app; Postgres containers for the tests |
| `make` | the commands below |
| `jq` | `make demo-rest` only |
| An Anthropic API key | the assistant only; everything else works without one |

## Quick start

```sh
make demo
```

This starts Postgres on port 5433, recreates the schema, seeds a demo organization and runs the
API on `:8080` with development tokens enabled. Then, in another terminal:

```sh
make demo-rest                    # walk an approval end to end over REST, checking each step
open http://localhost:8080/docs   # Swagger UI for the whole API
```

To use the assistant, start the API with a key and chat in the terminal:

```sh
make reset
ANTHROPIC_API_KEY=sk-ant-... make run
make chat AS=sarah                # in another terminal; or bob, ada, vera, ...
```

Try "I need approval for a $5,000 laptop purchase", then as Bob "What's waiting for me?" and
"Approve Sarah's laptop request", and as Ada "Create a workflow where purchases over $10,000
require Finance approval followed by VP approval". Proposed actions appear as a y/n prompt;
nothing happens until you answer `y`.

`make` on its own lists every target.

## The demo organization

| Person | Role | Groups |
|---|---|---|
| Sarah Chen | member | |
| Bob Martin, Mia Lopez | member | Managers |
| Frank Osei, Fiona Walsh, Femi Adeyemi | member | Finance |
| Leo Novak | member | Legal |
| Vera Ivanova | member | VP |
| Ada Admin | admin | |

Their IDs are fixed (`make seed` prints them). Get a token with
`curl -XPOST localhost:8080/dev/token -d '{"user_id":"<id>"}'`.

Workflows:

- **Purchase Request**: Managers (any one). Then, over $10,000, Finance (two of three) and Legal
  in parallel. Then, over $50,000, the VP. Finance has escalation configured (48h) to show the
  overdue flag.
- **Expense Report**: Managers, then Finance over $1,000.
- **Time Off**: Managers.

## Using the API

Every endpoint except `/healthz`, `/readyz`, `/docs`, `/openapi.yaml` and `/dev/token` needs
`Authorization: Bearer <token>`.

```sh
TOKEN=$(curl -s -XPOST localhost:8080/dev/token -d '{"user_id":"01900000-0000-7000-8000-000000000001"}' | jq -r .token)
curl -s localhost:8080/workflow-templates -H "Authorization: Bearer $TOKEN" | jq '.items[] | {id, name}'
```

Money is integer cents. Errors are `application/problem+json` with a stable `type`. Lists are
paginated with `limit` and `cursor`. `demo.http` has ready-made requests for IDE REST clients.

## Configuration

| Variable | Default | |
|---|---|---|
| `DATABASE_URL` | set by the Makefile for local Postgres | required |
| `HTTP_ADDR` | `:8080` | |
| `DEV_ENDPOINTS` | `true` in the Makefile | enables `POST /dev/token` and a dev JWT secret |
| `JWT_SECRET` | | required unless `DEV_ENDPOINTS=true` |
| `ANTHROPIC_API_KEY` | | enables `/agent/*` (otherwise 503) |
| `AGENT_MODEL` | `claude-opus-5-5` | |
| `AGENT_EFFORT` | `low` | `low` … `max` |
| `AGENT_TURNS_PER_HOUR` | `30` | per-user limit on assistant messages |
| `AGENT_REFUSAL_FALLBACK` | on | set `false` if your key can't use the server-side fallback beta |

## Development

```sh
make check       # go vet, golangci-lint and every test
make test-unit   # tests that need no Docker (the domain engine)
make generate    # regenerate sqlc queries and the OpenAPI server after editing db/queries or api/openapi.yaml
make psql        # shell on the dev database
```

Postgres-backed tests use testcontainers: one container per test binary, and each test gets its
own database cloned from a migrated template, so tests run in parallel. The agent is tested with
a scripted model (`internal/llm/llmtest`). The Claude adapter is tested against a local mock of
the Messages API. CI (`.github/workflows/ci.yml`) checks generated code is current, then runs
vet, lint and the tests with `-race`.

## Layout

```
api/openapi.yaml          the API contract; the server is generated from it
cmd/api                   HTTP server (REST + /agent)
cmd/migrate, cmd/seed     schema and demo data
cmd/chat                  terminal client for the assistant
db/queries                SQL for sqlc
migrations                goose migrations (embedded)
internal/domain           pure engine: fields, conditions, routing, allocation, quorum, validation
internal/app              use cases: transactions, authorization, audit
internal/agent            assistant: tool loop, tools, pending actions, conversations, trace
internal/llm              model interface, Claude adapter, scripted test model
internal/httpapi          generated server, handlers, middleware, problem+json
internal/store            sqlc output and the transaction helper
internal/seed             the demo organization
scripts/demo.sh           REST walkthrough
```

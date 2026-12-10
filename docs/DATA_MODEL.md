# Data model

How Ascend stores workflows, requests and their history in PostgreSQL. The DDL is
[`migrations/00002_schema.sql`](../migrations/00002_schema.sql); this document explains it.

## The model in one picture

The schema has five areas:

| Area | Tables | What it holds |
|---|---|---|
| **Directory** | `users`, `groups`, `group_members` | Who can request and approve |
| **Definitions** | `workflow_templates`, `workflow_template_versions`, `template_stages`, `template_steps` | The blueprint: what a workflow requires |
| **Runtime** | `requests`, `request_stages`, `request_steps`, `tasks`, `decisions`, `delegations` | What is happening to each submitted request |
| **Audit** | `audit_events` | An append-only record of every change |
| **Agent** | `agent_conversations`, `agent_messages`, `agent_pending_actions`, `agent_steps` | Assistant conversations, proposed actions and what the agent did |

The central idea is **blueprint versus instance**. Definitions describe a workflow. When a
request is submitted, the engine copies the parts that apply into runtime rows: one
`request_stage` per template stage and one `request_step` per template step. From then on the
request runs entirely from its own rows. The template can change without affecting it, and its
history reads correctly forever.

```mermaid
erDiagram
    users ||--o{ group_members : "belongs to"
    groups ||--o{ group_members : has

    workflow_templates ||--|{ workflow_template_versions : "versioned as"
    workflow_template_versions ||--|{ template_stages : "ordered stages"
    template_stages ||--|{ template_steps : "parallel steps"
    template_steps }o--o| users : "approver (user)"
    template_steps }o--o| groups : "approver (group)"

    workflow_template_versions ||--o{ requests : "pinned to"
    users ||--o{ requests : submits
    requests ||--|{ request_stages : "planned route"
    template_stages ||--o{ request_stages : "copied from"
    request_stages ||--o{ request_steps : contains
    template_steps ||--o{ request_steps : "copied from"
    request_steps ||--o{ tasks : "one per approver"
    users ||--o{ tasks : "assigned to"
    tasks ||--o| decisions : "decided by"
    users ||--o{ decisions : "actor / on behalf of"
    requests |o--o| requests : supersedes

    users ||--o{ delegations : "delegator / delegate"
    requests ||--o{ audit_events : "history"
```

The agent tables hang off `users` and are covered [below](#agent).

---

## A request, row by row

This is the seeded **Purchase Request** workflow:

```
stage 0  Manager approval            always            Managers (any 1)
stage 1  Finance and Legal review    amount > $10,000  Finance (2 of 3) ∥ Legal (any 1)
stage 2  VP approval                 amount > $50,000  VP (any 1)
```

**1. Sarah submits a $12,000 laptop request.** One transaction writes:

| Table | Rows |
|---|---|
| `requests` | 1 row: `state = pending`, `fields = {"amount": 1200000, …}`, pinned to the current template version |
| `request_stages` | 3 rows: stage 0 `active`, stage 1 `planned`, stage 2 `skipped` with `skip_reason = "condition not met: Amount > $50,000.00"` |
| `request_steps` | 3 rows for the stages that apply: Manager (`active`, `required_approvals = 1`), Finance (`pending`, required 2), Legal (`pending`, required 1). The skipped stage has no steps |
| `tasks` | 2 rows: Bob and Mia, for the Manager step, `open` |
| `audit_events` | `request.submitted`, `stage.skipped`, `stage.activated`, and `task.created` twice |

The whole route is now stored. "Who approves next?" is a query, not a recalculation.

**2. Bob approves.** One transaction, holding a lock on the request row:

| Table | Change |
|---|---|
| `decisions` | 1 row: Bob, `approve`, against his task and stage 0 |
| `tasks` | Bob's task → `approved`; Mia's task → `cancelled` (`cancel_reason = step_approved`) |
| `request_steps` | Manager → `approved`; Finance and Legal → `active`, with `required_approvals` fixed now. Finance also gets a `due_at`, because it has escalation configured |
| `request_stages` | stage 0 → `approved`; stage 1 → `active` |
| `tasks` | 4 new rows: Frank, Fiona and Femi for Finance; Leo for Legal |
| `requests` | `current_stage_position = 1` |
| `audit_events` | one row for each change above |

**3. Frank has delegated to Fiona.** Fiona approves her own Finance task, then tries Frank's.
The second attempt is refused with `409 already_decided_in_stage`, and nothing is written, so one
person can't supply both of Finance's two approvals. The service checks this first, and the
unique key `(request_stage_id, actor_id)` on `decisions` guarantees it even if that check were
ever bypassed.

**4. Femi approves Finance and Leo approves Legal.** Finance reaches its 2 approvals, Legal its
1. Stage 1 is approved, and stage 2 was skipped, so the request becomes `approved` with
`completed_at` set. Had anyone rejected, the request would be `rejected` and every open task
`cancelled`.

---

## Tables

### Directory

| Table | Key columns | Notes |
|---|---|---|
| `users` | `email` (unique), `display_name`, `role` (`admin` \| `member`), `active` | The role is read on every request, so changes apply immediately. Inactive users are never given tasks |
| `groups` | `name` (unique), `description` | |
| `group_members` | PK `(group_id, user_id)` | Many-to-many |

Seeded only; the API offers read-only lookups.

### Definitions

| Table | Key columns | Notes |
|---|---|---|
| `workflow_templates` | `key` (unique slug), `name`, `description`, `active` | The stable identity. The assistant reads `description` to choose a workflow. Inactive templates take no new requests |
| `workflow_template_versions` | `template_id`, `version`, `currency`, `fields` (JSONB), `superseded_at` | **Immutable.** `fields` declares the request's inputs: name, label, type (`string`, `number`, `money`, `enum`, `boolean`), whether it's required, and enum options. A version is current while `superseded_at` is null |
| `template_stages` | `version_id`, `position`, `name`, `condition` (JSONB, nullable) | Run in `position` order. `condition` is an expression tree, e.g. `{"field":"amount","op":"gt","value":1000000}`. No condition means the stage always applies |
| `template_steps` | `stage_id`, `position`, `approver_type` + `approver_user_id` \| `approver_group_id`, `approval_rule` (`any` \| `count` \| `all`), `approval_count`, `escalate_after_minutes`, `escalate_to_*` | The steps of a stage run in parallel. The approver columns are a tagged union, kept consistent by CHECK constraints |

### Runtime

| Table | Key columns | Notes |
|---|---|---|
| `requests` | `template_version_id`, `requester_id`, `title`, `fields` (JSONB), `state`, `current_stage_position`, `supersedes_request_id` | `fields` holds validated values; money is integer cents. `supersedes_request_id` links a resubmission to the request that was sent back for changes |
| `request_stages` | `request_id`, `template_stage_id`, `position`, `name`, `state`, `skip_reason` | One per template stage, including skipped ones, so the full route and the reasons are visible. `name` is copied, so history survives template changes |
| `request_steps` | `request_stage_id`, `template_step_id`, `name`, `required_approvals`, `state`, `due_at` | `required_approvals` is fixed when the stage starts (for `all`, the number of eligible members then) |
| `tasks` | `request_step_id`, `assignee_id`, `state`, `cancel_reason` | **One per eligible approver**. The requester is never given a task. Someone eligible for two steps in one stage gets a single task, for the first step |
| `decisions` | `task_id` (unique), `request_stage_id`, `actor_id`, `on_behalf_of_id`, `outcome`, `comment` | Immutable. `actor_id` is who acted; `on_behalf_of_id` is set when a delegate acted on someone else's task |
| `delegations` | `delegator_id`, `delegate_id`, `starts_at`, `ends_at`, `revoked_at` | Checked when the delegate acts, so tasks are never reassigned. Revoking sets `revoked_at` rather than deleting |

### Audit

| Table | Key columns | Notes |
|---|---|---|
| `audit_events` | `occurred_at`, `actor_id`, `on_behalf_of_id`, `source` (`api` \| `agent`), `conversation_id`, `action`, `entity_type`, `entity_id`, `request_id`, `before`, `after`, `trace_id` | Written in the **same transaction** as the change it records. A trigger rejects UPDATE and DELETE. `id` is an identity column, so it gives a total order |

Actions include `request.submitted`, `stage.skipped`, `stage.activated`, `task.created`,
`task.decided`, `step.approved`, `stage.approved`, `task.cancelled`, `request.completed`,
`request.withdrawn`, `delegation.created`, `delegation.revoked`, `template.created`,
`template.version_created`, `template.deactivated` and `agent_action.*`.

### Agent

| Table | Key columns | Notes |
|---|---|---|
| `agent_conversations` | `user_id` | Owned by one user |
| `agent_messages` | `conversation_id`, `seq`, `role`, `content` (JSONB) | The exact Messages API content blocks, replayed verbatim on the next turn. Written only when a turn succeeds |
| `agent_pending_actions` | `conversation_id`, `user_id`, `tool`, `args`, `preview`, `status`, `result`, `expires_at` | A write the assistant proposed. Only the user's confirmation executes `args`. `status`: `pending` → `executed` \| `failed` \| `expired` \| `cancelled` |
| `agent_steps` | `conversation_id`, `user_id`, `turn_id`, `kind` (`llm_call` \| `tool_call`), `input`, `output`, `error`, `attempt`, tokens, `stop_reason`, `thinking_summary` | The trace: every model call (each retry attempt separately) and every tool call. Also counts turns for the rate limit |

---

## State machines

```
request        pending ──▶ approved | rejected | changes_requested | withdrawn   (all terminal)

request_stage  planned ──▶ active ──▶ approved | rejected | changes_requested | cancelled
               skipped (decided at submission; never changes)

request_step   pending ──▶ active ──▶ approved | rejected | changes_requested | cancelled

task           open ──▶ approved | rejected | changes_requested | cancelled
```

Each column's CHECK constraint lists the allowed values. Which transitions are legal is
enforced by the engine, because every change happens under a lock on the request row.

---

## Rules the database enforces

The application checks these too. The database is the backstop if application code is ever
wrong.

| Rule | Mechanism |
|---|---|
| One person, one decision per stage, even acting for someone else | `UNIQUE (request_stage_id, actor_id)` on `decisions` |
| A task is decided at most once | `UNIQUE (task_id)` on `decisions` |
| One task per person per step | `UNIQUE (request_step_id, assignee_id)` on `tasks` |
| Exactly one current version per template | partial unique index on `workflow_template_versions (template_id) WHERE superseded_at IS NULL` |
| A step's approver is a user or a group, never both | CHECK on `template_steps` |
| `count` rules have a count; others don't | CHECK on `template_steps` |
| Single-user approvers use the `any` rule | CHECK on `template_steps` |
| Escalation is fully configured or absent | CHECK on `template_steps` |
| You can't delegate to yourself; delegations end after they start | CHECKs on `delegations` |
| At most one open proposed action per conversation | partial unique index on `agent_pending_actions (conversation_id) WHERE status = 'pending'` |
| The audit trail can't be changed | `BEFORE UPDATE OR DELETE` trigger on `audit_events` |
| Every reference is real | foreign keys throughout |

---

## Indexes and the queries they serve

| Index | Query |
|---|---|
| `tasks_inbox`: `(assignee_id, created_at DESC, id DESC) WHERE state = 'open'` | The approval inbox, paginated. Partial, so closed tasks cost nothing |
| `delegations_active`: `(delegate_id, starts_at, ends_at) WHERE revoked_at IS NULL` | "Whose tasks can I act on right now?", for the inbox and authorization |
| `requests_by_requester`: `(requester_id, created_at DESC, id DESC)` | My requests, paginated |
| `requests_list`, `workflow_templates_list`, `delegations_by_delegator` | Admin and owner lists, paginated |
| `request_steps_due`: `(due_at) WHERE state = 'active' AND due_at IS NOT NULL` | Overdue steps: the inbox flag now, and the escalation job later |
| `audit_events_by_request`: `(request_id, id)` | A request's audit timeline, in order |
| `audit_events_by_entity`: `(entity_type, entity_id, id)` | The history of a template or delegation |
| `decisions_by_request`, `tasks_by_request` | Rendering a request's full detail |
| `agent_steps_by_turn`, `agent_steps_by_user` | The trace view; the per-user rate limit |

Every list is ordered by `(created_at, id)`, so keyset pagination is an index range scan. IDs
are UUIDv7, which are time-ordered, so new rows append to the end of the B-tree.

---

## Design choices

| Choice | Why | Rejected alternative |
|---|---|---|
| Stages of parallel steps | Covers sequential, conditional, parallel and quorum approvals while staying easy to validate and preview | A general graph: more expressive, but harder to validate, explain and render for one day's work |
| Normalised definitions (stage and step rows) | Real foreign keys to approvers; "which workflows use Finance?" is a join | One JSON document per version: simpler writes, but no referential integrity |
| Immutable versions, requests pinned to one | In-flight requests keep their rules; the history stays true | Editing in place: changes would silently alter requests in flight |
| Route stored at submission | Deterministic and auditable; "who's next" is a lookup | Recomputing from the template on each decision |
| One task per approver | Exact quorum counting, an indexed inbox, a record of who could act | One task per group: can't count "2 of Finance" or show it in personal inboxes |
| Delegation resolved when acting | Covers existing tasks; lapses by itself; no task rewriting | Copying tasks to the delegate: misses tasks created earlier and needs cleanup |
| Fields as JSONB with declared types | Each workflow defines its own inputs without schema changes | A column per field (not generic), or entity-attribute-value tables (awkward to query) |
| Integer cents for money | No floating-point rounding | Decimal or float amounts |
| Audit in the same transaction, append-only | The trail can't drift from the data or be edited | Asynchronous events: eventually consistent, and can lose events |

## Not yet modelled

- **Multi-tenancy:** an `org_id` on every table, with composite foreign keys or row-level
  security.
- **Automatic escalation:** an `escalated_at` column on `request_steps`, and `system` as an
  audit source.
- **Notifications:** an outbox table written alongside `audit_events`.

The design for each is in [`SOLUTION.md` §10](../SOLUTION.md#10-production-readiness).

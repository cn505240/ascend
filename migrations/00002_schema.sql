-- +goose Up

-- Directory (seeded; read-only through the API).
CREATE TABLE users (
    id           uuid PRIMARY KEY,
    email        text NOT NULL UNIQUE,
    display_name text NOT NULL,
    role         text NOT NULL CHECK (role IN ('admin', 'member')),
    active       boolean NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE groups (
    id          uuid PRIMARY KEY,
    name        text NOT NULL UNIQUE,
    description text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE group_members (
    group_id uuid NOT NULL REFERENCES groups (id),
    user_id  uuid NOT NULL REFERENCES users (id),
    PRIMARY KEY (group_id, user_id)
);

-- Workflow definitions. Versions are immutable; one current version per template.
CREATE TABLE workflow_templates (
    id          uuid PRIMARY KEY,
    key         text NOT NULL UNIQUE,
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    active      boolean NOT NULL DEFAULT true,
    created_by  uuid NOT NULL REFERENCES users (id),
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX workflow_templates_list ON workflow_templates (created_at DESC, id DESC);

CREATE TABLE workflow_template_versions (
    id            uuid PRIMARY KEY,
    template_id   uuid NOT NULL REFERENCES workflow_templates (id),
    version       integer NOT NULL CHECK (version > 0),
    currency      char(3) NOT NULL,
    fields        jsonb NOT NULL,
    created_by    uuid NOT NULL REFERENCES users (id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    superseded_at timestamptz,
    UNIQUE (template_id, version)
);
CREATE UNIQUE INDEX workflow_template_versions_current
    ON workflow_template_versions (template_id) WHERE superseded_at IS NULL;

CREATE TABLE template_stages (
    id         uuid PRIMARY KEY,
    version_id uuid NOT NULL REFERENCES workflow_template_versions (id),
    position   integer NOT NULL,
    name       text NOT NULL,
    condition  jsonb,
    UNIQUE (version_id, position),
    UNIQUE (version_id, name)
);

CREATE TABLE template_steps (
    id                     uuid PRIMARY KEY,
    stage_id               uuid NOT NULL REFERENCES template_stages (id),
    position               integer NOT NULL,
    name                   text NOT NULL,
    approver_type          text NOT NULL CHECK (approver_type IN ('user', 'group')),
    approver_user_id       uuid REFERENCES users (id),
    approver_group_id      uuid REFERENCES groups (id),
    approval_rule          text NOT NULL CHECK (approval_rule IN ('any', 'count', 'all')),
    approval_count         integer CHECK (approval_count IS NULL OR approval_count >= 1),
    escalate_after_minutes integer CHECK (escalate_after_minutes IS NULL OR escalate_after_minutes > 0),
    escalate_to_type       text CHECK (escalate_to_type IN ('user', 'group')),
    escalate_to_user_id    uuid REFERENCES users (id),
    escalate_to_group_id   uuid REFERENCES groups (id),
    UNIQUE (stage_id, position),
    UNIQUE (stage_id, name),
    CHECK ((approver_type = 'user' AND approver_user_id IS NOT NULL AND approver_group_id IS NULL)
        OR (approver_type = 'group' AND approver_group_id IS NOT NULL AND approver_user_id IS NULL)),
    CHECK ((approval_rule = 'count') = (approval_count IS NOT NULL)),
    CHECK (approver_type = 'group' OR approval_rule = 'any'),
    CHECK ((escalate_after_minutes IS NULL AND escalate_to_type IS NULL
            AND escalate_to_user_id IS NULL AND escalate_to_group_id IS NULL)
        OR (escalate_after_minutes IS NOT NULL AND (
               (escalate_to_type = 'user' AND escalate_to_user_id IS NOT NULL AND escalate_to_group_id IS NULL)
            OR (escalate_to_type = 'group' AND escalate_to_group_id IS NOT NULL AND escalate_to_user_id IS NULL))))
);

-- Runtime.
CREATE TABLE requests (
    id                     uuid PRIMARY KEY,
    template_version_id    uuid NOT NULL REFERENCES workflow_template_versions (id),
    requester_id           uuid NOT NULL REFERENCES users (id),
    title                  text NOT NULL,
    fields                 jsonb NOT NULL,
    state                  text NOT NULL
        CHECK (state IN ('pending', 'approved', 'rejected', 'changes_requested', 'withdrawn')),
    supersedes_request_id  uuid REFERENCES requests (id),
    current_stage_position integer,
    created_at             timestamptz NOT NULL,
    updated_at             timestamptz NOT NULL,
    completed_at           timestamptz
);
CREATE INDEX requests_by_requester ON requests (requester_id, created_at DESC, id DESC);
CREATE INDEX requests_list ON requests (created_at DESC, id DESC);

CREATE TABLE request_stages (
    id                uuid PRIMARY KEY,
    request_id        uuid NOT NULL REFERENCES requests (id),
    template_stage_id uuid NOT NULL REFERENCES template_stages (id),
    position          integer NOT NULL,
    name              text NOT NULL,
    state             text NOT NULL
        CHECK (state IN ('planned', 'skipped', 'active', 'approved', 'rejected', 'changes_requested', 'cancelled')),
    skip_reason       text,
    activated_at      timestamptz,
    completed_at      timestamptz,
    UNIQUE (request_id, position)
);

CREATE TABLE request_steps (
    id                 uuid PRIMARY KEY,
    request_stage_id   uuid NOT NULL REFERENCES request_stages (id),
    template_step_id   uuid NOT NULL REFERENCES template_steps (id),
    position           integer NOT NULL,
    name               text NOT NULL,
    required_approvals integer NOT NULL CHECK (required_approvals >= 1),
    state              text NOT NULL
        CHECK (state IN ('pending', 'active', 'approved', 'rejected', 'changes_requested', 'cancelled')),
    due_at             timestamptz,
    UNIQUE (request_stage_id, position)
);
CREATE INDEX request_steps_due ON request_steps (due_at) WHERE state = 'active' AND due_at IS NOT NULL;

CREATE TABLE tasks (
    id              uuid PRIMARY KEY,
    request_id      uuid NOT NULL REFERENCES requests (id),
    request_step_id uuid NOT NULL REFERENCES request_steps (id),
    assignee_id     uuid NOT NULL REFERENCES users (id),
    state           text NOT NULL
        CHECK (state IN ('open', 'approved', 'rejected', 'changes_requested', 'cancelled')),
    cancel_reason   text,
    created_at      timestamptz NOT NULL,
    closed_at       timestamptz,
    UNIQUE (request_step_id, assignee_id)
);
CREATE INDEX tasks_inbox ON tasks (assignee_id, created_at DESC, id DESC) WHERE state = 'open';
CREATE INDEX tasks_by_request ON tasks (request_id);

CREATE TABLE decisions (
    id               uuid PRIMARY KEY,
    task_id          uuid NOT NULL UNIQUE REFERENCES tasks (id),
    request_id       uuid NOT NULL REFERENCES requests (id),
    request_stage_id uuid NOT NULL REFERENCES request_stages (id),
    actor_id         uuid NOT NULL REFERENCES users (id),
    on_behalf_of_id  uuid REFERENCES users (id),
    outcome          text NOT NULL CHECK (outcome IN ('approve', 'reject', 'request_changes')),
    comment          text,
    created_at       timestamptz NOT NULL,
    -- One person, one decision per stage, including decisions made on someone's behalf.
    UNIQUE (request_stage_id, actor_id)
);
CREATE INDEX decisions_by_request ON decisions (request_id);

CREATE TABLE delegations (
    id           uuid PRIMARY KEY,
    delegator_id uuid NOT NULL REFERENCES users (id),
    delegate_id  uuid NOT NULL REFERENCES users (id),
    starts_at    timestamptz NOT NULL,
    ends_at      timestamptz NOT NULL,
    revoked_at   timestamptz,
    created_at   timestamptz NOT NULL,
    CHECK (delegator_id <> delegate_id),
    CHECK (ends_at > starts_at)
);
CREATE INDEX delegations_active ON delegations (delegate_id, starts_at, ends_at) WHERE revoked_at IS NULL;
CREATE INDEX delegations_by_delegator ON delegations (delegator_id, created_at DESC, id DESC);

-- Audit trail: written in the same transaction as the change it records; append-only.
CREATE TABLE audit_events (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at     timestamptz NOT NULL,
    actor_id        uuid REFERENCES users (id),
    on_behalf_of_id uuid REFERENCES users (id),
    source          text NOT NULL CHECK (source IN ('api', 'agent')),
    conversation_id uuid,
    action          text NOT NULL,
    entity_type     text NOT NULL,
    entity_id       uuid NOT NULL,
    request_id      uuid REFERENCES requests (id),
    before          jsonb,
    after           jsonb,
    trace_id        text NOT NULL DEFAULT ''
);
CREATE INDEX audit_events_by_request ON audit_events (request_id, id);
CREATE INDEX audit_events_by_entity ON audit_events (entity_type, entity_id, id);

-- +goose StatementBegin
CREATE FUNCTION audit_events_append_only() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is append-only';
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER audit_events_append_only
    BEFORE UPDATE OR DELETE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION audit_events_append_only();

-- Agent.
CREATE TABLE agent_conversations (
    id         uuid PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE agent_messages (
    id              uuid PRIMARY KEY,
    conversation_id uuid NOT NULL REFERENCES agent_conversations (id),
    seq             integer NOT NULL,
    role            text NOT NULL CHECK (role IN ('user', 'assistant')),
    content         jsonb NOT NULL,
    created_at      timestamptz NOT NULL,
    UNIQUE (conversation_id, seq)
);

CREATE TABLE agent_pending_actions (
    id              uuid PRIMARY KEY,
    conversation_id uuid NOT NULL REFERENCES agent_conversations (id),
    user_id         uuid NOT NULL REFERENCES users (id),
    tool            text NOT NULL,
    args            jsonb NOT NULL,
    preview         jsonb NOT NULL,
    status          text NOT NULL CHECK (status IN ('pending', 'executed', 'failed', 'expired', 'cancelled')),
    result          jsonb,
    expires_at      timestamptz NOT NULL,
    created_at      timestamptz NOT NULL,
    resolved_at     timestamptz
);
CREATE UNIQUE INDEX agent_pending_actions_one_open
    ON agent_pending_actions (conversation_id) WHERE status = 'pending';

CREATE TABLE agent_steps (
    id                uuid PRIMARY KEY,
    conversation_id   uuid NOT NULL REFERENCES agent_conversations (id),
    user_id           uuid NOT NULL REFERENCES users (id),
    turn_id           uuid NOT NULL,
    seq               integer NOT NULL,
    kind              text NOT NULL CHECK (kind IN ('llm_call', 'tool_call')),
    name              text NOT NULL,
    input             jsonb,
    output            jsonb,
    error             text,
    attempt           integer NOT NULL DEFAULT 1,
    duration_ms       integer NOT NULL,
    input_tokens      integer,
    output_tokens     integer,
    cache_read_tokens integer,
    stop_reason       text,
    thinking_summary  text,
    trace_id          text NOT NULL DEFAULT '',
    created_at        timestamptz NOT NULL
);
CREATE INDEX agent_steps_by_turn ON agent_steps (conversation_id, turn_id, seq);
CREATE INDEX agent_steps_by_user ON agent_steps (user_id, created_at);

-- +goose Down
DROP TABLE agent_steps, agent_pending_actions, agent_messages, agent_conversations;
DROP TRIGGER audit_events_append_only ON audit_events;
DROP FUNCTION audit_events_append_only();
DROP TABLE audit_events, delegations, decisions, tasks, request_steps, request_stages, requests,
    template_steps, template_stages, workflow_template_versions, workflow_templates,
    group_members, groups, users;

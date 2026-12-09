#!/usr/bin/env bash
# Walks the demo scenario over the REST API against a running, freshly seeded server, checking
# each step. Usage: make demo-rest (or BASE_URL=http://localhost:8080 scripts/demo.sh)
set -euo pipefail

BASE_URL=${BASE_URL:-http://localhost:8080}
SARAH=01900000-0000-7000-8000-000000000001
BOB=01900000-0000-7000-8000-000000000002
FRANK=01900000-0000-7000-8000-000000000004
FIONA=01900000-0000-7000-8000-000000000005
FEMI=01900000-0000-7000-8000-000000000006
LEO=01900000-0000-7000-8000-000000000007
VERA=01900000-0000-7000-8000-000000000008

command -v jq >/dev/null || { echo "jq is required"; exit 1; }

step() { printf '\n\033[1m== %s\033[0m\n' "$*"; }
token() { curl -sf -X POST "$BASE_URL/dev/token" -d "{\"user_id\":\"$1\"}" | jq -r .token; }
api() { # api TOKEN METHOD PATH [BODY]
  curl -s -X "$2" "$BASE_URL$3" -H "Authorization: Bearer $1" -H 'Content-Type: application/json' ${4:+-d "$4"}
}
expect() { # expect ACTUAL WANT WHAT
  if [[ "$1" != "$2" ]]; then echo "FAIL: $3: got '$1', want '$2'"; exit 1; fi
  echo "ok: $3 = $2"
}
task_for() { # task_for TOKEN -> first open task id in the caller's inbox
  api "$1" GET /tasks | jq -r '.items[0].id'
}

T_SARAH=$(token $SARAH); T_BOB=$(token $BOB); T_FRANK=$(token $FRANK)
T_FIONA=$(token $FIONA); T_FEMI=$(token $FEMI); T_LEO=$(token $LEO); T_VERA=$(token $VERA)

step "Sarah submits a \$12,000 laptop (Manager, then Finance 2-of-3 and Legal in parallel; VP skipped)"
TEMPLATE=$(api "$T_SARAH" GET /workflow-templates | jq -r '.items[] | select(.key=="purchase-request") | .id')
REQ=$(api "$T_SARAH" POST /requests "{\"template_id\":\"$TEMPLATE\",\"title\":\"MacBook Pro for new designer\",
  \"fields\":{\"amount\":1200000,\"category\":\"hardware\",\"vendor\":\"Apple\",\"justification\":\"New hire starts Monday\"}}")
echo "$REQ" | jq '{state, current_stage, waiting_on: [.waiting_on[].name], stages: [.stages[] | {name, state, skip_reason}]}'
ID=$(echo "$REQ" | jq -r .id)
expect "$(echo "$REQ" | jq -r .state)" pending "request state"

step "Bob approves as manager"
R=$(api "$T_BOB" POST "/tasks/$(task_for "$T_BOB")/decision" '{"outcome":"approve","comment":"Needed for the new hire"}')
expect "$(echo "$R" | jq -r .current_stage)" "Finance and Legal review" "current stage"

step "Frank delegates to Fiona; Fiona approves as herself, then tries again for Frank (refused: dual control)"
api "$T_FRANK" POST /delegations "{\"delegate_id\":\"$FIONA\",\"ends_at\":\"$(date -u -v+2d +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -d '+2 days' +%Y-%m-%dT%H:%M:%SZ)\"}" | jq '{delegator: .delegator.name, delegate: .delegate.name, active}'
FIONA_TASK=$(api "$T_FIONA" GET /tasks | jq -r '.items[] | select(.acting_as=="self") | .id')
FRANK_TASK=$(api "$T_FIONA" GET /tasks | jq -r '.items[] | select(.acting_as=="delegate") | .id')
api "$T_FIONA" POST "/tasks/$FIONA_TASK/decision" '{"outcome":"approve"}' >/dev/null
P=$(api "$T_FIONA" POST "/tasks/$FRANK_TASK/decision" '{"outcome":"approve"}')
expect "$(echo "$P" | jq -r .type)" already_decided_in_stage "second approval by the same person"

step "Femi approves (Finance quorum met) and Leo approves Legal"
api "$T_FEMI" POST "/tasks/$(task_for "$T_FEMI")/decision" '{"outcome":"approve"}' >/dev/null
R=$(api "$T_LEO" POST "/tasks/$(task_for "$T_LEO")/decision" '{"outcome":"approve","comment":"Standard vendor terms"}')
expect "$(echo "$R" | jq -r .state)" approved "request state"
echo "$R" | jq '{decisions: [.decisions[] | {stage, actor: .actor.name, on_behalf_of: .on_behalf_of.name, outcome}]}'

step "The audit trail"
api "$T_SARAH" GET "/requests/$ID/audit?limit=100" | jq -r '.items[] | "\(.occurred_at)  \(.source)  \(.action)  \(.actor.name // "system")"'

step "Vera had no part in it (the VP stage was skipped), so she gets 404, not 403"
expect "$(api "$T_VERA" GET "/requests/$ID" | jq -r .type)" not_found "Vera viewing Sarah's request"
echo
echo "Demo complete."

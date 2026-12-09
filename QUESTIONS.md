# Questions for the Q&A session

Draft list. Prune and prioritize before Saturday morning.

Our working answers to most of these are in `SOLUTION.md`; section 13 there lists the ones that
most affect scope.

## Scope & priorities

- Part 1 says "consider dynamic routing, parallel approvals, group approvals, and escalation
  rules". Does "consider" mean the schema supports them, or that they work end to end?

- Given one day, which parts matter most: depth on the engine (Part 1/2) or on the agent (Part 3)?
- Is a UI expected at all, or is the API + agent endpoint (curl / a CLI chat) enough for the demo?
- Which LLM provider/model should the agent use? Will an API key be provided, or bring my own?
- Is it acceptable to stub the LLM in tests (scripted responses) for the multi-turn test?

## Identity, auth & tenancy

- Real authentication (OAuth/JWT issuer) or is a seeded-users + static token / signed JWT fine?
- Multi-tenant (organizations) or single organization?
- What roles exist? (e.g. admin who defines workflows, requester, approver.) Can anyone submit?
- Where do users, groups and the org hierarchy ("my manager", "VP") come from: seeded data or a
  directory we model?

## Workflow definition

- What can conditions reference: only request metadata fields (amount, category, department)?
  Requester attributes? Which operators (>, in, equals, and/or)?
- Is the metadata schema per workflow (typed, validated) or free-form JSON?
- How is a workflow selected for a request: explicitly by type, or by matching conditions across
  templates? What if several match, or none?
- Do templates need versioning? Should in-flight instances keep the version they started on?
- Parallel steps: all-of / any-of / N-of-M quorum? Can a step have both users and groups?
- Group approval: does one member's decision satisfy the group, or a quorum?
- Dynamic approvers like "requester's manager", or only static users/groups?

## Decisions & lifecycle

- "Request changes": does it send the request back to the requester and restart from step 1, or
  resume at the same step after resubmission?
- Does one rejection end the whole request, or only that branch?
- Can a requester withdraw/cancel a pending request? Edit it?
- Can a requester approve their own request (e.g. if they're in the approver group)? Separation of
  duties rules?
- Can the same person approve at two different steps?
- Can a decision be changed/revoked after it's made?

## Delegation

- Is delegation scoped (all workflows vs a specific type, amount limits) or blanket?
- Can a delegate re-delegate (chains)? Can a delegator still act while delegated?
- Who can create a delegation: only the delegator, or admins on their behalf?
- When an approval is made by a delegate, should both identities be recorded? (I'd assume yes.)

## Escalation

- What triggers escalation: a time-based SLA per step? Escalate to whom (configured user/group,
  next level up)?
- Is a background scheduler expected, or is modelling it in the schema enough?

## Audit & non-functional

- Any compliance requirements on the audit trail (append-only, tamper-evident)?
- Expected scale (requests/day, approvers per step), so I size indexes and pagination sensibly?
- Notifications (email/Slack) in scope, or out?
- Deployment expectations: is `docker compose up` enough, or should it be deployable somewhere?

## Agent

- Should the agent ever act without confirmation (reads are fine; writes always confirm)?
- How should conversation state persist: server-side by conversation ID, or client sends history?
- Expected behaviour for ambiguous references ("Sarah's laptop request" with two matches)?
- Is streaming the response required?

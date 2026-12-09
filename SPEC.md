# Approval Workflow Engine: Backend Engineering Case Study

Transcribed from the case study PDF provided with the brief.

## Problem statement

Approval processes (expense reports, purchase orders, time-off requests, …) are often handled
manually over email, spreadsheets and chat, causing delays, inconsistent decisions, poor status
visibility and weak audit trails.

Build a **generic, reusable approval workflow engine** that supports multiple accounting and
business use cases without hardcoding each process. It should make it easy to define workflows,
submit requests, route them to the correct approvers, capture approve/reject decisions, and keep a
reliable history of who decided what and when.

Also build an **agentic AI-powered assistant** on top of the backend service.

## Core capabilities

1. **Dynamic workflow definition**: multi-step approval workflows with conditional routing
2. **Request submission**: submit items for approval with metadata
3. **Decision making**: approve, reject, or request changes, with comments
4. **Delegation**: temporary delegation of approval authority
5. **Audit trail**: complete history of all actions taken
6. **Agentic interaction**: users complete workflow tasks through an AI assistant

## Timeline

- **Friday (day before):** review the scenario, list questions (data model, constraints, edge
  cases), prepare the dev environment.
- **Weekend (case study day):** morning Q&A with the team; build the API backend independently;
  AI-assisted tools encouraged; unit tests for core functionality.
- **Monday:** submit code and docs; demo and architecture review.

## Part 1: Data model design

Schema supporting: workflow templates, workflow instances, approval steps, conditions, approvers
(users and groups), delegations, decisions, audit trail.

Deliverables:
- SQL schema with relationships and indexes
- Explanation of design decisions
- Consider dynamic routing, parallel approvals, group approvals, escalation rules

## Part 2: User stories & API implementation

RESTful APIs for: workflow administration, request submission, approval inbox/dashboard, decision
making, delegation management.

Requirements: authentication and authorization, validation and error handling, pagination for
list operations, API documentation.

## Part 3: Agentic workflow assistant

Natural-language interface to the workflow system.

### Example scenarios

1. **Submit a request**: "I need approval for a $5,000 laptop purchase." → collect missing info,
   select the workflow, submit, return status and next approvers.
2. **Review pending approvals**: "What requests are waiting for my approval?" → retrieve pending
   approvals *including delegated ones*, summarize.
3. **Make a decision**: "Approve Sarah's laptop purchase request." → verify authorization, present
   context, request confirmation, execute.
4. **Create a workflow template**: "Create a workflow where purchases over $10,000 require Finance
   approval followed by VP approval." → generate definition, validate, present for review, create
   after confirmation.

### Technical requirements

- **Agent endpoint:** e.g. `POST /agent/chat`
- **Tool calling:** the agent goes through service interfaces / tools, never modifies data
  directly. Example tools: create workflow template, submit request, retrieve pending approvals,
  approve request, reject request, create delegation, retrieve audit history.
- **Multi-turn conversations:** gather missing information across turns.
- **Authorization & safety:** respect role-based permissions, prevent unauthorized actions,
  require confirmation before irreversible actions, record all actions in the audit trail.
- **Observability:** user requests, agent reasoning/orchestration steps, tool invocations,
  failures and retries.

### Deliverables

- Agent API implementation
- Tool definitions or service interfaces
- Example conversations
- Tests covering at least one multi-turn workflow
- Docs: architecture, tool-calling strategy, authorization, failure handling

## Evaluation criteria

1. API design
2. Code quality
3. Testing
4. Reliability
5. Agent design
6. Tool usage
7. User experience
8. Security
9. Observability
10. AI leverage

## Submission

GitHub repo with source code, database schema and migrations, test suite, and `README.md` +
`SOLUTION.md` covering setup, architecture decisions, AI usage, tradeoffs, production-readiness
considerations, and lessons learned.

package agent_test

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/agent"
	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/llm"
	"github.com/cn505240/ascend/internal/llm/llmtest"
	"github.com/cn505240/ascend/internal/seed"
)

// Concurrent confirms of one action run the write once and all get the same reply; confirms of
// many actions at once don't exhaust the connection pool (each needs a single connection).
func TestConcurrentConfirmsRunTheWriteOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t, agent.Config{})
	const conversations = 8
	outs := make([]agent.ChatOutput, conversations)
	for i := range outs {
		e.script.Add(
			llmtest.Call("submit_request", map[string]any{"template_id": e.templates["time-off"], "title": "Holiday",
				"fields": map[string]any{"days": 1, "kind": "vacation", "dates": "2 May"}}),
			llmtest.Reply("Confirm?"),
		)
		outs[i] = e.say(seed.Sarah, nil, "a day off on 2 May")
	}

	var wg sync.WaitGroup
	replies := make([][]string, conversations)
	for i, out := range outs {
		replies[i] = make([]string, 3)
		for j := range 3 {
			wg.Go(func() {
				res, err := e.agent.Chat(t.Context(), e.as(seed.Sarah), agent.ChatInput{ConversationID: &out.ConversationID, ConfirmActionID: &out.PendingAction.ID})
				if assert.NoError(t, err) {
					replies[i][j] = res.Reply
				}
			})
		}
	}
	wg.Wait()
	for _, r := range replies {
		assert.Equal(t, r[0], r[1])
		assert.Equal(t, r[0], r[2])
	}
	assert.Len(t, e.myRequests(seed.Sarah), conversations, "one request per action, however many confirms")
}

// An empty model reply is never stored, so the next turn's history stays valid for the API:
// roles alternate and no message is empty.
func TestEmptyReplyKeepsHistoryValid(t *testing.T) {
	t.Parallel()
	e := newEnv(t, agent.Config{})
	e.script.Add(llmtest.Call("list_workflows", map[string]any{}), llmtest.Empty(llm.StopEndTurn))
	out := e.say(seed.Sarah, nil, "what workflows are there?")
	assert.Equal(t, "Done.", out.Reply)

	e.script.Add(llmtest.Reply("Three.").Then(func(t testing.TB, req llm.Request) {
		prev := ""
		for i, m := range req.Messages {
			assert.True(t, llm.HasContent(m), "message %d is empty", i)
			assert.NotEqual(t, prev, llm.Role(m), "messages %d and %d share a role", i-1, i)
			prev = llm.Role(m)
		}
	}))
	e.say(seed.Sarah, &out.ConversationID, "how many?")
}

func TestFailedTurnCancellationIsAudited(t *testing.T) {
	t.Parallel()
	e := newEnv(t, agent.Config{})
	e.script.Add(
		llmtest.Call("submit_request", map[string]any{"template_id": e.templates["purchase-request"], "title": "Laptop", "fields": laptopFields(500000)}),
		llmtest.Fail(400, false),
	)
	_, err := e.agent.Chat(t.Context(), e.as(seed.Sarah), agent.ChatInput{Message: "submit a laptop"})
	requireCode(t, err, "upstream_unavailable")

	var reasons []string
	rows, err := e.st.Pool().Query(t.Context(), `SELECT after->>'reason' FROM audit_events WHERE action = 'agent_action.cancelled'`)
	require.NoError(t, err)
	for rows.Next() {
		var r string
		require.NoError(t, rows.Scan(&r))
		reasons = append(reasons, r)
	}
	assert.Equal(t, []string{"the turn that proposed it failed"}, reasons)
}

func TestSearchMatchesPossessiveNames(t *testing.T) {
	t.Parallel()
	e := newEnv(t, agent.Config{})
	_, err := e.svc.SubmitRequest(t.Context(), e.as(seed.Sarah), app.SubmitInput{TemplateID: e.templates["purchase-request"], Title: "Laptop", Fields: laptopFields(500000)})
	require.NoError(t, err)

	count := func(query string) func(testing.TB, llm.Request) {
		return func(t testing.TB, req llm.Request) {
			var hits []struct {
				RequestID uuid.UUID `json:"request_id"`
			}
			require.NoError(t, json.Unmarshal([]byte(result(t, req).Text), &hits))
			want := map[string]int{"Sarah's laptop": 1, "Sam's laptop": 0}[query]
			assert.Len(t, hits, want, query)
		}
	}
	for _, q := range []string{"Sarah's laptop", "Sam's laptop"} {
		e.script.Add(llmtest.Call("search_requests", map[string]any{"query": q, "scope": "awaiting_me"}), llmtest.Reply("ok").Then(count(q)))
		e.say(seed.Bob, nil, "find "+q)
	}
}

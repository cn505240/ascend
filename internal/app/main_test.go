package app_test

import (
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/seed"
	"github.com/cn505240/ascend/internal/store"
	"github.com/cn505240/ascend/internal/store/db"
	"github.com/cn505240/ascend/internal/testutil/pgtest"
)

// testClock is a settable clock shared by a test and its service.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) Advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

type env struct {
	svc   *app.Service
	store *store.Store
	clock *testClock
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st := store.New(pgtest.New(t))
	require.NoError(t, seed.Directory(t.Context(), st.Q(t.Context())))
	clock := &testClock{t: time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)}
	return &env{svc: app.New(st, app.WithClock(clock.Now)), store: st, clock: clock}
}

func (e *env) as(t *testing.T, id uuid.UUID) app.Principal {
	t.Helper()
	p, err := e.svc.Authenticate(t.Context(), id)
	require.NoError(t, err)
	return p
}

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	_ = appError(t, err, code)
}

// appError asserts err is an *app.Error with the given code and returns it.
func appError(t *testing.T, err error, code string) *app.Error {
	t.Helper()
	require.Error(t, err)
	e, ok := app.AsError(err)
	require.Truef(t, ok, "want *app.Error with code %s, got %v", code, err)
	require.Equal(t, code, e.Code, e.Detail)
	return e
}

func dbAuditByEntity(entityType string, id uuid.UUID) db.ListAuditByEntityParams {
	return db.ListAuditByEntityParams{EntityType: entityType, EntityID: id}
}

func sortedNames(refs []app.UserRef) []string {
	out := names(refs)
	sort.Strings(out)
	return out
}

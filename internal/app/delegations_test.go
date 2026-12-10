package app_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/seed"
)

func TestDelegationLifecycle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	frank := e.as(t, seed.Frank)

	d, err := e.svc.CreateDelegation(ctx, frank, app.DelegationInput{DelegateID: seed.Fiona, EndsAt: e.clock.Now().Add(72 * time.Hour)})
	require.NoError(t, err)
	assert.True(t, d.Active)
	assert.Equal(t, "Fiona Walsh", d.Delegate.Name)

	given, _, err := e.svc.ListDelegations(ctx, frank, "delegator", app.Page{})
	require.NoError(t, err)
	assert.Len(t, given, 1)
	received, _, err := e.svc.ListDelegations(ctx, e.as(t, seed.Fiona), "delegate", app.Page{})
	require.NoError(t, err)
	assert.Len(t, received, 1)

	_, err = e.svc.RevokeDelegation(ctx, e.as(t, seed.Fiona), d.ID)
	requireCode(t, err, app.CodeNotFound)

	d, err = e.svc.RevokeDelegation(ctx, frank, d.ID)
	require.NoError(t, err)
	assert.False(t, d.Active)
	assert.NotNil(t, d.RevokedAt)

	_, err = e.svc.RevokeDelegation(ctx, frank, d.ID)
	requireCode(t, err, app.CodeInvalidState)
}

func TestDelegationValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	frank := e.as(t, seed.Frank)
	now := e.clock.Now()

	_, err := e.svc.CreateDelegation(ctx, frank, app.DelegationInput{DelegateID: seed.Frank, EndsAt: now.Add(time.Hour)})
	requireCode(t, err, app.CodeValidation)
	_, err = e.svc.CreateDelegation(ctx, frank, app.DelegationInput{DelegateID: seed.Fiona, EndsAt: now.Add(-time.Hour)})
	requireCode(t, err, app.CodeValidation)
	start := now.Add(2 * time.Hour)
	_, err = e.svc.CreateDelegation(ctx, frank, app.DelegationInput{DelegateID: seed.Fiona, StartsAt: &start, EndsAt: now.Add(time.Hour)})
	requireCode(t, err, app.CodeValidation)

	future, err := e.svc.CreateDelegation(ctx, frank, app.DelegationInput{DelegateID: seed.Fiona, StartsAt: &start, EndsAt: now.Add(3 * time.Hour)})
	require.NoError(t, err)
	assert.False(t, future.Active, "not active before it starts")
}

func TestListDelegationsPaginatesAndValidatesRole(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	frank := e.as(t, seed.Frank)
	for _, who := range []uuid.UUID{seed.Fiona, seed.Femi, seed.Vera} {
		e.clock.Advance(time.Second)
		_, err := e.svc.CreateDelegation(ctx, frank, app.DelegationInput{DelegateID: who, EndsAt: e.clock.Now().Add(time.Hour)})
		require.NoError(t, err)
	}
	first, next, err := e.svc.ListDelegations(ctx, frank, "", app.Page{Limit: 2})
	require.NoError(t, err)
	assert.Len(t, first, 2)
	assert.Equal(t, "Vera Ivanova", first[0].Delegate.Name, "newest first")
	rest, next, err := e.svc.ListDelegations(ctx, frank, "", app.Page{Limit: 2, Cursor: next})
	require.NoError(t, err)
	assert.Len(t, rest, 1)
	assert.Empty(t, next)

	_, _, err = e.svc.ListDelegations(ctx, frank, "boss", app.Page{})
	requireCode(t, err, app.CodeValidation)
}

func TestPrepareDelegationWritesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	pv, err := e.svc.PrepareDelegation(ctx, e.as(t, seed.Frank), app.DelegationInput{DelegateID: seed.Fiona, EndsAt: e.clock.Now().Add(time.Hour)})
	require.NoError(t, err)
	assert.Equal(t, "Fiona Walsh", pv.Delegate.Name)
	list, _, err := e.svc.ListDelegations(ctx, e.as(t, seed.Frank), "", app.Page{})
	require.NoError(t, err)
	assert.Empty(t, list)

	_, err = e.svc.PrepareDelegation(ctx, e.as(t, seed.Frank), app.DelegationInput{DelegateID: uuid.New(), EndsAt: e.clock.Now().Add(time.Hour)})
	requireCode(t, err, app.CodeValidation)
}

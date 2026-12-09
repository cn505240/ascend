package app_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/seed"
)

func TestAuthenticate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	p := e.as(t, seed.Ada)
	assert.Equal(t, app.RoleAdmin, p.Role)
	assert.True(t, p.Can(app.PermTemplatesWrite))
	assert.False(t, e.as(t, seed.Sarah).Can(app.PermTemplatesWrite))

	_, err := e.svc.Authenticate(t.Context(), uuid.New())
	requireCode(t, err, app.CodeUnauthenticated)
}

func TestDirectoryLookups(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	sarah := e.as(t, seed.Sarah)

	me, err := e.svc.Me(t.Context(), sarah)
	require.NoError(t, err)
	assert.Equal(t, "Sarah Chen", me.Name)

	users, err := e.svc.FindUsers(t.Context(), sarah, "fI")
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, "Fiona Walsh", users[0].Name)
	assert.Equal(t, []string{"Finance"}, users[0].Groups)

	groups, err := e.svc.FindGroups(t.Context(), sarah, "fin")
	require.NoError(t, err)
	require.Len(t, groups, 1)
	assert.Len(t, groups[0].Members, 3)
}

// Package app holds the use cases. Every mutation runs in one transaction that also writes its
// audit events. REST handlers and agent tools both call this package, as the calling user, so
// there is a single authorization path.
package app

import (
	"time"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/store"
)

// Service implements the use cases.
type Service struct {
	store *store.Store
	now   func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the clock, for tests.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// New returns a Service backed by st.
func New(st *store.Store, opts ...Option) *Service {
	s := &Service{store: st, now: func() time.Time { return time.Now().UTC() }}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Now returns the service clock's current time, truncated to Postgres precision.
func (s *Service) Now() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

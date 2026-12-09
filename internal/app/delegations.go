package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/store"
	"github.com/cn505240/ascend/internal/store/db"
)

// DelegationInput temporarily delegates the caller's approval authority to someone else.
type DelegationInput struct {
	DelegateID uuid.UUID  `json:"delegate_id"`
	StartsAt   *time.Time `json:"starts_at,omitempty"` // default: now
	EndsAt     time.Time  `json:"ends_at"`
}

// DelegationView is a delegation.
type DelegationView struct {
	ID        uuid.UUID  `json:"id"`
	Delegator UserRef    `json:"delegator"`
	Delegate  UserRef    `json:"delegate"`
	StartsAt  time.Time  `json:"starts_at"`
	EndsAt    time.Time  `json:"ends_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	Active    bool       `json:"active"`
	CreatedAt time.Time  `json:"created_at"`
}

func (s *Service) delegationView(d *directory, row db.Delegation) DelegationView {
	now := s.Now()
	return DelegationView{ID: row.ID, Delegator: d.ref(row.DelegatorID), Delegate: d.ref(row.DelegateID),
		StartsAt: row.StartsAt, EndsAt: row.EndsAt, RevokedAt: row.RevokedAt, CreatedAt: row.CreatedAt,
		Active: row.RevokedAt == nil && !now.Before(row.StartsAt) && now.Before(row.EndsAt)}
}

// PrepareDelegation validates a delegation without creating it.
func (s *Service) PrepareDelegation(ctx context.Context, p Principal, in DelegationInput) (DelegationView, error) {
	if err := require(p, PermDelegationsManageOwn); err != nil {
		return DelegationView{}, err
	}
	d, err := loadDirectory(ctx, s.store.Q(ctx))
	if err != nil {
		return DelegationView{}, err
	}
	starts, err := s.validateDelegation(d, p, &in)
	if err != nil {
		return DelegationView{}, err
	}
	return DelegationView{Delegator: d.ref(p.UserID), Delegate: d.ref(in.DelegateID), StartsAt: starts, EndsAt: in.EndsAt}, nil
}

func (s *Service) validateDelegation(d *directory, p Principal, in *DelegationInput) (time.Time, error) {
	now := s.Now()
	if u, ok := d.users[in.DelegateID]; !ok || !u.Active {
		return time.Time{}, invalid("delegate_id", "not_found", "no active user with id %s", in.DelegateID)
	}
	if in.DelegateID == p.UserID {
		return time.Time{}, invalid("delegate_id", "invalid", "you can't delegate to yourself")
	}
	starts := now
	if in.StartsAt != nil {
		starts = in.StartsAt.UTC().Truncate(time.Microsecond)
	}
	in.EndsAt = in.EndsAt.UTC().Truncate(time.Microsecond)
	if !in.EndsAt.After(starts) {
		return time.Time{}, invalid("ends_at", "invalid", "ends_at must be after starts_at")
	}
	if !in.EndsAt.After(now) {
		return time.Time{}, invalid("ends_at", "invalid", "ends_at must be in the future")
	}
	return starts, nil
}

// CreateDelegation lets someone act on the caller's approval tasks between two times. The
// caller keeps their own authority meanwhile.
func (s *Service) CreateDelegation(ctx context.Context, p Principal, in DelegationInput) (DelegationView, error) {
	if err := require(p, PermDelegationsManageOwn); err != nil {
		return DelegationView{}, err
	}
	var view DelegationView
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		d, err := loadDirectory(ctx, q)
		if err != nil {
			return err
		}
		starts, err := s.validateDelegation(d, p, &in)
		if err != nil {
			return err
		}
		row := db.Delegation{ID: newID(), DelegatorID: p.UserID, DelegateID: in.DelegateID, StartsAt: starts, EndsAt: in.EndsAt, CreatedAt: s.Now()}
		if err := q.InsertDelegation(ctx, db.InsertDelegationParams{ID: row.ID, DelegatorID: row.DelegatorID,
			DelegateID: row.DelegateID, StartsAt: row.StartsAt, EndsAt: row.EndsAt, CreatedAt: row.CreatedAt}); err != nil {
			return err
		}
		view = s.delegationView(d, row)
		return s.record(ctx, q, auditEvent{Actor: &p.UserID, Action: "delegation.created", EntityType: "delegation",
			EntityID: row.ID, After: view})
	})
	return view, err
}

// ListDelegations lists delegations the caller gave (role "delegator", the default) or
// received (role "delegate").
func (s *Service) ListDelegations(ctx context.Context, p Principal, role string, page Page) ([]DelegationView, string, error) {
	if err := require(p, PermDelegationsManageOwn); err != nil {
		return nil, "", err
	}
	limit, ct, cid, err := page.keyset()
	if err != nil {
		return nil, "", err
	}
	params := db.ListDelegationsParams{Limit: limit, CursorTime: ct, CursorID: cid}
	switch role {
	case "", "delegator":
		params.DelegatorID = &p.UserID
	case "delegate":
		params.DelegateID = &p.UserID
	default:
		return nil, "", invalid("role", "invalid", "role must be delegator or delegate")
	}
	q := s.store.Q(ctx)
	rows, err := q.ListDelegations(ctx, params)
	if err != nil {
		return nil, "", err
	}
	rows, next := paginate(rows, limit, func(r db.Delegation) (time.Time, uuid.UUID) { return r.CreatedAt, r.ID })
	d, err := loadDirectory(ctx, q)
	if err != nil {
		return nil, "", err
	}
	out := make([]DelegationView, len(rows))
	for i, r := range rows {
		out[i] = s.delegationView(d, r)
	}
	return out, next, nil
}

// RevokeDelegation ends one of the caller's delegations now. It stays in the history.
func (s *Service) RevokeDelegation(ctx context.Context, p Principal, id uuid.UUID) (DelegationView, error) {
	if err := require(p, PermDelegationsManageOwn); err != nil {
		return DelegationView{}, err
	}
	var view DelegationView
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		row, err := q.GetDelegation(ctx, id)
		if err != nil || row.DelegatorID != p.UserID {
			if err == nil || store.IsNotFound(err) {
				return notFound("delegation")
			}
			return err
		}
		now := s.Now()
		if row.RevokedAt != nil || !now.Before(row.EndsAt) {
			return conflict(CodeInvalidState, "the delegation has already ended")
		}
		if err := q.RevokeDelegation(ctx, db.RevokeDelegationParams{ID: id, RevokedAt: &now}); err != nil {
			return err
		}
		row.RevokedAt = &now
		d, err := loadDirectory(ctx, q)
		if err != nil {
			return err
		}
		view = s.delegationView(d, row)
		return s.record(ctx, q, auditEvent{Actor: &p.UserID, Action: "delegation.revoked", EntityType: "delegation",
			EntityID: id, After: map[string]any{"revoked_at": now}})
	})
	return view, err
}

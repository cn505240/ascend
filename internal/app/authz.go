package app

import (
	"context"
	"slices"

	"github.com/google/uuid"
)

// Role is a user's role. Code checks permissions, never role names.
type Role string

const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// Permission is a capability granted by a role.
type Permission string

const (
	PermTemplatesRead        Permission = "templates:read"
	PermTemplatesWrite       Permission = "templates:write"
	PermRequestsSubmit       Permission = "requests:submit"
	PermRequestsReadAll      Permission = "requests:read_all"
	PermDelegationsManageOwn Permission = "delegations:manage_own"
	PermDirectoryRead        Permission = "directory:read"
)

var rolePermissions = map[Role][]Permission{
	RoleAdmin: {PermTemplatesRead, PermTemplatesWrite, PermRequestsSubmit, PermRequestsReadAll,
		PermDelegationsManageOwn, PermDirectoryRead},
	RoleMember: {PermTemplatesRead, PermRequestsSubmit, PermDelegationsManageOwn, PermDirectoryRead},
}

// Principal is the authenticated caller.
type Principal struct {
	UserID uuid.UUID
	Name   string
	Role   Role
}

// Can reports whether the principal's role grants perm.
func (p Principal) Can(perm Permission) bool {
	return slices.Contains(rolePermissions[p.Role], perm)
}

func require(p Principal, perm Permission) error {
	if !p.Can(perm) {
		return forbidden("your role does not allow " + string(perm))
	}
	return nil
}

// Authenticate loads the active user behind a token subject, so role changes apply at once.
func (s *Service) Authenticate(ctx context.Context, userID uuid.UUID) (Principal, error) {
	u, err := s.store.Q(ctx).GetUser(ctx, userID)
	if err != nil || !u.Active {
		return Principal{}, &Error{Code: CodeUnauthenticated, Status: 401, Detail: "unknown or inactive user"}
	}
	return Principal{UserID: u.ID, Name: u.DisplayName, Role: Role(u.Role)}, nil
}

package app

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/domain"
	"github.com/cn505240/ascend/internal/store/db"
)

// directory is an in-memory snapshot of users and groups. The directory is seeded and small, so
// loading it whole per use case is cheap and gives the domain a consistent view.
type directory struct {
	users  map[uuid.UUID]db.User
	groups map[uuid.UUID]domain.Group
}

func loadDirectory(ctx context.Context, q *db.Queries) (*directory, error) {
	users, err := q.ListAllUsers(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := q.ListAllGroups(ctx)
	if err != nil {
		return nil, err
	}
	members, err := q.ListAllGroupMembers(ctx)
	if err != nil {
		return nil, err
	}
	d := &directory{users: map[uuid.UUID]db.User{}, groups: map[uuid.UUID]domain.Group{}}
	for _, u := range users {
		d.users[u.ID] = u
	}
	for _, g := range groups {
		d.groups[g.ID] = domain.Group{ID: g.ID, Name: g.Name}
	}
	for _, m := range members {
		g := d.groups[m.GroupID]
		g.Members = append(g.Members, m.UserID)
		d.groups[m.GroupID] = g
	}
	return d, nil
}

func (d *directory) User(id uuid.UUID) (domain.User, bool) {
	u, ok := d.users[id]
	return domain.User{ID: u.ID, Name: u.DisplayName, Active: u.Active}, ok
}

func (d *directory) Group(id uuid.UUID) (domain.Group, bool) {
	g, ok := d.groups[id]
	return g, ok
}

func (d *directory) name(id uuid.UUID) string {
	if u, ok := d.users[id]; ok {
		return u.DisplayName
	}
	return id.String()
}

func (d *directory) ref(id uuid.UUID) UserRef { return UserRef{ID: id, Name: d.name(id)} }

func (d *directory) refPtr(id *uuid.UUID) *UserRef {
	if id == nil {
		return nil
	}
	r := d.ref(*id)
	return &r
}

// UserRef is a user's ID and display name.
type UserRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// UserView is a directory entry.
type UserView struct {
	ID     uuid.UUID `json:"id"`
	Email  string    `json:"email"`
	Name   string    `json:"name"`
	Role   Role      `json:"role"`
	Active bool      `json:"active"`
	Groups []string  `json:"groups"`
}

// GroupView is a group with its members.
type GroupView struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Members     []UserRef `json:"members"`
}

func (d *directory) userView(u db.User) UserView {
	v := UserView{ID: u.ID, Email: u.Email, Name: u.DisplayName, Role: Role(u.Role), Active: u.Active, Groups: []string{}}
	for _, g := range d.groups {
		for _, m := range g.Members {
			if m == u.ID {
				v.Groups = append(v.Groups, g.Name)
			}
		}
	}
	sort.Strings(v.Groups)
	return v
}

// Me returns the caller's directory entry.
func (s *Service) Me(ctx context.Context, p Principal) (UserView, error) {
	d, err := loadDirectory(ctx, s.store.Q(ctx))
	if err != nil {
		return UserView{}, err
	}
	u, ok := d.users[p.UserID]
	if !ok {
		return UserView{}, notFound("user")
	}
	return d.userView(u), nil
}

// FindUsers lists active users whose name or email contains q (case-insensitive).
func (s *Service) FindUsers(ctx context.Context, p Principal, q string) ([]UserView, error) {
	if err := require(p, PermDirectoryRead); err != nil {
		return nil, err
	}
	d, err := loadDirectory(ctx, s.store.Q(ctx))
	if err != nil {
		return nil, err
	}
	q = strings.ToLower(strings.TrimSpace(q))
	out := []UserView{}
	for _, u := range d.users {
		if !u.Active {
			continue
		}
		if q == "" || strings.Contains(strings.ToLower(u.DisplayName), q) || strings.Contains(strings.ToLower(u.Email), q) {
			out = append(out, d.userView(u))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// FindGroups lists groups whose name contains q (case-insensitive), with members.
func (s *Service) FindGroups(ctx context.Context, p Principal, q string) ([]GroupView, error) {
	if err := require(p, PermDirectoryRead); err != nil {
		return nil, err
	}
	rows, err := s.store.Q(ctx).ListAllGroups(ctx)
	if err != nil {
		return nil, err
	}
	d, err := loadDirectory(ctx, s.store.Q(ctx))
	if err != nil {
		return nil, err
	}
	q = strings.ToLower(strings.TrimSpace(q))
	out := []GroupView{}
	for _, g := range rows {
		if q != "" && !strings.Contains(strings.ToLower(g.Name), q) {
			continue
		}
		v := GroupView{ID: g.ID, Name: g.Name, Description: g.Description, Members: []UserRef{}}
		for _, m := range d.groups[g.ID].Members {
			v.Members = append(v.Members, d.ref(m))
		}
		sort.Slice(v.Members, func(i, j int) bool { return v.Members[i].Name < v.Members[j].Name })
		out = append(out, v)
	}
	return out, nil
}

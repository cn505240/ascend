// Package seed loads the demo organization: a fixed directory of users and groups, and (via
// the app layer, so they are validated and audited) the demo workflow templates.
package seed

import (
	"context"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/store/db"
)

// Fixed IDs so the demo script and docs can refer to people and groups directly.
var (
	Sarah = uuid.MustParse("01900000-0000-7000-8000-000000000001")
	Bob   = uuid.MustParse("01900000-0000-7000-8000-000000000002")
	Mia   = uuid.MustParse("01900000-0000-7000-8000-000000000003")
	Frank = uuid.MustParse("01900000-0000-7000-8000-000000000004")
	Fiona = uuid.MustParse("01900000-0000-7000-8000-000000000005")
	Femi  = uuid.MustParse("01900000-0000-7000-8000-000000000006")
	Leo   = uuid.MustParse("01900000-0000-7000-8000-000000000007")
	Vera  = uuid.MustParse("01900000-0000-7000-8000-000000000008")
	Ada   = uuid.MustParse("01900000-0000-7000-8000-000000000009")

	Managers = uuid.MustParse("01900000-0000-7000-8000-000000000101")
	Finance  = uuid.MustParse("01900000-0000-7000-8000-000000000102")
	Legal    = uuid.MustParse("01900000-0000-7000-8000-000000000103")
	VP       = uuid.MustParse("01900000-0000-7000-8000-000000000104")
)

type person struct {
	id          uuid.UUID
	email, name string
	role        string
}

var people = []person{
	{Sarah, "sarah@acme.test", "Sarah Chen", "member"},
	{Bob, "bob@acme.test", "Bob Martin", "member"},
	{Mia, "mia@acme.test", "Mia Lopez", "member"},
	{Frank, "frank@acme.test", "Frank Osei", "member"},
	{Fiona, "fiona@acme.test", "Fiona Walsh", "member"},
	{Femi, "femi@acme.test", "Femi Adeyemi", "member"},
	{Leo, "leo@acme.test", "Leo Novak", "member"},
	{Vera, "vera@acme.test", "Vera Ivanova", "member"},
	{Ada, "ada@acme.test", "Ada Admin", "admin"},
}

var groups = []struct {
	id         uuid.UUID
	name, desc string
	members    []uuid.UUID
}{
	{Managers, "Managers", "People managers; first-line approvers", []uuid.UUID{Bob, Mia}},
	{Finance, "Finance", "Finance team", []uuid.UUID{Frank, Fiona, Femi}},
	{Legal, "Legal", "Legal team", []uuid.UUID{Leo}},
	{VP, "VP", "Vice presidents", []uuid.UUID{Vera}},
}

// Directory inserts the demo users and groups.
func Directory(ctx context.Context, q *db.Queries) error {
	for _, p := range people {
		if err := q.InsertUser(ctx, db.InsertUserParams{ID: p.id, Email: p.email, DisplayName: p.name, Role: p.role, Active: true}); err != nil {
			return err
		}
	}
	for _, g := range groups {
		if err := q.InsertGroup(ctx, db.InsertGroupParams{ID: g.id, Name: g.name, Description: g.desc}); err != nil {
			return err
		}
		for _, m := range g.members {
			if err := q.InsertGroupMember(ctx, db.InsertGroupMemberParams{GroupID: g.id, UserID: m}); err != nil {
				return err
			}
		}
	}
	return nil
}

// Summary lists the seeded people with their IDs, for the seed command's output.
func Summary() []string {
	out := make([]string, 0, len(people))
	for _, p := range people {
		out = append(out, p.id.String()+"  "+p.name+" ("+p.role+")")
	}
	return out
}

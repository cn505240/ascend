package app

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"
)

// Page asks for one page of a list. Cursor is opaque; empty means the first page.
type Page struct {
	Limit  int
	Cursor string
}

const (
	defaultLimit = 25
	maxLimit     = 100
)

type cursor struct {
	T  time.Time `json:"t"`
	ID uuid.UUID `json:"id"`
}

// keyset decodes the page into a limit (plus one, to detect a next page) and cursor bounds.
func (p Page) keyset() (int32, *time.Time, *uuid.UUID, error) {
	limit := p.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	if p.Cursor == "" {
		return int32(limit + 1), nil, nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(p.Cursor)
	var c cursor
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	if err != nil || c.ID == uuid.Nil {
		return 0, nil, nil, &Error{Code: CodeValidation, Status: http.StatusUnprocessableEntity,
			Detail: "invalid cursor"}
	}
	return int32(limit + 1), &c.T, &c.ID, nil
}

// paginate trims the extra row fetched by keyset and returns the cursor for the next page.
func paginate[T any](rows []T, limit int32, key func(T) (time.Time, uuid.UUID)) ([]T, string) {
	if len(rows) < int(limit) {
		return rows, ""
	}
	rows = rows[:limit-1]
	t, id := key(rows[len(rows)-1])
	b, _ := json.Marshal(cursor{T: t, ID: id})
	return rows, base64.RawURLEncoding.EncodeToString(b)
}

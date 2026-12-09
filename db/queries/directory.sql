-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: ListAllUsers :many
SELECT * FROM users ORDER BY display_name, id;

-- name: ListAllGroups :many
SELECT * FROM groups ORDER BY name, id;

-- name: ListAllGroupMembers :many
SELECT * FROM group_members;

-- name: InsertUser :exec
INSERT INTO users (id, email, display_name, role, active) VALUES ($1, $2, $3, $4, $5);

-- name: InsertGroup :exec
INSERT INTO groups (id, name, description) VALUES ($1, $2, $3);

-- name: InsertGroupMember :exec
INSERT INTO group_members (group_id, user_id) VALUES ($1, $2);

// Package store holds the sqlc-generated queries (package db) and the transaction helper.
package store

//go:generate go tool -modfile=../../go.mod sqlc generate -f ../../sqlc.yaml

export DATABASE_URL ?= postgres://app:app@localhost:5433/ascend?sslmode=disable

.DEFAULT_GOAL := help
.PHONY: help db-up db-down migrate run test psql

## help: list the make targets
help:
	@grep -E '^## [a-z0-9-]+:' $(MAKEFILE_LIST) | sed -E 's/^## ([a-z0-9-]+): /\1\t/' | awk -F'\t' '{ printf "  %-10s %s\n", $$1, $$2 }'

## db-up: start Postgres and wait until it is healthy
db-up:
	docker compose up -d --wait postgres

## db-down: stop Postgres and delete its data
db-down:
	docker compose down -v

## migrate: apply migrations
migrate:
	go run ./cmd/migrate

## run: start the API on :8080
run:
	go run ./cmd/api

## test: run all tests
test:
	go test ./...

## psql: open a psql shell on the dev database
psql:
	psql "$(DATABASE_URL)"

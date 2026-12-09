export DATABASE_URL ?= postgres://app:app@localhost:5433/ascend?sslmode=disable
export DEV_ENDPOINTS ?= true

.DEFAULT_GOAL := help
.PHONY: help generate db-up db-down migrate seed run demo test test-unit vet check psql

## help: list the make targets
help:
	@grep -E '^## [a-z0-9-]+:' $(MAKEFILE_LIST) | sed -E 's/^## ([a-z0-9-]+): /\1\t/' | awk -F'\t' '{ printf "  %-10s %s\n", $$1, $$2 }'

## generate: regenerate sqlc and oapi-codegen output
generate:
	go generate ./...

## db-up: start Postgres and wait until it is healthy
db-up:
	docker compose up -d --wait postgres

## db-down: stop Postgres and delete its data
db-down:
	docker compose down -v

## migrate: apply migrations
migrate:
	go run ./cmd/migrate

## seed: load the demo directory and templates
seed:
	go run ./cmd/seed

## run: start the API on :8080
run:
	go run ./cmd/api

## demo: start Postgres, migrate, seed and run the API
demo: db-up migrate seed run

## test: run all tests (Postgres tests need Docker)
test:
	go test ./...

## test-unit: run tests that need no Docker
test-unit:
	go test -short ./...

## vet: run go vet
vet:
	go vet ./...

## check: vet and run all tests
check: vet test

## psql: open a psql shell on the dev database
psql:
	psql "$(DATABASE_URL)"

# Local secrets such as ANTHROPIC_API_KEY live in .env (gitignored).
-include .env
export ANTHROPIC_API_KEY

export DATABASE_URL ?= postgres://app:app@localhost:5433/ascend?sslmode=disable
export DEV_ENDPOINTS ?= true

.DEFAULT_GOAL := help
.PHONY: help generate db-up db-down migrate seed reset run demo demo-rest chat test test-unit vet lint check psql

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

## reset: recreate the database, migrate and seed
reset: db-down db-up migrate seed

## run: start the API on :8080
run:
	go run ./cmd/api

## demo: fresh database, seeded, and the API running on :8080
demo: reset run

## demo-rest: walk the demo scenario over REST against a running, freshly seeded API (needs jq)
demo-rest:
	./scripts/demo.sh

## chat: chat with the assistant in the terminal (AS=sarah|bob|ada|...; needs ANTHROPIC_API_KEY on the API)
chat:
	go run ./cmd/chat -as $(or $(AS),sarah)

## test: run all tests (Postgres tests need Docker)
test:
	go test ./...

## test-unit: run tests that need no Docker
test-unit:
	go test -short ./...

## vet: run go vet
vet:
	go vet ./...

## lint: run golangci-lint (fetched and pinned via go run)
lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.10.1 run ./...

## check: vet, lint and run all tests
check: vet lint test

## psql: open a psql shell on the dev database
psql:
	psql "$(DATABASE_URL)"

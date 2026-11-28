SHELL := /bin/sh
BIN := bin
TEST_DATABASE_URL ?= postgres://localhost:5432/trendradar_test?sslmode=disable

.PHONY: help
help:
	@echo "TrendRadar targets:"
	@echo "  make init-db            Create PostgreSQL database (if missing) and apply migrations"
	@echo "  make build              Build API, worker, and initdb binaries into $(BIN)/"
	@echo "  make test               Run unit tests"
	@echo "  make test-integration   Run integration tests (needs TRENDRADAR_TEST_DATABASE_URL)"
	@echo "  make vet                go vet ./..."
	@echo "  make web-build          Type-check and build the frontend"
	@echo "  make reclassify         Recompute event categories with the current keyword tables"
	@echo "  make native-up          Build and start natively (PostgreSQL + API + background worker)"
	@echo "  make native-down        Stop native API/worker"
	@echo "  make native-status      Show native process and health status"
	@echo "  make native-logs        Follow native API/worker logs"
	@echo "  make dev-api            Run API in the foreground"
	@echo "  make dev-worker         Run worker in the foreground"
	@echo "  make up / down / logs   Docker Compose lifecycle"
	@echo "  make backup             Dump PostgreSQL to backups/trendradar.sql"
	@echo "  make restore FILE=...   Restore a dump (dangerous; stops api/worker first)"

.PHONY: init-db
init-db:
	./scripts/init-db.sh

.PHONY: build
build:
	mkdir -p $(BIN)
	CGO_ENABLED=0 go build -trimpath -o $(BIN)/trendradar-initdb ./cmd/initdb
	CGO_ENABLED=0 go build -trimpath -o $(BIN)/trendradar-api ./cmd/api
	CGO_ENABLED=0 go build -trimpath -o $(BIN)/trendradar-worker ./cmd/worker

.PHONY: test
test:
	go test ./...

.PHONY: test-integration
test-integration:
	TRENDRADAR_TEST_DATABASE_URL="$(TEST_DATABASE_URL)" go test ./internal/integration -v

.PHONY: vet
vet:
	go vet ./...

.PHONY: web-build
web-build:
	cd web && npm ci --no-audit --no-fund && npm run build

.PHONY: reclassify
reclassify:
	go run ./cmd/reclassify

.PHONY: dev-api
dev-api:
	go run ./cmd/api

.PHONY: dev-worker
dev-worker:
	go run ./cmd/worker

.PHONY: native-build
native-build: build web-build

.PHONY: native-up
native-up:
	./scripts/native-up.sh

.PHONY: native-up-fast
native-up-fast:
	./scripts/native-up.sh --no-build

.PHONY: native-down
native-down:
	./scripts/native-down.sh

.PHONY: native-status
native-status:
	./scripts/native-status.sh

.PHONY: native-logs
native-logs:
	./scripts/native-logs.sh

.PHONY: up
up:
	docker compose up --build -d

.PHONY: down
down:
	docker compose down

.PHONY: logs
logs:
	docker compose logs -f --tail=100

.PHONY: backup
backup:
	mkdir -p backups
	docker compose exec -T db pg_dump -U trendradar -d trendradar --format=plain --no-owner > backups/trendradar.sql
	@echo "Backup written to backups/trendradar.sql"

.PHONY: restore
restore:
	@test -n "$(FILE)" || (echo "usage: make restore FILE=backups/trendradar.sql" && exit 1)
	docker compose stop api worker
	docker compose exec -T db psql -U trendradar -d trendradar -v ON_ERROR_STOP=1 < $(FILE)
	docker compose start api worker
	@echo "Restore complete"

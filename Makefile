.PHONY: tidy vet test test-race migrate-up migrate-down migrate-status gateway-run infra-up infra-down infra-ps frontend-install frontend-dev frontend-lint frontend-test frontend-build build-single bench bench-down prod-up prod-down

BACKEND_DIR := backend
FRONTEND_DIR := frontend
BENCH_DIR := bench
COMPOSE_FILE := deploy/docker-compose.yml
PROD_COMPOSE_FILE := deploy/docker-compose.prod.yml
BENCH_COMPOSE_FILE := deploy/docker-compose.bench.yml
MIGRATE_CMD := go run ./cmd/migrate
GATEWAY_CMD := go run ./cmd/gateway

ifneq (,$(wildcard .env))
include .env
export
endif

tidy:
	cd $(BACKEND_DIR) && go mod tidy

vet:
	cd $(BACKEND_DIR) && go vet ./... && go run ./cmd/gwlint ./...

test:
	cd $(BACKEND_DIR) && go test -v ./...

test-race:
	cd $(BACKEND_DIR) && go test -race -count=1 ./...

migrate-up:
	cd $(BACKEND_DIR) && $(MIGRATE_CMD) -action=up

migrate-down:
	cd $(BACKEND_DIR) && $(MIGRATE_CMD) -action=down

migrate-status:
	cd $(BACKEND_DIR) && $(MIGRATE_CMD) -action=status

gateway-run:
	cd $(BACKEND_DIR) && $(GATEWAY_CMD)

infra-up:
	docker compose -f $(COMPOSE_FILE) up -d --wait

infra-down:
	docker compose -f $(COMPOSE_FILE) down

infra-ps:
	docker compose -f $(COMPOSE_FILE) ps

frontend-install:
	pnpm --dir $(FRONTEND_DIR) install

frontend-dev:
	pnpm --dir $(FRONTEND_DIR) dev

frontend-lint:
	pnpm --dir $(FRONTEND_DIR) lint && pnpm --dir $(FRONTEND_DIR) typecheck

frontend-test:
	pnpm --dir $(FRONTEND_DIR) test

frontend-build:
	pnpm --dir $(FRONTEND_DIR) build

build-single: frontend-build
	@set -e; \
	mkdir -p $(BACKEND_DIR)/bin $(BACKEND_DIR)/internal/webui/dist; \
	cleanup() { rm -rf "$(CURDIR)/$(BACKEND_DIR)/internal/webui/dist"; }; \
	trap cleanup EXIT; \
	rm -rf $(BACKEND_DIR)/internal/webui/dist/*; \
	cp -R $(FRONTEND_DIR)/dist/. $(BACKEND_DIR)/internal/webui/dist/; \
	(cd $(BACKEND_DIR) && go build -tags embed_webui -trimpath -ldflags="-s -w" -o bin/gateway-single ./cmd/gateway)

bench:
	./$(BENCH_DIR)/scripts/run_bench.sh

bench-down:
	docker compose -p gateway-bench -f $(BENCH_COMPOSE_FILE) down -v --remove-orphans

prod-up:
	docker compose -p gateway-prod -f $(PROD_COMPOSE_FILE) up -d --build --wait

prod-down:
	docker compose -p gateway-prod -f $(PROD_COMPOSE_FILE) down

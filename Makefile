.PHONY: tidy vet test test-race migrate-up migrate-down migrate-status

BACKEND_DIR := backend
MIGRATE_CMD := go run ./cmd/migrate

ifneq (,$(wildcard .env))
include .env
export
endif

tidy:
	cd $(BACKEND_DIR) && go mod tidy

vet:
	cd $(BACKEND_DIR) && go vet ./...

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

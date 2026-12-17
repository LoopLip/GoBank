GO := go
COMPOSE := docker compose
.PHONY: help run build fmt lint test test-race test-integration coverage migrate-up migrate-down migrate-status docker-up docker-down monitoring-up reconcile smoke vulncheck admin demo load plans

.PHONY: docs-up
help:
	@echo "run build fmt lint test test-race test-integration coverage vulncheck"
	@echo "migrate-up migrate-down migrate-status docker-up docker-down monitoring-up"
	@echo "admin EMAIL=... reconcile demo smoke load plans docs-up"
run:
	$(GO) run ./cmd/api
build:
	$(GO) build -o bin/ ./cmd/...
fmt:
	gofmt -w cmd internal tests
lint:
	$(GO) vet -tags integration ./...
	$(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run ./...
test:
	$(GO) test ./...
test-race:
	$(GO) test -race ./...
test-integration:
	$(GO) test -race -tags integration -count=1 -timeout 10m ./tests/integration
coverage:
	$(GO) test -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out
migrate-up migrate-down migrate-status:
	$(GO) run ./cmd/migrate $(subst migrate-,,$@)
docker-up:
	$(COMPOSE) up --build -d --wait
docker-down:
	$(COMPOSE) --profile monitoring --profile docs down
docs-up:
	$(COMPOSE) --profile docs up --build -d --wait
monitoring-up:
	$(COMPOSE) --profile monitoring up --build -d --wait
reconcile:
	$(GO) run ./cmd/reconcile
admin:
	$(GO) run ./cmd/admin "$(EMAIL)"
demo:
	node scripts/demo.mjs
smoke:
	node scripts/demo.mjs --smoke
load:
	$(GO) test -tags integration ./tests/integration -run '^$$' -bench '^BenchmarkHTTP$$' -benchtime=1x -count=1 -timeout 10m -v
plans:
	$(GO) test -tags integration ./tests/integration -run '^TestQueryPlans$$' -count=1 -v
vulncheck:
	$(GO) run golang.org/x/vuln/cmd/govulncheck@v1.4.0 ./...

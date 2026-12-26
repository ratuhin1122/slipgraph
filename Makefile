GO_PACKAGES := ./cmd/... ./internal/... ./pkg/...
# Override these with preinstalled binaries when using an offline tool cache.
GOLANGCI_LINT ?= go run -p=1 github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
GOSEC ?= go run -p=1 github.com/securego/gosec/v2/cmd/gosec@v2.30.0
GOVULNCHECK ?= go run -p=1 golang.org/x/vuln/cmd/govulncheck@v1.9.0

.PHONY: up down migrate test test-unit lint gen build showcase-up seed demo benchmark gif restore-drill
ifeq ($(OS),Windows_NT)
PYTHON ?= python
else
PYTHON ?= python3
endif
SHOWCASE_COMPOSE := docker compose -f docker-compose.yml -f docker-compose.showcase.yml
up:
	docker compose up --build -d --wait
down:
	docker compose down
migrate:
	docker compose run --rm migrate
test-unit:
	$(PYTHON) -m unittest discover -s scripts -p "test_showcase*.py"
	go test -race $(GO_PACKAGES)
	npm --prefix web test
test: test-unit
	go test -race -tags=integration -timeout=5m ./internal/platform/database
	go test -race -tags=integration -timeout=20m ./internal/auth
	go test -tags=rlstest ./internal/platform/database -run=TestTenantFilterFaultInjection
	go test -race -tags=integration,rlstest -timeout=20m ./internal/auth
	go test ./internal/risk "-run=^$$" -bench=BenchmarkImpact -benchtime=3x
lint:
	go vet $(GO_PACKAGES)
	$(GOLANGCI_LINT) run $(GO_PACKAGES)
	$(GOSEC) -exclude-generated $(GO_PACKAGES)
	$(GOVULNCHECK) $(GO_PACKAGES)
	npm --prefix web run typecheck
	npm --prefix web run lint
	npm --prefix web audit --audit-level=low
gen:
	go run -p=1 github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate
	go run -p=1 github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.5.1 --config api/oapi-codegen.yaml api/openapi.yaml
	npm --prefix web run gen
build:
	go build $(GO_PACKAGES)
	npm --prefix web run build

# Explicit local demo profile; normal credentials, policy, RLS and quotas remain active.
showcase-up:
	$(SHOWCASE_COMPOSE) up --build -d --wait
seed: showcase-up
	$(PYTHON) scripts/showcase_seed.py
demo: seed
	$(PYTHON) scripts/showcase_demo.py
benchmark:
	$(PYTHON) scripts/search_benchmark.py
gif:
	$(PYTHON) scripts/showcase_gif.py

# Back up, restore into a fresh database and verify it. Uses throwaway projects only.
restore-drill:
	$(PYTHON) scripts/restore_drill.py

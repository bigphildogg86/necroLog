BINARY  := necrolog
MODULE  := github.com/Dmetrikx/necrolog
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: dev dev-backend dev-frontend build build-backend build-frontend sqlc test test-v \
	discover fixtures deploy-check deploy-status deploy-logs clean help

# ── Development ────────────────────────────────────────────────────────────────

dev: ## Run backend and frontend concurrently
	$(MAKE) -j2 dev-backend dev-frontend

dev-backend: ## Run the Go API server
	go run ./cmd/server

dev-frontend: ## Run the Vite dev server
	cd web && npm run dev

# ── Build ──────────────────────────────────────────────────────────────────────

build: build-frontend build-backend ## Build everything (frontend first, embedded in binary)

build-frontend:
	cd web && npm run build

build-backend:
	go build -ldflags "-X $(MODULE)/internal/version.Version=$(VERSION)" -o bin/$(BINARY) ./cmd/server

# ── Code Generation ────────────────────────────────────────────────────────────

sqlc: ## Regenerate sqlc query code
	sqlc generate

# ── Testing ────────────────────────────────────────────────────────────────────

# -race is on by default: the scheduler runs several jobs concurrently and the
# session store is shared across requests, so data races are the failure mode
# most likely to reach production undetected.
test: ## Run all Go tests
	go test -race ./...

test-v: ## Run all Go tests (verbose)
	go test -race -v ./...

# ── Discovery ─────────────────────────────────────────────────────────────────

discover: ## Inspect the live game server and list its log files
	go run ./cmd/discover

fixtures: ## Re-capture log/RCON fixtures after a game update (writes to /tmp)
	go run ./cmd/discover -out /tmp/pzlogs
	@echo
	@echo "Samples in /tmp/pzlogs. Trim them, REDACT IP ADDRESSES, and copy the"
	@echo "lines you need into internal/ingest/logs/testdata/."
	@echo "See docs/DATA-SOURCES.md."

# ── Deployment ────────────────────────────────────────────────────────────────
#
# There is exactly one path to production: push to main, and
# .github/workflows/fly-deploy.yml deploys it. Deliberately no `make deploy` —
# two paths that can disagree about what is running is worse than one slow one.

deploy-check: ## Verify the working tree is ready to be pushed to main
	@echo "==> tests"
	@go test -race ./...
	@echo "==> vet"
	@go vet ./...
	@echo "==> frontend"
	@cd web && npm run build
	@echo "==> git"
	@test -z "$$(git status --porcelain)" || { echo "working tree is dirty"; exit 1; }
	@echo
	@echo "Ready. Push to main to deploy."

deploy-status: ## Show the deployed app's status
	fly status

deploy-logs: ## Tail production logs
	fly logs

# ── Utilities ─────────────────────────────────────────────────────────────────

clean: ## Remove build artifacts
	rm -rf bin/ web/dist/

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-20s\033[0m %s\n", $$1, $$2}'

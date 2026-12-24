# Fret: development tasks. `make help` lists the targets.

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
BIN     := bin/fret

.DEFAULT_GOAL := help

.PHONY: help
help: ## Shows this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[1m%-12s\033[0m %s\n", $$1, $$2}'

web/node_modules: web/pnpm-lock.yaml
	cd web && pnpm install --frozen-lockfile
	@touch web/node_modules

.PHONY: web
web: web/node_modules ## Builds the interface (web/build)
	cd web && pnpm run build

.PHONY: build
build: web ## Builds the full binary into bin/fret
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/fret

.PHONY: run
run: build ## Builds then runs Fret (data in ./data, warehouse ./downloads)
	./$(BIN) serve

.PHONY: dev-api
dev-api: ## Runs the API in development (combine with dev-web)
	FRET_DEV_CORS=http://localhost:5173 FRET_LOG_LEVEL=debug go run ./cmd/fret serve

.PHONY: dev-web
dev-web: web/node_modules ## Runs the interface with hot reload on :5173
	cd web && pnpm run dev

.PHONY: test
test: ## Runs the Go tests
	go test -race ./cmd/... ./internal/...

.PHONY: bench
bench: ## Measures the transfer engine against slow, limited and unstable servers
	go test -run '^$$' -bench Download -benchtime 3x ./internal/transfer

.PHONY: lint
lint: web/node_modules ## Checks the Go code and the interface
	golangci-lint run
	cd web && pnpm run check && pnpm run lint

.PHONY: fmt
fmt: web/node_modules ## Formats the Go code and the interface
	golangci-lint fmt
	cd web && pnpm run format

.PHONY: sqlc
sqlc: ## Regenerates the database access code from internal/store/queries
	sqlc generate

.PHONY: docker
docker: ## Builds the local Docker image fret:dev
	docker build --build-arg VERSION=$(VERSION) -t fret:dev .

KILN_IMAGE ?= ghcr.io/laidwin/kiln:v1

.PHONY: docs
docs: ## Builds the documentation site into site/ (Kiln, with Docker)
	docker run --rm --user "$$(id -u):$$(id -g)" -v "$(CURDIR)":/project $(KILN_IMAGE) build

.PHONY: docs-dev
docs-dev: ## Runs the documentation site with live reload on :4321 (Kiln, with Docker)
	docker run --rm -it -p 4321:4321 -v "$(CURDIR)":/project $(KILN_IMAGE) serve

.PHONY: clean
clean: ## Deletes build output
	rm -rf bin web/.svelte-kit site
	find web/build -mindepth 1 ! -name .gitkeep -delete 2>/dev/null || true

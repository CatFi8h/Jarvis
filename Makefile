# Developer entry points. CI runs `make vet test lint build`.
BIN   ?= bin/jarvis
IMAGE ?= jarvis-bot

SQLC  ?= go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1

REDOCLY ?= npx --yes @redocly/cli@2.99.0
PNPM    ?= npx --yes pnpm@12.30.1

.PHONY: build test vet lint run docker sqlc sqlc-check db-up seed-dev migrate-status openapi-lint web web-check web-dev

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
LDFLAGS := -X jarvis-bot/internal/platform/buildinfo.Version=$(VERSION) -X jarvis-bot/internal/platform/buildinfo.Commit=$(COMMIT)

build:
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/jarvis

test:
	go test ./...

vet:
	go vet ./...

lint:
	golangci-lint run

run:
	go run ./cmd/jarvis

docker:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t $(IMAGE) .

# Regenerate internal/store/storedb from internal/store/queries/*.sql.
sqlc:
	$(SQLC) generate

# Fails if the committed generated code is stale (CI).
sqlc-check: sqlc
	git diff --exit-code -- internal/store/storedb
	@test -z "$$(git status --porcelain -- internal/store/storedb)" || { echo "untracked files in internal/store/storedb"; exit 1; }

# Start only Postgres from docker-compose.yml (for run.sh / go run / DB tests).
db-up:
	docker compose up -d --wait postgres

# Wipe + fill the local jarvis_dev database (next to DATABASE_URL's) with 10k
# fake users, watches, poll runs and alerts, then time the admin queries.
seed-dev:
	go run ./cmd/jarvis seed-dev $(SEED_ARGS)

migrate-status:
	go run ./cmd/jarvis migrate status

# Lint the API contract (needs Node / npx).
openapi-lint:
	$(REDOCLY) lint api/openapi.yaml

# SPA: build web/ into internal/webui/dist (embedded by the next go build).
web:
	cd web && $(PNPM) install --frozen-lockfile && $(PNPM) build

# SPA checks (CI): lint, typecheck, tests, and the API types are current.
web-check:
	cd web && $(PNPM) install --frozen-lockfile && $(PNPM) lint && $(PNPM) typecheck && $(PNPM) test
	cd web && $(PNPM) gen:api && git diff --exit-code -- src/api/schema.d.ts

# SPA dev server on :5173, proxying /api to the Go server on :8090.
web-dev:
	cd web && $(PNPM) dev

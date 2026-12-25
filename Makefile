# Developer entry points. CI runs `make vet test lint build`.
BIN   ?= bin/jarvis
IMAGE ?= jarvis-bot

SQLC  ?= go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1

REDOCLY ?= npx --yes @redocly/cli@2.99.0

.PHONY: build test vet lint run docker sqlc sqlc-check db-up migrate-status openapi-lint

build:
	go build -o $(BIN) ./cmd/jarvis

test:
	go test ./...

vet:
	go vet ./...

lint:
	golangci-lint run

run:
	go run ./cmd/jarvis

docker:
	docker build -t $(IMAGE) .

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

migrate-status:
	go run ./cmd/jarvis migrate status

# Lint the API contract (needs Node / npx).
openapi-lint:
	$(REDOCLY) lint api/openapi.yaml

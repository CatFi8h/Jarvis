# Developer entry points. CI runs `make vet test lint build`.
BIN   ?= bin/jarvis
IMAGE ?= jarvis-bot

.PHONY: build test vet lint run docker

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

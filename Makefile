# Droxy agent. Override any variable: make run LISTEN=127.0.0.1:9443 EXEC=true
BIN      ?= dist/droxy-agent
LISTEN   ?= 127.0.0.1:8443
DATA_DIR ?= $(HOME)/.droxy
EXEC     ?=
READONLY ?=
CONTAINER ?= droxy-agent

.DEFAULT_GOAL := help
.PHONY: help build run test vet fmt tidy clean fingerprint \
        up down restart logs token rebuild container-fp

help: ## show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-14s\033[0m %s\n",$$1,$$2}'

## ---- local binary ----
build: ## build static binary into dist/
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BIN) .

run: build ## run the agent locally (LISTEN, DATA_DIR, EXEC=true, READONLY=true)
	DROXY_LISTEN=$(LISTEN) DROXY_DATA_DIR=$(DATA_DIR) \
	DROXY_ALLOW_EXEC=$(EXEC) DROXY_READ_ONLY=$(READONLY) $(BIN)

fingerprint: build ## print the local agent's certificate fingerprint
	DROXY_DATA_DIR=$(DATA_DIR) $(BIN) fingerprint

vet: ## go vet
	go vet ./...

fmt: ## gofmt all sources
	gofmt -w .

test: vet ## run vet + tests
	go test ./...

tidy: ## go mod tidy
	go mod tidy

clean: ## remove build output
	rm -rf dist

## ---- docker compose ----
up: ## build and start the agent container (EXEC=true to enable shells)
	DROXY_ALLOW_EXEC=$(EXEC) docker compose up -d --build

rebuild: up ## alias for up

down: ## stop and remove the container (data volume is kept)
	docker compose down

restart: ## restart the container (keeps token + cert)
	docker compose restart

logs: ## follow the container logs
	docker compose logs -f --tail=100

token: ## rotate the access token and print the new one
	DROXY_ROTATE_TOKEN=true DROXY_ALLOW_EXEC=$(EXEC) docker compose up -d
	@sleep 3
	@docker logs $(CONTAINER) 2>&1 | grep -E "TOKEN|fingerprint"
	@DROXY_ALLOW_EXEC=$(EXEC) docker compose up -d >/dev/null 2>&1
	@echo "(rotate flag cleared; the token above is the only copy)"

container-fp: ## fingerprint of the containerised agent
	docker exec $(CONTAINER) /droxy fingerprint

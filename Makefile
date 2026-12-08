# Droxy agent. Override any variable: make run LISTEN=127.0.0.1:9443 EXEC=true
BIN      ?= dist/droxy-agent
LISTEN   ?= 127.0.0.1:8443
DATA_DIR ?= $(HOME)/.droxy
EXEC     ?=
MTLS     ?=
NAME     ?=
DAYS     ?= 365
READONLY ?=
CONTAINER ?= droxy-agent
# Only override .env when the variable is given on the make command line (EXEC=true, MTLS=true).
COMPOSE_ENV = $(if $(EXEC),DROXY_ALLOW_EXEC=$(EXEC)) $(if $(MTLS),DROXY_MTLS=$(MTLS))

.DEFAULT_GOAL := help
.PHONY: help build run test vet fmt tidy clean fingerprint \
        env up down restart logs token rebuild container-fp issue-client list-clients revoke-client \
        install-daemon uninstall-daemon

help: ## show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-14s\033[0m %s\n",$$1,$$2}'

## ---- local binary ----
build: ## build static binary into dist/
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BIN) .

run: build ## run the agent locally (LISTEN, DATA_DIR, EXEC=true, READONLY=true)
	DROXY_LISTEN=$(LISTEN) DROXY_DATA_DIR=$(DATA_DIR) \
	DROXY_ALLOW_EXEC=$(EXEC) DROXY_READ_ONLY=$(READONLY) DROXY_MTLS=$(MTLS) $(BIN)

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
env: ## create .env from .env.example (if missing)
	@test -e .env && echo ".env already exists" || (cp .env.example .env && echo "created .env: edit it, then run make up")

up: ## build and start the container (settings from .env; EXEC=/MTLS= override)
	$(COMPOSE_ENV) docker compose up -d --build

rebuild: up ## alias for up

down: ## stop and remove the container (data volume is kept)
	docker compose down

restart: ## restart the container (keeps token + cert)
	docker compose restart

logs: ## follow the container logs
	docker compose logs -f --tail=100

token: ## rotate the access token and print the new one
	DROXY_ROTATE_TOKEN=true $(COMPOSE_ENV) docker compose up -d
	@sleep 3
	@docker logs $(CONTAINER) 2>&1 | grep -E "TOKEN|fingerprint"
	@DROXY_ROTATE_TOKEN=false $(COMPOSE_ENV) docker compose up -d >/dev/null 2>&1
	@echo "(rotate flag cleared; the token above is the only copy)"

container-fp: ## fingerprint of the containerised agent
	docker exec $(CONTAINER) /droxy fingerprint

## ---- mutual TLS client certificates (container must run with MTLS=true) ----
issue-client: ## issue a client cert: make issue-client NAME=laptop [DAYS=365] -> NAME.pem
	@test -n "$(NAME)" || (echo "usage: make issue-client NAME=laptop"; exit 1)
	@test ! -e "$(NAME).pem" || (echo "$(NAME).pem already exists"; exit 1)
	@umask 077 && docker exec $(CONTAINER) /droxy issue-client $(NAME) $(DAYS) > $(NAME).pem
	@echo "wrote $(NAME).pem (cert + private key, mode 600): import it in the desktop app, then delete or vault it"

list-clients: ## list issued client certificates
	docker exec $(CONTAINER) /droxy list-clients

revoke-client: ## revoke a client cert immediately: make revoke-client NAME=laptop
	@test -n "$(NAME)" || (echo "usage: make revoke-client NAME=laptop"; exit 1)
	docker exec $(CONTAINER) /droxy revoke-client $(NAME)

install-daemon: build ## install native systemd daemon (requires sudo)
	sudo ./deploy/install.sh --bin $(BIN)

uninstall-daemon: ## uninstall native systemd daemon (keeps config+data)
	sudo ./deploy/uninstall.sh

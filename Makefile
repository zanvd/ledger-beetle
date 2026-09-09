COMPOSE_CMD = docker compose -f docker-compose.yaml

DATA_DIR := $(shell pwd)/data

BUF_DIR := $(CURDIR)/src/grpcsrv/bin/buf

E2E_BASE_URL ?= http://localhost:8080
E2E_GRPC_ADDR ?= localhost:9090
export E2E_BASE_URL
export E2E_GRPC_ADDR

.PHONY: setup
setup:
	mkdir -p data && \
	docker run --security-opt seccomp=unconfined \
		-v $(DATA_DIR):/data \
		ghcr.io/tigerbeetle/tigerbeetle format --cluster=0 --replica=0 --replica-count=3 /data/0_0.tigerbeetle && \
	docker run --security-opt seccomp=unconfined \
		-v $(DATA_DIR):/data \
		ghcr.io/tigerbeetle/tigerbeetle format --cluster=0 --replica=1 --replica-count=3 /data/0_1.tigerbeetle && \
	docker run --security-opt seccomp=unconfined \
		-v $(DATA_DIR):/data \
		ghcr.io/tigerbeetle/tigerbeetle format --cluster=0 --replica=2 --replica-count=3 /data/0_2.tigerbeetle

.PHONY: down
down:
	@$(COMPOSE_CMD) down

.PHONY: restart
restart: down up

.PHONY: up
up:
	@$(COMPOSE_CMD) up --build --watch

.PHONY: up-detached
up-detached:
	@$(COMPOSE_CMD) up --build -d

$(BUF_DIR): src/grpcsrv/tools/go.mod src/grpcsrv/tools/go.sum
	cd src/grpcsrv/tools && go build -o $(BUF_DIR) github.com/bufbuild/buf/cmd/buf

.PHONY: proto
proto: $(BUF_DIR)
	cd src/grpcsrv && $(BUF_DIR) generate

.PHONY: proto-lint
proto-lint: $(BUF_DIR)
	cd src/grpcsrv && $(BUF_DIR) lint

.PHONY: openapi
openapi:
	cd src && go run ./cmd/openapi

.PHONY: test
test:
	cd src && go test -race ./...

.PHONY: test-e2e
test-e2e:
	@$(COMPOSE_CMD) up -d --build
	(cd src && go test -tags e2e ./e2e/...); \
	status=$$?; \
	$(COMPOSE_CMD) down; \
	exit $$status

# The load generator drives one transport per run, named as its first
# argument; TRANSPORT picks which, e.g.
#   make test-load TRANSPORT=grpc ARGS="-duration 10s"
TRANSPORT ?= http

.PHONY: test-load
test-load:
	cd src && go run ./cmd/loadtest $(TRANSPORT) $(ARGS)

# test-load-docker runs the load generator as a sibling container in the same
# (host) network as the service, instead of from the host machine — avoids
# any port-forwarding path between the host and the Docker network (notably
# Docker Desktop's VM boundary) skewing high-concurrency results.
.PHONY: test-load-docker
test-load-docker:
	@$(COMPOSE_CMD) --profile loadtest build loadtest
	@$(COMPOSE_CMD) --profile loadtest run --rm loadtest $(TRANSPORT) $(ARGS)

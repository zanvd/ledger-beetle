COMPOSE_CMD = docker compose -f docker-compose.yaml

DATA_DIR := $(shell pwd)/data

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

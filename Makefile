.PHONY: help infra-up infra-down infra-logs infra-clean \
        dev dev-auth dev-ticketing dev-payment dev-mail dev-dlq dev-web \
        web web-build web-start \
        build build-auth build-ticketing build-payment build-dlq clean \
        migrate migrate-auth-up migrate-ticketing-up migrate-payment-up migrate-dlq-up \
        test lint format direnv-allow integration-test integration-test-race \
        hooks-install hooks-uninstall \
        e2e-keys e2e-up e2e-down e2e-status e2e-logs e2e \
        act-list act-unit act-integration act-e2e act-test act-deploy act-all act-cache-clean \
        obs-up obs-down obs-clean obs-status obs-logs \
        k6-smoke k6-load k6-stress

# Pin the Go toolchain for all recipes. The locally installed go1.27.1-X build
# writes export data format v4, which no released golang.org/x/tools reads
# (max v3), breaking mockery/golangci-lint/gopls. Released go1.26.4 writes v2.
GOTOOLCHAIN ?= go1.26.4
export GOTOOLCHAIN

E2E_COMPOSE := docker/docker-compose.e2e.yml
E2E_KEYS    := docker/e2e/keys

ACT_IMAGE ?= catthehacker/ubuntu:act-latest
ACT_CACHE_VOLUMES := \
	-v ticketbus-act-gomod:/root/go/pkg/mod \
	-v ticketbus-act-gocache:/root/.cache/go-build
ACT_FLAGS := -b --network host --pull=false --no-cache-server --rm \
	-P ubuntu-latest=$(ACT_IMAGE) \
	--container-options "$(ACT_CACHE_VOLUMES)" \
	--env HOST_REPO_ROOT=$(CURDIR) \
	--env ACT=true

OBS_COMPOSE := docker/docker-compose.obs.yml
LOGS_DIR    := logs

# Default target
help:
	@echo "TicketBus development commands:"
	@echo "  make infra-up              Start Docker infrastructure"
	@echo "  make infra-down            Stop Docker infrastructure"
	@echo "  make infra-logs            Tail Docker logs"
	@echo "  make infra-clean           Stop and remove volumes"
	@echo ""
	@echo "  make dev-auth              Run auth service"
	@echo "  make dev-ticketing         Run ticketing service"
	@echo "  make dev-payment           Run payment service"
	@echo "  make dev-mail              Run mail service"
	@echo "  make dev-web               Run Next.js frontend"
	@echo "  make web                   Build frontend and run with next start (production)"
	@echo ""
	@echo "  make build                 Build all binaries to bin/"
	@echo "  make clean                 Remove bin/ directory"
	@echo ""
	@echo "  make direnv-allow          Allow all .envrc files"
	@echo "  make hooks-install         Install the pre-push act hook"
	@echo "  make hooks-uninstall       Restore Git's default hooks path"
	@echo ""
	@echo "  make migrate               Run all migrations"
	@echo "  make test                  Run all tests"
	@echo "  make test-fast             Run tests without race detector"
	@echo "  make test-coverage         Run tests with coverage report"
	@echo "  make test-race             Run concurrency tests x10"
	@echo "  make integration-test      Run integration tests (needs Docker)"
	@echo "  make integration-test-race Run integration tests with race detector"
	@echo "  make mocks                 Regenerate mockery mocks"
	@echo "  make lint                  Run Go linter"
	@echo "  make format                Format Go code"
	@echo ""
	@echo "  make e2e-up                Start the e2e stack (Traefik on :8100)"
	@echo "  make e2e-down              Stop the e2e stack and delete its volumes"
	@echo "  make e2e-status            Show e2e container status"
	@echo "  make e2e-logs              Tail e2e logs"
	@echo "  make e2e                   Start the e2e stack, run tests/e2e, tear it down"
	@echo ""
	@echo "  make act-unit              Run the CI unit job locally with act"
	@echo "  make act-integration       Run the CI integration job locally with act"
	@echo "  make act-e2e               Run the CI e2e job locally with act"
	@echo "  make act-test              Run the whole Test workflow locally with act"
	@echo "  make act-deploy            Build every image locally with act (no registry push)"
	@echo "  make act-all               act-test, then act-deploy"
	@echo "  make act-cache-clean       Remove persistent Docker volumes used by act"
	@echo ""
	@echo "  make obs-up                Start collector + Tempo + Loki + Prometheus + Grafana"
	@echo "  make obs-down              Stop the observability stack"
	@echo "  make obs-clean             Stop it and delete the Tempo/Loki/Prometheus/Grafana volumes"
	@echo "  make obs-status            Show observability container status"
	@echo "  make obs-logs              Tail collector / Loki / Grafana logs"
	@echo ""
	@echo "  make k6-smoke              Run k6 smoke test (5 VUs, 1m)"
	@echo "  make k6-load               Run k6 load test (50 VUs, 5m)"
	@echo "  make k6-stress             Run k6 stress test (10→300 VUs, 10m)"

# Infrastructure
infra-up:
	docker compose -f docker/docker-compose.yml up -d

infra-down:
	docker compose -f docker/docker-compose.yml down

infra-logs:
	docker compose -f docker/docker-compose.yml logs -f

infra-clean:
	docker compose -f docker/docker-compose.yml down -v

dev:
	@echo "starting all services..."
	@$(MAKE) dev-auth & \
	$(MAKE) dev-ticketing & \
	$(MAKE) dev-payment & \
	$(MAKE) dev-mail & \
	$(MAKE) dev-dlq & \
	$(MAKE) dev-web  & \
	wait

# Services
# .env and .envrc live next to the entrypoint. direnv exec loads them but keeps
# the working directory at the repo root, so the package path stays root-relative.
#
# Output is teed to $(LOGS_DIR)/<service>.log so the observability collector can
# tail it. `bash -o pipefail` is required: without it the pipeline's exit status
# is tee's, and a crashed service would still report success. Make's default
# shell is /bin/sh, which is dash on Debian/Ubuntu and has no pipefail.
dev-auth:
	@mkdir -p $(LOGS_DIR)
	@bash -o pipefail -c 'direnv exec service/auth/cmd/api go run ./service/auth/cmd/api 2>&1 | tee $(LOGS_DIR)/auth.log'

dev-ticketing:
	@mkdir -p $(LOGS_DIR)
	@bash -o pipefail -c 'direnv exec service/ticketing/cmd/api go run ./service/ticketing/cmd/api 2>&1 | tee $(LOGS_DIR)/ticketing.log'

dev-payment:
	@mkdir -p $(LOGS_DIR)
	@bash -o pipefail -c 'direnv exec service/payment/cmd/api go run ./service/payment/cmd/api 2>&1 | tee $(LOGS_DIR)/payment.log'

dev-mail:
	@mkdir -p $(LOGS_DIR)
	@bash -o pipefail -c 'direnv exec service/mail/cmd/api go run ./service/mail/cmd/api 2>&1 | tee $(LOGS_DIR)/mail.log'

dev-dlq:
	@mkdir -p $(LOGS_DIR)
	@bash -o pipefail -c 'direnv exec service/dlq/cmd/api go run ./service/dlq/cmd/api 2>&1 | tee $(LOGS_DIR)/dlq.log'

dev-web:
	pnpm run dev

web-build:
	pnpm run build

web-start: web-build
	pnpm run start

web: web-start

direnv-allow:
	direnv allow service/auth/cmd/api
	direnv allow service/ticketing/cmd/api
	direnv allow service/payment/cmd/api
	direnv allow service/dlq/cmd/api

# Git hooks. The pre-push hook runs act-unit for feature branches and act-test
# for master/v* tags. core.hooksPath keeps the script versioned with the repo, so
# each clone only needs `make hooks-install` once.
hooks-install:
	git config core.hooksPath .githooks
	chmod +x .githooks/pre-push
	@echo "pre-push hook installed (bypass: ACT_PREPUSH=off git push)"

hooks-uninstall:
	@git config --unset core.hooksPath 2>/dev/null || true
	@echo "pre-push hook uninstalled"

# Builds
build: build-auth build-ticketing build-payment build-mail build-dlq

build-auth:
	@mkdir -p bin
	go build -o bin/auth-service ./service/auth/cmd/api

build-ticketing:
	@mkdir -p bin
	go build -o bin/ticketing-service ./service/ticketing/cmd/api

build-payment:
	@mkdir -p bin
	go build -o bin/payment-service ./service/payment/cmd/api

build-mail:
	@mkdir -p bin
	go build -o bin/mail-service ./service/mail/cmd/api

build-dlq:
	@mkdir -p bin
	go build -o bin/dlq-service ./service/dlq/cmd/api

clean:
	rm -rf bin

# Docker image builds
# SERVICE is the service name, matching the build path in docker/Dockerfile.
docker-build-auth:
	docker build -f docker/Dockerfile --build-arg SERVICE=auth -t ticketbus/auth-service:latest .

docker-build-ticketing:
	docker build -f docker/Dockerfile --build-arg SERVICE=ticketing -t ticketbus/ticketing-service:latest .

docker-build-payment:
	docker build -f docker/Dockerfile --build-arg SERVICE=payment -t ticketbus/payment-service:latest .

docker-build-dlq:
	docker build -f docker/Dockerfile --build-arg SERVICE=dlq -t ticketbus/dlq-service:latest .

docker-build: docker-build-auth docker-build-ticketing docker-build-payment docker-build-dlq

# Docker migration image build (single image for all services)
docker-migrate-build:
	docker build -f docker/migrate.Dockerfile -t ticketbus/ticketbus-migrations:latest .

# Docker migration run (requires DB to be running, --network=host for localhost access)
docker-migrate-run-auth:
	docker run --rm --network=host ticketbus/ticketbus-migrations auth "$(DATABASE_URL_AUTH)" up

docker-migrate-run-ticketing:
	docker run --rm --network=host ticketbus/ticketbus-migrations ticketing "$(DATABASE_URL_TICKETING)" up

docker-migrate-run-payment:
	docker run --rm --network=host ticketbus/ticketbus-migrations payment "$(DATABASE_URL_PAYMENT)" up

docker-migrate-run-dlq:
	docker run --rm --network=host ticketbus/ticketbus-migrations dlq "$(DATABASE_URL_DLQ)" up

docker-migrate-run: docker-migrate-run-auth docker-migrate-run-ticketing docker-migrate-run-payment docker-migrate-run-dlq

# End-to-end stack (docker/docker-compose.e2e.yml)
e2e-keys:
	@mkdir -p $(E2E_KEYS)
	@test -f $(E2E_KEYS)/jwt_private.pem || \
		openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 \
			-out $(E2E_KEYS)/jwt_private.pem 2>/dev/null
	@test -f $(E2E_KEYS)/jwt_public.pem || \
		openssl pkey -in $(E2E_KEYS)/jwt_private.pem -pubout \
			-out $(E2E_KEYS)/jwt_public.pem 2>/dev/null
	@echo "e2e keys ready in $(E2E_KEYS)"

e2e-up: e2e-keys
	docker compose -f $(E2E_COMPOSE) up -d --build --wait

e2e-down:
	docker compose -f $(E2E_COMPOSE) down -v

e2e-status:
	docker compose -f $(E2E_COMPOSE) ps

e2e-logs:
	docker compose -f $(E2E_COMPOSE) logs -f

e2e: e2e-up
	@go -C tests/e2e test -tags=e2e -count=1 -timeout 20m -v ./...; \
	status=$$?; \
	echo; echo "==> tearing down e2e stack"; \
	$(MAKE) --no-print-directory e2e-down >/dev/null; \
	exit $$status

act-list:
	act -l

act-unit:
	act push -W .github/workflows/test.yml -j unit $(ACT_FLAGS)

act-integration:
	act push -W .github/workflows/test.yml -j integration $(ACT_FLAGS)

# e2e-keys runs on the host first: the keys are generated as the current user
# and mounted into the stack, so the root-run job never owns repo files.
act-e2e: e2e-keys
	act push -W .github/workflows/test.yml -j e2e $(ACT_FLAGS)

# The full Test workflow: unit, integration and e2e.
act-test: e2e-keys
	act push -W .github/workflows/test.yml $(ACT_FLAGS)

# Local CD: builds every service and the migration runner into the local Docker
# daemon as ticketbus/<service>-service:local. ACT=true makes the workflow skip
# the registry login and docker/build-push-action, so nothing is published.
act-deploy:
	act workflow_dispatch -W .github/workflows/deploy.yml \
		--input push=false $(ACT_FLAGS)

act-all: act-test act-deploy

act-cache-clean:
	docker volume rm -f ticketbus-act-gomod ticketbus-act-gocache

# Observability (logs only). The collector tails $(LOGS_DIR)/*.log written by the
# dev-* targets and ships them to Loki, so log aggregation needs no application
# change. Grafana is published on :3300 because the Next.js dev server already
# occupies :3000.
#
# obs-up creates $(LOGS_DIR) before starting the collector on purpose: the
# collector bind-mounts it, and if the host path does not exist Docker creates it
# owned by root — which then stops the host-side `tee` in the dev-* targets from
# writing into it.
obs-up:
	@mkdir -p $(LOGS_DIR)
	docker compose -f $(OBS_COMPOSE) up -d
	@echo "==> waiting for loki, tempo and prometheus"
	@for i in $$(seq 1 90); do \
		if curl -fsS http://localhost:3100/ready >/dev/null 2>&1 \
			&& curl -fsS http://localhost:3200/ready >/dev/null 2>&1 \
			&& curl -fsS http://localhost:9097/-/ready >/dev/null 2>&1; then \
			echo "loki, tempo and prometheus ready"; break; \
		fi; \
		if [ $$i -eq 90 ]; then echo "a backend did not become ready"; exit 1; fi; \
		sleep 1; \
	done
	@echo "grafana      http://localhost:3300  (admin/admin)"
	@echo "prometheus   http://localhost:9097"
	@echo "tempo        http://localhost:3200"
	@echo "loki         http://localhost:3100"

obs-down:
	docker compose -f $(OBS_COMPOSE) down

obs-clean:
	docker compose -f $(OBS_COMPOSE) down -v
	rm -rf $(LOGS_DIR)

obs-status:
	docker compose -f $(OBS_COMPOSE) ps

obs-logs:
	docker compose -f $(OBS_COMPOSE) logs -f

# Migrations. Each connection string is read from that service's .env through
# direnv, so the .env stays the single source of truth and no URL is duplicated
# here. Run `make direnv-allow` once first, otherwise direnv refuses to load the
# .env and these expand to empty.
# Override for a one-off run by exporting the variable:
#   DATABASE_URL_AUTH=postgres://... make migrate-auth-up
DATABASE_URL_AUTH      ?= $(shell direnv exec service/auth/cmd/api sh -c 'echo $$DATABASE_URL')
DATABASE_URL_TICKETING ?= $(shell direnv exec service/ticketing/cmd/api sh -c 'echo $$DATABASE_URL')
DATABASE_URL_PAYMENT   ?= $(shell direnv exec service/payment/cmd/api sh -c 'echo $$DATABASE_URL')
DATABASE_URL_DLQ       ?= $(shell direnv exec service/dlq/cmd/api sh -c 'echo $$DATABASE_URL')

migrate-auth-up:
	migrate -path migrations/auth -database "$(DATABASE_URL_AUTH)" up

migrate-ticketing-up:
	migrate -path migrations/ticketing -database "$(DATABASE_URL_TICKETING)" up

migrate-payment-up:
	migrate -path migrations/payment -database "$(DATABASE_URL_PAYMENT)" up

migrate-dlq-up:
	migrate -path migrations/dlq -database "$(DATABASE_URL_DLQ)" up

migrate: migrate-auth-up migrate-ticketing-up migrate-payment-up migrate-dlq-up

# Testing
test:
	go test -race -count=1 ./...

test-fast:
	go test -count=1 ./...

test-verbose:
	go test -race -count=1 -v ./...

test-coverage:
	go test -race -short -count=1 -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out
	@echo "✅ HTML report: open coverage.html"
	go tool cover -html=coverage.out -o bin/coverage.html

test-race:
	go test -race -count=10 ./service/payment/internal/application/... ./service/ticketing/internal/application/...

# Mock generation
mocks:
	mockery

INTEGRATION_SUITES := service/auth/tests/integration service/ticketing/tests/integration service/payment/tests/integration

integration-test:
	@for suite in $(INTEGRATION_SUITES); do \
		echo "==> $$suite"; \
		go test -tags=integration -count=1 -v ./$$suite/... || exit 1; \
	done

integration-test-race:
	@for suite in $(INTEGRATION_SUITES); do \
		echo "==> $$suite"; \
		go test -tags=integration -race -count=1 -v ./$$suite/... || exit 1; \
	done

# Linting
lint:
	golangci-lint run ./...

format:
	gofmt -w .

# k6 load testing
K6 ?= k6
TARGET_HOST ?= http://localhost:28000

k6-smoke:
	TARGET_HOST=$(TARGET_HOST) $(K6) run apps/k6/smoke.js

k6-load:
	TARGET_HOST=$(TARGET_HOST) $(K6) run apps/k6/load.js

k6-stress:
	TARGET_HOST=$(TARGET_HOST) $(K6) run apps/k6/stress.js

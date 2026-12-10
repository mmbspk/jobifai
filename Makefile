APP     := jobifai
BINARY  := ./$(APP)
MAIN    := ./cmd/server
IMAGE   := $(APP):latest
DB      := data/$(APP).db
# The complete Chromium regression suite exceeds one 45-minute run under race
# detection, so Go tests run through scripts/ci_plan.py exactly as CI does:
# internal/bot is split across JOBIFAI_BOT_SHARDS parallel processes, each with
# this overridable time budget.
GO_TEST_TIMEOUT ?= 45m
JOBIFAI_BOT_SHARDS ?= 4
GO_TEST_ENV := GO_TEST_TIMEOUT=$(GO_TEST_TIMEOUT) JOBIFAI_BOT_SHARDS=$(JOBIFAI_BOT_SHARDS)

.PHONY: all build run dev start test test-web test-coverage test-all test-all-e2e lint clean docker docker-run web-dev web-build e2e-server test-e2e test-e2e-ui deploy-gcp deploy-gcp-rollout obs-up obs-down obs-logs

all: build

## build: compile the server binary
build:
	bash scripts/build.sh go build -trimpath -o $(BINARY) $(MAIN)

## web-dev: start Vite dev server (proxies /api → Go on :8081)
web-dev:
	cd web && npm run dev

## web-build: build the React frontend into web/dist
web-build:
	cd web && npm run build

## run: build frontend + server then start (port 8081), killing any existing instance first
run: web-build build
	@pkill -f '$(BINARY)' 2>/dev/null || true
	@sleep 0.5
	$(BINARY)

## start: run backend + frontend dev server together (Ctrl-C stops both)
start:
	@trap 'kill 0' INT; \
	bash scripts/build.sh go run $(MAIN) & \
	cd web && npm run dev & \
	wait

dev:
	air --build.cmd "bash scripts/build.sh go build -o ./tmp/main $(MAIN)"

## test: run Go tests (race detector, CI sharding)
test:
	$(GO_TEST_ENV) python3 scripts/ci_plan.py go

## test-web: run frontend unit tests (Vitest)
test-web:
	cd web && npm test

## test-coverage: Go + frontend coverage reports (informational)
test-coverage:
	$(GO_TEST_ENV) python3 scripts/ci_plan.py go
	go tool cover -func=coverage.out | tail -1
	cd web && npm run test:coverage

## test-all: Go unit/integration + frontend unit tests
test-all: test test-web

## test-all-e2e: test-all + Playwright e2e (builds frontend first)
test-all-e2e: test-all test-e2e

## lint: run golangci-lint and web ESLint
lint:
	golangci-lint run ./...
	cd web && npm run lint

## tidy: tidy and verify modules
tidy:
	go mod tidy
	go mod verify

## clean: remove build artefacts and local database
clean:
	rm -f $(BINARY)
	rm -f $(DB)

## docker: build the Docker image
docker:
	bash scripts/build.sh docker -t $(IMAGE) .

## docker-run: run the Docker image with persistent volumes
docker-run:
	docker run --rm -it \
		-p 8081:8081 \
		-v "$$(pwd)/data:/app/data" \
		-v "$$(pwd)/job_applications:/app/job_applications" \
		-v "$$(pwd)/resume_style:/app/resume_style" \
		$(IMAGE)

## migrate-status: show current migration version
migrate-status: build
	@sqlite3 $(DB) "SELECT version_id FROM goose_db_version ORDER BY id DESC LIMIT 1;" 2>/dev/null || echo "no db yet"

## help: list targets with descriptions
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## /  /'

## e2e-server: build Go binary and start server with a fresh test DB (used by Playwright webServer)
e2e-server:
	rm -f /tmp/e2e-test.db
	bash scripts/build.sh go build -trimpath -o /tmp/jobifai-e2e $(MAIN)
	JWT_SECRET=e2e-test-secret-do-not-use-in-prod JOBIFAI_E2E=1 /tmp/jobifai-e2e -db /tmp/e2e-test.db -addr :18081

## test-e2e: build frontend then run Playwright e2e tests
test-e2e: web-build
	cd web && npx playwright test

## test-e2e-ui: open Playwright interactive UI (local dev only)
test-e2e-ui: web-build
	cd web && npx playwright test --ui

## deploy-gcp: build (from main), push image, roll out on jobifai-vm
deploy-gcp:
	./infra/gcp/deploy.sh

## deploy-gcp-rollout: pull latest image on VM only (no local build)
deploy-gcp-rollout:
	./infra/gcp/deploy.sh --rollout-only

## obs-up: start local observability stack (Loki + Grafana + Alloy file-source)
obs-up:
	docker compose -f infra/observability/docker-compose.observability.yml up -d

## obs-down: stop and remove local observability stack
obs-down:
	docker compose -f infra/observability/docker-compose.observability.yml down

## obs-logs: show Alloy logs from the local stack
obs-logs:
	docker compose -f infra/observability/docker-compose.observability.yml logs -f alloy

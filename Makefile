
# ACCMIS PLATFORM — MAKEFILE

SHELL := /usr/bin/env bash
.DEFAULT_GOAL := help

COMPOSE := docker compose -f docker-compose.yml
PG_EXEC := $(COMPOSE) exec -T -e PGPASSWORD=$${POSTGRES_SUPERUSER_PASSWORD:-dev_sovereign_pg18_secret} postgres psql -U postgres -d accmis_sovereign -v ON_ERROR_STOP=1

.PHONY: help up down restart logs ps \
        init-infra gen-dev-tls migrate seed seed-demo demo-reset \
        bootstrap-models generate-fixtures \
        codegen codegen-sqlc codegen-proto codegen-openapi \
        lint lint-go lint-rust lint-python lint-web \
        test-invariants test-temporal test-all \
        verify-offline-ai verify-zero-db-coupling

help: ## Show all sovereign platform commands
	@awk 'BEGIN {FS = ":.*##"; printf "\n\033[1mACCMIS Sovereign Platform Commands:\033[0m\n"} /^[a-zA-Z_-]+:.*?##/ { printf "  \033[36m%-24s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

# 1. INFRASTRUCTURE & SERVICE LIFECYCLE

up: ## Start sovereign local stack (Postgres 18.7, Valkey, NATS, SeaweedFS, OpenBao, Keycloak, Temporal, Services)
	$(COMPOSE) up -d --build
	@$(MAKE) init-infra

down: ## Stop all containers cleanly
	$(COMPOSE) down

restart: ## Restart application services without wiping data volumes
	$(COMPOSE) restart core-go-api core-go-worker crypto-vault-rust ai-voice-python web-portal

logs: ## Tail logs across Go, Rust, Python, and Next.js services
	$(COMPOSE) logs -f core-go-api core-go-worker crypto-vault-rust ai-voice-python web-portal

ps: ## Display running container health status
	$(COMPOSE) ps

init-infra: ## Bootstrap Keycloak DB, app role password, OpenBao KMS Transit keys, and SeaweedFS WORM bucket
	@COMPOSE="$(COMPOSE)" bash ./scripts/init-stack.sh

gen-dev-tls: ## Generate git-ignored development mTLS material for the vault and Go client
	@bash ./scripts/gen-dev-tls.sh

# 2. DATABASE MIGRATIONS, KENYAN BASELINE SEEDING & INSTANT DEMO R

migrate: ## Apply PostgreSQL 18.7 kernel DDL migrations & quarterly KPI materialized views
	@echo "==> Applying PostgreSQL 18.7 migrations (uuidv7, WITHOUT OVERLAPS, FORCE RLS)..."
	@set -euo pipefail; for f in $$(ls -1 db/migrations/*.sql | sort); do \
		echo "    -> Executing $$f"; \
		cat "$$f" | $(PG_EXEC) || exit 1; \
	done

seed: ## Load reference data only (47 counties, statutory rules). Demo rows are NOT loaded.
	@echo "==> Seeding reference data (counties + statutory rules)..."
	@for f in $$(ls -1 db/reference/*.sql | sort); do \
		echo "    -> Seeding $$f"; \
		cat "$$f" | $(PG_EXEC); \
	done

seed-demo: ## Load demo-only rows (refuses unless DEMO_MODE=true and ENV != production)
	@if [ "$${DEMO_MODE:-}" != "true" ]; then \
		echo "ERROR: make seed-demo requires DEMO_MODE=true (demo data must never be loaded by accident)." >&2; \
		exit 1; \
	fi
	@if [ "$$(printf '%s' "$${ENV:-}" | tr '[:upper:]' '[:lower:]')" = "production" ]; then \
		echo "ERROR: make seed-demo refuses to run with ENV=production." >&2; \
		exit 1; \
	fi
	@test -d db/seeds/demo || { echo "ERROR: db/seeds/demo/ is missing" >&2; exit 1; }
	@echo "==> Loading DEMO-ONLY rows (DEMO_MODE=true, ENV=$${ENV:-demo})..."
	@for f in $$(ls -1 db/seeds/demo/*.sql | sort); do \
		echo "    -> Seeding $$f"; \
		cat "$$f" | $(PG_EXEC); \
	done
	@echo "==> Demo rows now present (all is_demo = true):"
	@$(PG_EXEC) -c "SELECT 'staff_officers' AS table_name, count(*) FROM staff_officers WHERE is_demo \
UNION ALL SELECT 'advocates', count(*) FROM advocates WHERE is_demo \
UNION ALL SELECT 'advocate_sanctions', count(*) FROM advocate_sanctions WHERE is_demo \
UNION ALL SELECT 'officer_conflict_registry', count(*) FROM officer_conflict_registry WHERE is_demo \
UNION ALL SELECT 'outreach_events', count(*) FROM outreach_events WHERE is_demo \
UNION ALL SELECT 'help_forms', count(*) FROM help_forms WHERE is_demo \
UNION ALL SELECT 'complaints', count(*) FROM complaints WHERE is_demo \
UNION ALL SELECT 'complaint_allegations', count(*) FROM complaint_allegations WHERE is_demo \
UNION ALL SELECT 'ihadr_mediation_notes', count(*) FROM ihadr_mediation_notes WHERE is_demo \
UNION ALL SELECT 'recovery_ledger_entries', count(*) FROM recovery_ledger_entries WHERE is_demo \
UNION ALL SELECT 'cogs_requests', count(*) FROM cogs_requests WHERE is_demo;"

bootstrap-models: ## Download air-gapped AI weights (online) and sync them into the ai_models_cache volume
	@bash ./scripts/bootstrap_models.sh
	@test -f ./models/OFFLINE_MANIFEST.json || { echo "ERROR: ./models/OFFLINE_MANIFEST.json missing" >&2; exit 1; }
	@echo "==> Syncing ./models into the ai_models_cache volume (read-only at runtime)..."
	@$(COMPOSE) run --rm --no-deps -T --user root -v "$(CURDIR)/models:/seed:ro" ai-voice-python \
		sh -c "mkdir -p /models && cp -a /seed/. /models/ && chown -R 0:0 /models && chmod -R a+rX /models"
	@echo "==> Restarting ai-voice-python so /readyz loads the newly provisioned weights..."
	-@$(COMPOSE) restart ai-voice-python

FIXTURE_FLAGS ?= --self-test

generate-fixtures: ## Regenerate synthetic M-Pesa/PDF fixtures and self-test OCR (FIXTURE_FLAGS="--self-test --forensics-only" without weights)
	@python3 scripts/generate_synthetic_receipts.py $(FIXTURE_FLAGS)

demo-reset: ## Wipe transient demo mutations and restore the exact Q1 demo baseline
	@echo "==> Resetting ACCMIS database to a clean December 11 demo baseline..."
	@$(PG_EXEC) -c "DROP SCHEMA public CASCADE; CREATE SCHEMA public; GRANT ALL ON SCHEMA public TO postgres; GRANT ALL ON SCHEMA public TO public;"
	@$(MAKE) migrate
	@$(MAKE) seed
	@DEMO_MODE=true $(MAKE) seed-demo
	@$(COMPOSE) exec -T valkey valkey-cli -a $${VALKEY_PASSWORD:-dev_valkey_secret} FLUSHALL >/dev/null
	@echo "==> Demo state restored cleanly."

# 3. CONTRACT-FIRST CODE GENERATION (SQLC, PROTOBUF/GRPC, OPENAPI 3.1)

codegen: codegen-sqlc codegen-proto codegen-openapi ## Run all polyglot code generators

codegen-sqlc: ## Generate type-safe Go queries from db/queries/*.sql via sqlc
	@echo "==> Preparing sqlc-compatible schema snapshot (preserving PG 18 WITHOUT OVERLAPS in db/migrations)..."
	mkdir -p db/sqlc_schema
	sed 's/PRIMARY KEY (rule_code, valid_period WITHOUT OVERLAPS)/PRIMARY KEY (rule_code, valid_period)/g' db/migrations/001_init_schema.sql > db/sqlc_schema/001_schema.sql
	cp db/migrations/002_quarterly_views.sql db/sqlc_schema/002_views.sql
	cp db/migrations/006_e2e_wiring.sql db/sqlc_schema/006_e2e_wiring.sql
	cp db/migrations/007_slice1_hardening.sql db/sqlc_schema/007_slice1_hardening.sql
	cp db/migrations/008_slice2b.sql db/sqlc_schema/008_slice2b.sql
	cp db/migrations/009_slice2c.sql db/sqlc_schema/009_slice2c.sql
	cp db/migrations/010_slice3b_advocate_reply.sql db/sqlc_schema/010_slice3b_advocate_reply.sql
	cp db/migrations/008_slice2b.sql db/sqlc_schema/008_slice2b.sql
	@echo "==> Generating sqlc Go data access layer..."
	cd services/core-go && sqlc generate

codegen-proto: ## Generate Go & Rust gRPC stubs from contracts/proto/vault.proto
	@echo "==> Generating Go gRPC stubs from contracts/proto/vault.proto..."
	mkdir -p services/core-go/internal/vaultpb
	protoc --proto_path=contracts/proto \
		--go_out=services/core-go/internal/vaultpb --go_opt=paths=source_relative \
		--go-grpc_out=services/core-go/internal/vaultpb --go-grpc_opt=paths=source_relative \
		contracts/proto/vault.proto
	@echo "==> Rebuilding Rust tonic gRPC bindings..."
	cd services/crypto-vault-rust && cargo check

codegen-openapi: ## Generate TypeScript SDK types for Next.js 16 from contracts/openapi/accmis-v1.yaml
	@echo "==> Generating TypeScript client types from OpenAPI 3.1 spec..."
	cd web-portal && npx openapi-typescript ../contracts/openapi/accmis-v1.yaml -o src/types/generated/accmis-api.d.ts

check-contract: codegen-openapi ## Verify generated OpenAPI TypeScript types match committed output
	git diff --exit-code web-portal/src/types/generated/accmis-api.d.ts

# 4. STATIC ANALYSIS, SUPPLY-CHAIN & SECURITY LINTING

lint: lint-go lint-rust lint-python lint-web ## Run strict linters across all 4 language tracks

lint-go:
	@echo "==> Linting Go 1.26.11 control plane..."
	cd services/core-go && go vet ./... && golangci-lint run ./...

lint-rust:
	@echo "==> Linting Rust 1.100.0 vault (#![forbid(unsafe_code)] + Cargo cooldowns)..."
	cd services/crypto-vault-rust && cargo clippy --all-targets -- -D warnings

lint-python:
	@echo "==> Linting Python 3.12 sovereign AI worker..."
	cd services/ai-voice-python && ruff check .

lint-web:
	@echo "==> Linting Next.js 16.4.6 portal & checking TypeScript strictness..."
	cd web-portal && npm run lint && npx tsc --noEmit

# 5. ARCHITECTURE FUNCTIONS & TEMPORAL TIME-TRAVEL TESTS (CI GATES)

test-invariants: ## Execute all 14 mandatory CI Architecture Fitness Functions (R01-R45)
	@echo "==> Running 14 CI Architecture Fitness Functions..."
	cd tests && GOEXPERIMENT=runtimesecret,goroutineleakprofile go test -v -race -count=1 -run Test ./...

test-temporal: ## Execute Temporal time-travel workflow tests (14d s.53, IHADR, CoGS)
	@echo "==> Running Temporal deterministic workflow time-travel suite..."
	@out=$$(cd tests && go test -v -race -run TestTemporal ./...); status=$$?; printf '%s\n' "$$out"; \
	if [ "$$status" -ne 0 ]; then exit "$$status"; fi; \
	printf '%s\n' "$$out" | grep -Eq '^=== RUN[[:space:]]+TestTemporal' || { echo "ERROR: no TestTemporal tests ran" >&2; exit 1; }

verify-offline-ai: ## Assert HF_HUB_OFFLINE=1 & internal-only network isolation in ai-voice-python
	@echo "==> Verifying sovereign air-gapped AI worker isolation..."
	@$(COMPOSE) exec -T ai-voice-python env | grep -q "HF_HUB_OFFLINE=1"
	@cid=$$($(COMPOSE) ps -q ai-voice-python); \
	test -n "$$cid" || { echo "ERROR: ai-voice-python container is not running" >&2; exit 1; }; \
	for net in $$(docker inspect -f '{{range $$k, $$v := .NetworkSettings.Networks}}{{$$k}} {{end}}' "$$cid"); do \
		internal=$$(docker network inspect -f '{{.Internal}}' "$$net"); \
		test "$$internal" = "true" || { echo "ERROR: ai-voice-python attached to non-internal network $$net" >&2; exit 1; }; \
	done

verify-zero-db-coupling: ## Assert TCP 5432 is unreachable from edge & AI containers
	@echo "==> Verifying kernel TCP 5432 firewall isolation..."
	@$(COMPOSE) exec -T kong sh -c "command -v bash >/dev/null" || { echo "ERROR: kong container or bash unavailable" >&2; exit 1; }
	@res=$$($(COMPOSE) exec -T kong bash -c "if timeout 2 bash -c 'cat < /dev/null > /dev/tcp/postgres/5432' 2>/dev/null; then echo REACHABLE; else echo ISOLATED; fi"); \
	test "$$res" = "ISOLATED" || { echo "ERROR: kong reached postgres:5432 ($$res)" >&2; exit 1; }
	@$(COMPOSE) exec -T ai-voice-python sh -c "command -v python >/dev/null" || { echo "ERROR: ai-voice-python container or python unavailable" >&2; exit 1; }
	@pg_cid=$$($(COMPOSE) ps -q postgres) && test -n "$$pg_cid" || { echo "ERROR: could not discover running postgres container" >&2; exit 1; }; \
	pg_ip=$$(docker inspect -f '{{range .NetworkSettings.Networks}}{{println .IPAddress}}{{end}}' "$$pg_cid") || { echo "ERROR: could not discover postgres network IP" >&2; exit 1; }; \
	octet='(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])'; \
	[[ "$$pg_ip" =~ ^$$octet\.$$octet\.$$octet\.$$octet$$ ]] || { echo "ERROR: could not discover a single postgres IPv4 address" >&2; exit 1; }; \
	res=$$($(COMPOSE) exec -T ai-voice-python python -c "import socket, sys; s=socket.socket(); s.settimeout(2); print('REACHABLE' if s.connect_ex((sys.argv[1], 5432))==0 else 'ISOLATED')" "$$pg_ip") || { echo "ERROR: ai-voice-python connectivity probe failed" >&2; exit 1; }; \
	case "$$res" in \
		ISOLATED) ;; \
		REACHABLE) echo "ERROR: ai-voice-python reached postgres:5432 ($$pg_ip)" >&2; exit 1 ;; \
		*) echo "ERROR: unexpected ai-voice-python connectivity probe result ($$res)" >&2; exit 1 ;; \
	esac
	@echo "==> PASS: Zero direct DB coupling verified."

test-all: verify-zero-db-coupling verify-offline-ai test-temporal test-invariants ## Run full sovereign CI gate suite

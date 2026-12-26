# Makefile

# Docker context - use 'default' which has the most data and volumes
DOCKER_CONTEXT := default

# .env ファイルの名前
ENV_FILE := ./.env
# .env テンプレートファイルの名前
ENV_TEMPLATE := ./.env.template

# .env ファイルが存在する場合は読み込む。
# Do NOT `export` the whole file — that leaks every secret into every make
# recipe child process. Recipes that need a value pass it explicitly
# (e.g. HF_TOKEN=$(HF_TOKEN) on the prepare-tag-onnx line).
# Pure kisage/LKAL tooling goals skip Make-level .env inclusion so Make never
# parses raw dotenv syntax or exposes secret parse diagnostics.
KISAGE_PURE_GOALS := install-lkal install-kisage kisage-verify kisage-preflight install-tauto tauto-vectors install-tla tla-vectors
ifneq (,$(MAKECMDGOALS))
  ifeq (,$(filter-out $(KISAGE_PURE_GOALS),$(MAKECMDGOALS)))
    SKIP_DOTENV_INCLUDE := 1
  endif
endif
ifeq (,$(SKIP_DOTENV_INCLUDE))
ifneq (,$(wildcard $(ENV_FILE)))
    include $(ENV_FILE)
endif
endif

# デフォルトのデータベース設定
POSTGRES_USER ?= devuser
POSTGRES_PASSWORD ?= devpassword
POSTGRES_DB ?= devdb

# E2E パフォーマンステスト
perf-scan: $(ENV_FILE)
	@echo "Running E2E performance scan..."
	docker compose -p alt -f compose/base.yaml -f compose/perf.yaml run --rm alt-perf scan

perf-flow: $(ENV_FILE)
	@echo "Running user flow tests..."
	docker compose -p alt -f compose/base.yaml -f compose/perf.yaml run --rm alt-perf flow

perf-build: $(ENV_FILE)
	@echo "Building alt-perf image..."
	docker compose -p alt -f compose/base.yaml -f compose/perf.yaml build alt-perf

# Reclaim images, containers and build cache.
#
# This used to depend on a `down-volumes` target that does not exist (so it
# aborted before running anything) and then ran `docker system prune -f --all`.
# A blanket prune deletes the image of every container that happens to be
# stopped, so a sidecar between restarts has nothing left to start from, and
# the `--volumes` variants delete the data of any service that is down.
# Removal now goes through the protected cleanup script, which computes the
# in-use image set before deleting anything and never prunes volumes.
# For a stack teardown, run `docker compose -f compose/compose.yaml -p alt down`.
clean:
	@echo "Cleaning up unused images and build cache (protected sweep)..."
	@LOG_FILE=$(DOCKER_CLEANUP_LOG) ./scripts/docker-cleanup.sh

# .env ファイルを削除するターゲット
clean-env:
	@echo "Removing $(ENV_FILE)..."
	@rm -f $(ENV_FILE)

PORT_BASE_DIR := ./alt-backend/app/port
MOCKS_DIR := ./alt-backend/app/mocks

TAG_GENERATOR_DIR := ./tag-generator
TAG_ONNX_DIR := $(TAG_GENERATOR_DIR)/models/onnx
TAG_ONNX_VENV := $(TAG_GENERATOR_DIR)/.onnx-venv
TAG_ONNX_MODEL := $(TAG_ONNX_DIR)/model.onnx

# Unified lint / static-analysis gate (same entry point as CI)
TARGET ?= all

lint:
	@./scripts/lint/run.sh "$(TARGET)"

lint-list:
	@./scripts/lint/run.sh --list

# Buf Connect-RPC code generation
buf-generate:
	@echo "Generating Connect-RPC code from proto files..."
	@cd proto && buf generate
	@echo "Connect-RPC code generated successfully."

buf-lint:
	@echo "Running proto lint gate..."
	@./scripts/lint/run.sh proto

buf-breaking:
	@echo "Running proto lint gate..."
	@./scripts/lint/run.sh proto

generate-mocks:
	@echo "Generating GoMock mocks for all interfaces in $(PORT_BASE_DIR)..."
	@mkdir -p $(MOCKS_DIR)
	@find $(PORT_BASE_DIR) -name "*.go" | while read -r file; do \
		package_name=$$(basename $$(dirname $$file)); \
		interface_name=$$(grep -Eo "type [[:alpha:]]+ interface" $$file | awk '{print $$2}' | head -n 1); \
		rel_file="$${file#./alt-backend/app/}"; \
		if [ -n "$$interface_name" ]; then \
			echo "  - Generating mock for interface '$$interface_name' from '$$file'"; \
			go -C alt-backend/app tool -modfile=../../scripts/codegen/go.tool.mod mockgen \
				-source=$$rel_file \
				-destination=mocks/mock_$$package_name.go \
				-package=mocks \
				$$interface_name; \
		else \
			echo "  - No interface found in '$$file', skipping."; \
		fi; \
	done
	@echo "GoMock mocks generated successfully in $(MOCKS_DIR)/"

dev-ssl-setup:
	@echo "Generating development SSL certificates..."
	@chmod +x docker/postgres/generate-dev-certs.sh
	@./docker/postgres/generate-dev-certs.sh
	@echo "SSL certificates generated. You can now start the services with SSL."

dev-ssl-test:
	@echo "Testing SSL connection..."
	@docker compose exec db psql \
		-h localhost -U ${POSTGRES_USER:-devuser} -d ${POSTGRES_DB:-devdb} \
		-c "SELECT ssl_is_used(), version();"

dev-clean-ssl:
	@echo "Cleaning SSL certificates..."
	@rm -rf docker/postgres/ssl/
	@echo "SSL certificates removed."

# Migration management targets
migrate-hash:
	@echo "Regenerating atlas.sum checksum file..."
	@docker run --rm \
		-v $(PWD)/migrations-atlas/migrations:/migrations:rw \
		--user 0:0 \
		--entrypoint /scripts/hash.sh \
		alt-migrate
	@echo "atlas.sum regenerated successfully. You can now run 'make up' or 'docker compose up migrate'."

migrate-validate:
	@echo "Validating migration files (offline check)..."
	@docker compose run --rm --no-deps migrate syntax-check

migrate-status:
	@echo "Checking migration status..."
	@docker compose run --rm migrate status

backfill-feed-ids:
	@echo "Backfilling article feed_ids from matching feed links..."
	@echo "This is a data migration script (not a schema migration)."
	@docker compose run --rm tag-generator python3 /scripts/backfill_article_feed_ids.py

# Run after every restore of alt-db. Names the constraints that the restore left out.
alt-db-constraint-check:
	@./scripts/alt-db-constraint-check.sh

recap-migrate-hash:
	@echo "Regenerating recap-worker atlas.sum checksum file..."
	@docker compose --profile recap build recap-db-migrator
	@docker run --rm \
		-v $(PWD)/recap-migration-atlas/migrations:/migrations:rw \
		--user 0:0 \
		--entrypoint /scripts/hash.sh \
		alt-recap-db-migrator
	@echo "atlas.sum regenerated successfully. You can now run 'make recap-migrate'."

recap-migrate:
	@echo "Applying recap-worker database migrations..."
	@docker compose --profile recap run --rm recap-db-migrator

recap-migrate-status:
	@echo "Checking recap-worker database migration status..."
	@docker compose --profile recap run --rm recap-db-migrator status

# acolyte-db is gated behind `acolyte-orchestrator: service_completed_successfully`,
# so a per-service roll never starts the migrator (PM-2026-037). These targets are
# the by-name invocation that closes that hole; run acolyte-migrate whenever
# acolyte-migration-atlas/migrations/ gains a file.
acolyte-migrate-hash:
	@echo "Regenerating acolyte-db atlas.sum checksum file..."
	@docker compose -f compose/compose.yaml -p alt build acolyte-db-migrator
	@docker run --rm \
		-v $(PWD)/acolyte-migration-atlas/migrations:/migrations:rw \
		--user 0:0 \
		--entrypoint /scripts/hash.sh \
		alt-acolyte-db-migrator
	@echo "atlas.sum regenerated successfully. You can now run 'make acolyte-migrate'."

acolyte-migrate:
	@echo "Applying acolyte-db database migrations..."
	@docker compose -f compose/compose.yaml -p alt run --rm -T acolyte-db-migrator apply

acolyte-migrate-status:
	@echo "Checking acolyte-db migration status..."
	@docker compose -f compose/compose.yaml -p alt run --rm -T acolyte-db-migrator status

acolyte-migrate-validate:
	@echo "Validating acolyte-db migration files (offline check)..."
	@docker compose -f compose/compose.yaml -p alt run --rm -T --no-deps acolyte-db-migrator syntax-check

# Docker disk space management targets
#
# Every destructive target here delegates to scripts/docker-cleanup.sh. That
# script protects the images of all existing containers plus the ones the
# compose project declares, aborts rather than sweeping with an empty protected
# set, and never prunes volumes. Do not add a raw `docker image prune -a`,
# `docker system prune --all` or `docker volume prune` back to this file.
#
# The script logs to /var/log by default, which only the systemd unit (running
# as root) can write, so make runs are pointed at a writable path.
DOCKER_CLEANUP_LOG ?= /tmp/alt-docker-cleanup.log
# Keep-age used by the "aggressive" target. Never zero: an unbounded sweep buys
# a few hundred MB and risks the image of whatever restarted last.
DOCKER_CLEANUP_AGGRESSIVE_AGE_HOURS ?= 6

docker-cleanup:
	@echo "Running Docker disk space cleanup..."
	@LOG_FILE=$(DOCKER_CLEANUP_LOG) ./scripts/docker-cleanup.sh

docker-cleanup-install:
	@echo "Installing Docker cleanup systemd timer..."
	@sudo cp scripts/docker-cleanup.service /etc/systemd/system/
	@sudo cp scripts/docker-cleanup.timer /etc/systemd/system/
	@sudo systemctl daemon-reload
	@sudo systemctl enable docker-cleanup.timer
	@sudo systemctl start docker-cleanup.timer
	@echo "Docker cleanup timer installed and started."
	@echo "To check status: sudo systemctl status docker-cleanup.timer"
	@echo "To view logs: sudo journalctl -u docker-cleanup.service"

docker-cleanup-uninstall:
	@echo "Uninstalling Docker cleanup systemd timer..."
	@sudo systemctl stop docker-cleanup.timer || true
	@sudo systemctl disable docker-cleanup.timer || true
	@sudo rm -f /etc/systemd/system/docker-cleanup.service
	@sudo rm -f /etc/systemd/system/docker-cleanup.timer
	@sudo systemctl daemon-reload
	@echo "Docker cleanup timer uninstalled."

docker-cleanup-status:
	@echo "Docker cleanup timer status:"
	@sudo systemctl status docker-cleanup.timer --no-pager || true
	@echo ""
	@echo "Last cleanup run:"
	@sudo journalctl -u docker-cleanup.service -n 20 --no-pager || true

docker-disk-usage:
	@echo "Current Docker disk usage:"
	@docker system df
	@echo ""
	@echo "Detailed breakdown:"
	@docker system df -v

# Memory-focused cleanup targets.
#
# These used to be hand-rolled prune sequences: `docker image prune -a` removed
# the image of every container that was stopped at that moment, and
# `docker volume prune` removed the data of every service that was down.
# Both now run the protected sweep instead; the difference between them is the
# keep-age, not how much protection is dropped.
docker-cleanup-memory:
	@echo "=== Docker Memory Cleanup ==="
	@echo "Removing unused containers, images, build cache and networks."
	@echo ""
	@LOG_FILE=$(DOCKER_CLEANUP_LOG) ./scripts/docker-cleanup.sh
	@echo ""
	@echo "=== Cleanup Complete ==="
	@echo "Current Docker resource usage:"
	@docker system df

docker-cleanup-memory-aggressive:
	@echo "=== Aggressive Docker Memory Cleanup ==="
	@echo "This reaches back to $(DOCKER_CLEANUP_AGGRESSIVE_AGE_HOURS)h instead of the default 24h."
	@echo "Images in use, compose-owned containers and volumes are still protected."
	@echo ""
	@read -p "Are you sure? (yes/no): " confirm && [ "$$confirm" = "yes" ] || exit 1
	@echo ""
	@LOG_FILE=$(DOCKER_CLEANUP_LOG) \
		DOCKER_CLEANUP_KEEP_AGE_HOURS=$(DOCKER_CLEANUP_AGGRESSIVE_AGE_HOURS) \
		./scripts/docker-cleanup.sh
	@echo ""
	@echo "=== Aggressive Cleanup Complete ==="
	@echo "Current Docker resource usage:"
	@docker system df

docker-remove-old-volumes:
	@echo "=== Removing Old Volumes ==="
	@echo "Removes the two named legacy volumes below. Everything else is only listed."
	@echo ""
	@echo "Checking for old db_data volume (PostgreSQL 16, no longer used)..."
	@if docker volume inspect alt_db_data >/dev/null 2>&1; then \
		echo "Found old db_data volume. Removing..."; \
		docker volume rm alt_db_data 2>/dev/null || echo "Could not remove alt_db_data (may be in use)"; \
	else \
		echo "No old db_data volume found."; \
	fi
	@if docker volume inspect alt-db_data >/dev/null 2>&1; then \
		echo "Found old db_data volume (alt-db_data). Removing..."; \
		docker volume rm alt-db_data 2>/dev/null || echo "Could not remove alt-db_data (may be in use)"; \
	fi
	@echo ""
	@echo "Unattached volumes (review, then remove by name):"
	@echo "A blanket 'docker volume prune' is not run here - a volume becomes"
	@echo "unattached the moment its container is stopped or recreated, so the"
	@echo "sweep would delete the data of every service that is merely down."
	@docker volume ls --filter dangling=true
	@echo "=== Volume Cleanup Complete ==="

docker-memory-stats:
	@echo "=== Docker Memory Usage Statistics ==="
	@echo ""
	@echo "Container memory usage:"
	@docker stats --no-stream --format "table {{.Container}}\t{{.Name}}\t{{.MemUsage}}\t{{.MemPerc}}" 2>/dev/null || echo "No running containers"
	@echo ""
	@echo "Docker system disk usage:"
	@docker system df
	@echo ""
	@echo "Top memory-consuming containers:"
	@docker stats --no-stream --format "table {{.Name}}\t{{.MemUsage}}\t{{.MemPerc}}" --sort mem 2>/dev/null | head -10 || echo "No running containers"

prepare-tag-onnx: $(TAG_ONNX_MODEL)
	@echo "tag-generator ONNX model is available at $(TAG_ONNX_MODEL)"

$(TAG_ONNX_MODEL):
	@echo "Preparing SentenceTransformer ONNX model for tag-generator..."
	@mkdir -p $(TAG_ONNX_DIR)
	@if [ ! -d $(TAG_ONNX_VENV) ]; then \
		echo "Creating dedicated virtual environment at $(TAG_ONNX_VENV)..."; \
		python3 -m venv $(TAG_ONNX_VENV); \
	fi
	@echo "Installing conversion dependencies (optimum[onnxruntime])..."
	@$(TAG_ONNX_VENV)/bin/pip install --upgrade pip >/dev/null
	@$(TAG_ONNX_VENV)/bin/pip install --quiet "optimum[onnxruntime]>=1.21.0"
	@echo "Converting SentenceTransformer to ONNX..."
	@ONNX_OUTPUT_DIR=$(TAG_ONNX_DIR) HF_TOKEN=$(HF_TOKEN) $(TAG_ONNX_VENV)/bin/python $(TAG_GENERATOR_DIR)/scripts/convert_to_onnx.py
	@echo "✅ ONNX model stored at $(TAG_ONNX_MODEL)"

clean-tag-onnx:
	@echo "Removing generated ONNX artifacts and virtual environment..."
	@rm -rf $(TAG_ONNX_DIR) $(TAG_ONNX_VENV)
	@echo "tag-generator ONNX assets cleaned."

# Observability stack.
#
# The service list is read from compose/observability.yaml rather than spelled
# out here. The previous hardcoded list still named nginx-exporter, which the
# plecto-proxy migration removed, so every one of these targets aborted with
# "no such service" — the only Make path to bring Prometheus up had been dead
# since that migration.
OBSERVABILITY_SERVICES := $(shell grep -oE '^  (prometheus|alertmanager|grafana):' compose/observability.yaml | tr -d ' :')

up-observability:
	@echo "Starting observability stack ($(OBSERVABILITY_SERVICES))..."
	docker compose -p alt -f compose/compose.yaml up -d $(OBSERVABILITY_SERVICES)
	@echo "Prometheus available at http://localhost:9090"
	@echo "Grafana available at http://localhost:3001"

down-observability:
	@echo "Stopping observability stack ($(OBSERVABILITY_SERVICES))..."
	docker compose -p alt -f compose/compose.yaml stop $(OBSERVABILITY_SERVICES)
	docker compose -p alt -f compose/compose.yaml rm -f $(OBSERVABILITY_SERVICES)

logs-observability:
	docker compose -p alt -f compose/compose.yaml logs -f $(OBSERVABILITY_SERVICES)

# Observability configuration lifecycle.
# See docs/runbooks/observability-config-reload.md.

# Static validation — promtool / amtool / structural audit. No running stack
# needed; this is what CI runs.
observability-validate:
	@./scripts/observability-validate.sh

# Report the difference between the config on disk and the config the running
# Prometheus has actually loaded. Exits non-zero when they disagree.
observability-drift-check:
	@./scripts/observability-reload.sh --check

# Validate, then reload Prometheus (and Alertmanager, when deployed), then
# verify the running config converged on the tree.
observability-reload:
	@./scripts/observability-reload.sh

# Install the reconcile timer so a config change stops depending on someone
# remembering to reload. The unit files are templates; the repo path and the
# invoking user are substituted here so no host path is committed.
observability-reload-install:
	@echo "Installing observability reload timer (repo: $(CURDIR), user: $(shell id -un))..."
	@sed -e 's|@ALT_REPO_ROOT@|$(CURDIR)|g' -e 's|@ALT_RUN_USER@|$(shell id -un)|g' \
		scripts/observability-reload.service \
		| sudo tee /etc/systemd/system/observability-reload.service >/dev/null
	@sudo cp scripts/observability-reload.timer /etc/systemd/system/
	@sudo systemctl daemon-reload
	@sudo systemctl enable --now observability-reload.timer
	@echo "Installed. Status: sudo systemctl list-timers observability-reload.timer"
	@echo "Logs:           sudo journalctl -u observability-reload.service"

observability-reload-uninstall:
	@echo "Uninstalling observability reload timer..."
	@sudo systemctl disable --now observability-reload.timer || true
	@sudo rm -f /etc/systemd/system/observability-reload.timer
	@sudo rm -f /etc/systemd/system/observability-reload.service
	@sudo systemctl daemon-reload
	@echo "Uninstalled."

observability-reload-status:
	@sudo systemctl list-timers observability-reload.timer --no-pager || true
	@echo ""
	@sudo journalctl -u observability-reload.service -n 30 --no-pager || true

# Rust build artifact cleanup
rust-clean:
	@echo "Cleaning Rust target/ directories across all services..."
	@echo "  plecto..."
	@cd plecto && cargo clean 2>/dev/null && echo "    cleaned." || echo "    skipped (no target/)."
	@echo "  rask-log-aggregator..."
	@cd rask-log-aggregator/app && cargo clean 2>/dev/null && echo "    cleaned." || echo "    skipped (no target/)."
	@echo "  rask-log-forwarder..."
	@cd rask-log-forwarder/app && cargo clean 2>/dev/null && echo "    cleaned." || echo "    skipped (no target/)."
	@echo "  recap-worker..."
	@cd recap-worker/recap-worker && cargo clean 2>/dev/null && echo "    cleaned." || echo "    skipped (no target/)."
	@echo "Rust cleanup complete."

# Augur offline eval — replays the golden cases through a RUNNING
# rag-orchestrator over Connect-RPC, so bring the stack up first. The eval
# client speaks plaintext, so the Connect listener must have been started with
# RAG_ORCHESTRATOR_PEER_IDENTITY_MODE=disabled.
# EVAL_AUGUR_ADDR must match the chosen profile's augur_addr in
# rag-orchestrator/eval/testdata/profiles.json.
EVAL_PROFILE ?= baseline
EVAL_AUGUR_ADDR ?= http://localhost:9011
EVAL_ARGS ?=

eval-rag:
	@curl -fs --max-time 5 -o /dev/null $(EVAL_AUGUR_ADDR)/connect/health 2>/dev/null || \
	  { echo "FAIL: no plaintext rag-orchestrator Connect listener at $(EVAL_AUGUR_ADDR)."; \
	    echo "  Start it with: docker compose -f compose/compose.yaml -p alt up -d rag-orchestrator"; \
	    echo "  and RAG_ORCHESTRATOR_PEER_IDENTITY_MODE=disabled so the eval client can reach it."; \
	    exit 1; }
	@echo "Running Augur eval (profile=$(EVAL_PROFILE), addr=$(EVAL_AUGUR_ADDR))..."
	@cd rag-orchestrator && go run ./cmd/eval -profile $(EVAL_PROFILE) -addr $(EVAL_AUGUR_ADDR) $(EVAL_ARGS)

# Fail if any compose interpolation variable is unset — an unset ${VAR}
# renders as an empty string and only warns. Same gate scripts/deploy.sh runs
# first; run it by hand after editing .env or compose/.
check-compose-variables:
	@./scripts/check-compose-variables.sh

# c2quay — Pact-gated deployer used by scripts/deploy.sh.
# Downloads, checksums, and installs the release tarball to INSTALL_DIR
# (default /usr/local/bin, sudo required for that path).
C2QUAY_VERSION ?= v0.4.9
C2QUAY_OS ?= linux
C2QUAY_ARCH ?= amd64
C2QUAY_INSTALL_DIR ?= /usr/local/bin

install-c2quay:
	@echo "Installing c2quay $(C2QUAY_VERSION) ($(C2QUAY_OS)/$(C2QUAY_ARCH)) to $(C2QUAY_INSTALL_DIR)..."
	@tmp="$$(mktemp -d)"; \
	  tarball="c2quay_$(C2QUAY_OS)_$(C2QUAY_ARCH).tar.gz"; \
	  base="https://github.com/Kaikei-e/c2quay/releases/download/$(C2QUAY_VERSION)"; \
	  curl -fsSL -o "$$tmp/$$tarball"    "$$base/$$tarball"; \
	  curl -fsSL -o "$$tmp/checksums.txt" "$$base/checksums.txt"; \
	  ( cd "$$tmp" && grep " $$tarball$$" checksums.txt | sha256sum -c - ); \
	  tar -xzf "$$tmp/$$tarball" -C "$$tmp" c2quay; \
	  install -m 0755 "$$tmp/c2quay" "$(C2QUAY_INSTALL_DIR)/c2quay"; \
	  rm -rf "$$tmp"
	@c2quay version

# lkal — official LKAL v0.1 CLI parser/normalizer (`lkal json -plain`).
# Upstream has no tagged GitHub release binary yet; pinned to verified source commit.
LKAL_REPO ?= https://github.com/Kaikei-e/LKAL.git
LKAL_COMMIT ?= 21824528403a46738b8c26b9707179cdab1d3340
LKAL_INSTALL_DIR ?= $(HOME)/.local/bin
LKAL_SRC_DIR ?=

install-lkal:
	@echo "Installing lkal ($(LKAL_COMMIT)) to $(LKAL_INSTALL_DIR)..."
	@set -eu; \
	tmp="$$(mktemp -d)"; \
	trap 'rm -rf "$$tmp"' EXIT; \
	if [ -n "$(LKAL_SRC_DIR)" ]; then \
	  cp -R "$(LKAL_SRC_DIR)" "$$tmp/LKAL"; \
	  git -C "$$tmp/LKAL" checkout --quiet "$(LKAL_COMMIT)"; \
	  test "$$(git -C "$$tmp/LKAL" rev-parse HEAD)" = "$(LKAL_COMMIT)"; \
	  GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off CGO_ENABLED=0 \
	    go -C "$$tmp/LKAL" build -trimpath -buildvcs=false -o "$$tmp/lkal" ./cmd/lkal; \
	else \
	  git clone --quiet "$(LKAL_REPO)" "$$tmp/LKAL"; \
	  git -C "$$tmp/LKAL" checkout --quiet "$(LKAL_COMMIT)"; \
	  test "$$(git -C "$$tmp/LKAL" rev-parse HEAD)" = "$(LKAL_COMMIT)"; \
	  CGO_ENABLED=0 go -C "$$tmp/LKAL" build -trimpath -buildvcs=false -o "$$tmp/lkal" ./cmd/lkal; \
	fi; \
	printf '@lkal "0.1"\n' | "$$tmp/lkal" json - >/dev/null; \
	install -d -m 0755 "$(LKAL_INSTALL_DIR)"; \
	install -m 0755 "$$tmp/lkal" "$(LKAL_INSTALL_DIR)/lkal"

# kisage — deterministic leaf-path LKAL reconciler & MCP server.
# Pinned to v0.1.2 (annotated tag commit 82b0731f022a5028a2d43dd0a24703608b962c55).
# Builds reproducibly from pinned official source with local LKAL module replace.
KISAGE_VERSION ?= v0.1.2
KISAGE_REPO ?= https://github.com/Kaikei-e/kisage.git
KISAGE_COMMIT ?= 82b0731f022a5028a2d43dd0a24703608b962c55
KISAGE_INSTALL_DIR ?= $(HOME)/.local/bin
KISAGE_SRC_DIR ?=

install-kisage:
	@echo "Installing kisage $(KISAGE_VERSION) ($(KISAGE_COMMIT)) to $(KISAGE_INSTALL_DIR)..."
	@set -eu; \
	tmp="$$(mktemp -d)"; \
	trap 'rm -rf "$$tmp"' EXIT; \
	if [ -n "$(KISAGE_SRC_DIR)" ]; then \
	  test -n "$(LKAL_SRC_DIR)"; \
	  cp -R "$(LKAL_SRC_DIR)" "$$tmp/LKAL"; \
	  git -C "$$tmp/LKAL" checkout --quiet "$(LKAL_COMMIT)"; \
	  test "$$(git -C "$$tmp/LKAL" rev-parse HEAD)" = "$(LKAL_COMMIT)"; \
	  cp -R "$(KISAGE_SRC_DIR)" "$$tmp/kisage-src"; \
	  git -C "$$tmp/kisage-src" checkout --quiet "$(KISAGE_COMMIT)"; \
	  test "$$(git -C "$$tmp/kisage-src" rev-parse HEAD)" = "$(KISAGE_COMMIT)"; \
	  go -C "$$tmp/kisage-src" mod edit -replace "github.com/Kaikei-e/LKAL=$$tmp/LKAL"; \
	  GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off CGO_ENABLED=0 \
	    go -C "$$tmp/kisage-src" build -trimpath -buildvcs=false \
	    -ldflags="-s -w -X main.version=$(patsubst v%,%,$(KISAGE_VERSION))" \
	    -o "$$tmp/kisage" ./cmd/kisage; \
	else \
	  git clone --quiet "$(LKAL_REPO)" "$$tmp/LKAL"; \
	  git -C "$$tmp/LKAL" checkout --quiet "$(LKAL_COMMIT)"; \
	  test "$$(git -C "$$tmp/LKAL" rev-parse HEAD)" = "$(LKAL_COMMIT)"; \
	  git clone --quiet "$(KISAGE_REPO)" "$$tmp/kisage-src"; \
	  git -C "$$tmp/kisage-src" checkout --quiet "$(KISAGE_COMMIT)"; \
	  test "$$(git -C "$$tmp/kisage-src" rev-parse HEAD)" = "$(KISAGE_COMMIT)"; \
	  go -C "$$tmp/kisage-src" mod edit -replace "github.com/Kaikei-e/LKAL=$$tmp/LKAL"; \
	  CGO_ENABLED=0 go -C "$$tmp/kisage-src" build -trimpath -buildvcs=false \
	    -ldflags="-s -w -X main.version=$(patsubst v%,%,$(KISAGE_VERSION))" \
	    -o "$$tmp/kisage" ./cmd/kisage; \
	fi; \
	test "$$("$$tmp/kisage" --version)" = "kisage version $(patsubst v%,%,$(KISAGE_VERSION))"; \
	install -d -m 0755 "$(KISAGE_INSTALL_DIR)"; \
	install -m 0755 "$$tmp/kisage" "$(KISAGE_INSTALL_DIR)/kisage"; \
	"$(KISAGE_INSTALL_DIR)/kisage" --version

kisage-verify:
	@python3 scripts/kisage-env.py verify

kisage-preflight:
	@python3 scripts/kisage-env.py preflight --env-file "$(ENV_FILE)"

# tauto — offline formal specification & proof-checking toolchain (ADR-001029).
# Builds from pinned commit using isolated Rust toolchain without changing rustup default.
TAUTO_VERSION ?= 0.1.0
TAUTO_REPO ?= https://github.com/Hihaheho/tauto.git
TAUTO_COMMIT ?= a6bb593f85e6dcc5ef53ba7a28c43d1f65f410a6
TAUTO_RUST_TOOLCHAIN ?= 1.100.0
TAUTO_INSTALL_DIR ?= $(HOME)/.local/bin
TAUTO_SRC_DIR ?=

install-tauto:
	@echo "Installing tauto $(TAUTO_VERSION) ($(TAUTO_COMMIT)) to $(TAUTO_INSTALL_DIR)..."
	@set -eu; \
	tmp="$$(mktemp -d)"; \
	trap 'rm -rf "$$tmp"' EXIT; \
	if ! rustup toolchain list | grep -Eq '^$(TAUTO_RUST_TOOLCHAIN)(-|[[:space:]]|$$)'; then \
	  rustup toolchain install "$(TAUTO_RUST_TOOLCHAIN)" --profile minimal; \
	fi; \
	if [ -n "$(TAUTO_SRC_DIR)" ]; then \
	  git clone --quiet --local --no-hardlinks "$(TAUTO_SRC_DIR)" "$$tmp/tauto"; \
	  git -C "$$tmp/tauto" checkout --quiet "$(TAUTO_COMMIT)"; \
	  test "$$(git -C "$$tmp/tauto" rev-parse HEAD)" = "$(TAUTO_COMMIT)"; \
	  RUSTUP_TOOLCHAIN="$(TAUTO_RUST_TOOLCHAIN)" cargo build \
	    --manifest-path "$$tmp/tauto/Cargo.toml" \
	    --locked --offline --release -p tauto-cli --bin tauto; \
	else \
	  git clone --quiet "$(TAUTO_REPO)" "$$tmp/tauto"; \
	  git -C "$$tmp/tauto" checkout --quiet "$(TAUTO_COMMIT)"; \
	  test "$$(git -C "$$tmp/tauto" rev-parse HEAD)" = "$(TAUTO_COMMIT)"; \
	  RUSTUP_TOOLCHAIN="$(TAUTO_RUST_TOOLCHAIN)" cargo build \
	    --manifest-path "$$tmp/tauto/Cargo.toml" \
	    --locked --release -p tauto-cli --bin tauto; \
	fi; \
	built="$$tmp/tauto/target/release/tauto"; \
	test "$$("$$built" --version)" = "tauto $(TAUTO_VERSION)"; \
	install -d -m 0755 "$(TAUTO_INSTALL_DIR)"; \
	install -m 0755 "$$built" "$(TAUTO_INSTALL_DIR)/.tauto.tmp.$$$$"; \
	mv -f "$(TAUTO_INSTALL_DIR)/.tauto.tmp.$$$$" "$(TAUTO_INSTALL_DIR)/tauto"; \
	"$(TAUTO_INSTALL_DIR)/tauto" --version

tauto-vectors:
	@set -eu; \
	tauto_bin="$${TAUTO_BIN:-}"; \
	if [ -z "$$tauto_bin" ]; then \
	  if [ -x "$(TAUTO_INSTALL_DIR)/tauto" ]; then \
	    tauto_bin="$(TAUTO_INSTALL_DIR)/tauto"; \
	  else \
	    tauto_bin="$$(command -v tauto)"; \
	  fi; \
	fi; \
	test "$$("$$tauto_bin" --version)" = "tauto $(TAUTO_VERSION)"; \
	found=0; \
	for emit in specs/tauto/*/vectors/emit.taut; do \
	  [ -f "$$emit" ] || continue; \
	  found=1; \
	  tote="$$(basename "$$(dirname "$$(dirname "$$emit")")")"; \
	  header="# Code generated by tauto $(TAUTO_VERSION) from specs/tauto/$$tote; DO NOT EDIT."; \
	  matched=0; \
	  for vec in $$(find . -type f -path '*/testdata/*_vectors.txt' -not -path './.git/*' -not -path './node_modules/*' -not -path './.venv/*' -not -path './stopped-using-k8s/*' -not -path './target/*' -not -path './.tauto/*' -not -path './vendor/*' -not -path './_reports/*' | sort); do \
	    first="$$(head -n 1 "$$vec" | tr -d '\r')"; \
	    case "$$first" in \
	      "# Code generated by tauto "*" from specs/tauto/$$tote; DO NOT EDIT.") \
	        matched=1; \
	        tmp="$$(mktemp "$$vec.tmp.XXXXXX")"; \
	        if { printf '%s\n' "$$header"; "$$tauto_bin" --offline run "$$emit"; } > "$$tmp"; then \
	          mv -f "$$tmp" "$$vec"; \
	        else \
	          rm -f "$$tmp"; \
	          exit 1; \
	        fi; \
	        echo "Regenerated $$vec from $$emit"; \
	        ;; \
	    esac; \
	  done; \
	  if [ "$$matched" -eq 0 ]; then \
	    echo "ERROR: no committed */testdata/*_vectors.txt found for specs/tauto/$$tote" >&2; \
	    exit 1; \
	  fi; \
	done; \
	if [ "$$found" -eq 0 ]; then \
	  echo "ERROR: no specs/tauto/*/vectors/emit.taut found" >&2; \
	  exit 1; \
	fi

# TLC — model checker for event order and liveness, next to tauto (ADR-001103).
TLC_VERSION ?= 1.7.4
TLC_SHA256 ?= 936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88
TLC_URL ?= https://github.com/tlaplus/tlaplus/releases/download/v$(TLC_VERSION)/tla2tools.jar
TLC_INSTALL_DIR ?= $(HOME)/.local/lib

install-tla:
	@set -eu; \
	tmp="$$(mktemp -d)"; \
	trap 'rm -rf "$$tmp"' EXIT; \
	curl -fsSL --retry 3 -o "$$tmp/tla2tools.jar" "$(TLC_URL)"; \
	echo "$(TLC_SHA256)  $$tmp/tla2tools.jar" | sha256sum -c -; \
	install -D -m 0644 "$$tmp/tla2tools.jar" "$(TLC_INSTALL_DIR)/tla2tools-$(TLC_VERSION).jar"

tla-vectors:
	@./scripts/lint/tla.sh --write-vectors

.PHONY: clean clean-env generate-mocks dev-ssl-setup dev-ssl-test dev-clean-ssl migrate-hash migrate-validate migrate-status alt-db-constraint-check recap-migrate-hash recap-migrate recap-migrate-status acolyte-migrate-hash acolyte-migrate acolyte-migrate-status acolyte-migrate-validate docker-cleanup docker-cleanup-install docker-cleanup-uninstall docker-cleanup-status docker-disk-usage docker-cleanup-memory docker-cleanup-memory-aggressive docker-remove-old-volumes docker-memory-stats prepare-tag-onnx clean-tag-onnx lint lint-list buf-generate buf-lint buf-breaking up-observability down-observability logs-observability observability-validate observability-drift-check observability-reload observability-reload-install observability-reload-uninstall observability-reload-status rust-clean eval-rag check-compose-variables install-c2quay install-lkal install-kisage kisage-verify kisage-preflight install-tauto tauto-vectors install-tla tla-vectors

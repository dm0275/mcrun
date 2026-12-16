.DEFAULT_GOAL := help

COMPOSE ?= docker compose
MCRUN_IMAGE ?= dm0275/mcrun
TAG ?=

DEPLOY_FILES := -f compose.yaml -f compose.deploy.yaml
SOURCE_FILES :=
ifneq ($(strip $(MCRUN_PROXY_NETWORK)),)
DEPLOY_FILES += -f compose.proxy.yaml
SOURCE_FILES := -f compose.yaml -f compose.proxy.yaml
endif

.PHONY: help build docker-push deploy up restart rebuild stop down logs status

help: ## List available targets
	@printf 'Available targets\n\n'
	@awk -F ':.*## ' '/^[a-zA-Z_-]+:.*## / { printf "  %-10s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

build: ## Build the dashboard image
	$(COMPOSE) build mcrun

docker-push: ## Build and push the dashboard image for amd64 and arm64 (requires TAG)
	@test -n "$(TAG)" || { printf '%s\n' 'Usage: make docker-push TAG=<version>'; exit 1; }
	./gradlew writeVersion
	@set -e; version=$$(cat build/version.txt); \
	test "v$$version" = "$(TAG)" || { echo "TAG must match the Gradle version (vX.Y.Z)" >&2; exit 1; }; \
	docker buildx build --platform linux/amd64,linux/arm64 --build-arg "VERSION=$$version" \
		--tag "$(MCRUN_IMAGE):$(TAG)" --push .

define sync-announcer
	@if $(COMPOSE) $(1) exec -T mcrun mcrun advertise-lan --check-support >/dev/null 2>&1; then \
		$(COMPOSE) $(1) up -d --no-deps --pull never _lan-announcer; \
	else \
		$(COMPOSE) $(1) --profile '*' rm --stop --force _lan-announcer; \
	fi
endef

deploy: export MCRUN_DEPLOY_IMAGE = $(MCRUN_IMAGE):$(strip $(TAG))
deploy: ## Deploy with TAG and MCRUN_BIND_IP, optionally MCRUN_PROXY_NETWORK
	$(if $(strip $(TAG)),,$(error Usage: make deploy TAG=<version>))
	$(COMPOSE) $(DEPLOY_FILES) up -d --pull always mcrun
	$(call sync-announcer,$(DEPLOY_FILES))

up: ## Start the dashboard in the background
	$(COMPOSE) $(SOURCE_FILES) up -d mcrun
	$(call sync-announcer,$(SOURCE_FILES))

restart: ## Restart the dashboard with its current image and settings
	$(COMPOSE) restart mcrun

rebuild: ## Build the image and recreate the dashboard
	$(COMPOSE) $(SOURCE_FILES) up -d --build --force-recreate mcrun
	$(call sync-announcer,$(SOURCE_FILES))

stop: ## Stop the dashboard and announcer
	$(COMPOSE) --profile '*' stop mcrun _lan-announcer

down: ## Stop and remove the dashboard and announcer
	$(COMPOSE) --profile '*' rm --stop --force mcrun _lan-announcer

logs: ## Follow the dashboard and announcer logs
	$(COMPOSE) --profile '*' logs --follow mcrun _lan-announcer

status: ## Show dashboard and announcer status
	$(COMPOSE) --profile '*' ps --all mcrun _lan-announcer

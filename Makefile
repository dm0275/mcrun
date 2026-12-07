.DEFAULT_GOAL := help

COMPOSE ?= docker compose
MCRUN_IMAGE ?= dm0275/mcrun
TAG ?=

.PHONY: help build docker-push deploy up restart rebuild stop down logs status

help: ## List available targets
	@printf 'Available targets\n\n'
	@awk -F ':.*## ' '/^[a-zA-Z_-]+:.*## / { printf "  %-10s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

build: ## Build the dashboard image
	$(COMPOSE) build mcrun

docker-push: ## Build and push the dashboard image for amd64 and arm64 (requires TAG)
	@test -n "$(TAG)" || { printf '%s\n' 'Usage: make docker-push TAG=<version>'; exit 1; }
	docker buildx build --platform linux/amd64,linux/arm64 --tag "$(MCRUN_IMAGE):$(TAG)" --push .

deploy: export MCRUN_DEPLOY_IMAGE = $(MCRUN_IMAGE):$(strip $(TAG))
deploy: ## Pull and start a published dashboard image (requires TAG and MCRUN_BIND_IP)
	$(if $(strip $(TAG)),,$(error Usage: make deploy TAG=<version>))
	$(COMPOSE) -f compose.yaml -f compose.deploy.yaml up -d --pull always mcrun

up: ## Start the dashboard in the background
	$(COMPOSE) up -d mcrun

restart: ## Restart the dashboard with its current image and settings
	$(COMPOSE) restart mcrun

rebuild: ## Build the image and recreate the dashboard
	$(COMPOSE) up -d --build --force-recreate mcrun

stop: ## Stop the dashboard container
	$(COMPOSE) stop mcrun

down: ## Stop and remove the dashboard container
	$(COMPOSE) rm --stop --force mcrun

logs: ## Follow the dashboard logs
	$(COMPOSE) logs --follow mcrun

status: ## Show the dashboard container status
	$(COMPOSE) ps --all mcrun

.DEFAULT_GOAL := help

COMPOSE ?= docker compose

.PHONY: help build up restart rebuild stop down logs status

help: ## List available targets
	@printf 'Available targets\n\n'
	@awk -F ':.*## ' '/^[a-zA-Z_-]+:.*## / { printf "  %-10s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

build: ## Build the dashboard image
	$(COMPOSE) build mcrun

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

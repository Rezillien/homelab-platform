# GPS tracker, locally. COMPOSE="podman compose" works too.
COMPOSE ?= docker compose

.PHONY: start build stop logs

start: .env ## Pull the released images and start (loopback only)
	$(COMPOSE) up -d

build: .env ## Build the images from source and start
	$(COMPOSE) up -d --build

stop: ## Stop and remove the containers (the data volume stays)
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f

# Local credentials, random per checkout, never committed.
.env:
	@umask 077; { \
	  echo "ADMIN_PASSWORD=$$(od -An -N18 -tx1 /dev/urandom | tr -d ' \n')"; \
	  echo "SESSION_SECRET=$$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"; \
	} > .env
	@echo "wrote .env with a random ADMIN_PASSWORD (log in to /admin with it)"

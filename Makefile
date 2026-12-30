# Commands for building and checking yamusi. Run "make help" for a list.

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
IMAGE   ?= ghcr.io/ethanpil/yamusi

export CGO_ENABLED ?= 0
GOFLAGS_RELEASE := -trimpath -ldflags "-s -w -X main.version=$(VERSION)"

# The race detector needs a C compiler. Without one, tests run without it.
RACE := $(shell command -v gcc >/dev/null 2>&1 && echo -race)

.DEFAULT_GOAL := help

.PHONY: help
help: ## List the commands
	@awk -F ':.*## ' '/^[a-z0-9-]+:.*## / { printf "  %-14s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

# npm ci runs again only when the locked dependencies change.
web/node_modules/.package-lock.json: web/package.json web/package-lock.json
	cd web && npm ci
	@touch $@

.PHONY: web
web: web/node_modules/.package-lock.json ## Build the web app into web/dist
	cd web && npm run build

.PHONY: build
build: ## Compile bin/yamusi with the web app that "make web" built
	go build $(GOFLAGS_RELEASE) -o bin/yamusi ./cmd/yamusi

.PHONY: test
test: web/node_modules/.package-lock.json ## Run all tests
	CGO_ENABLED=$(if $(RACE),1,0) go test $(RACE) ./...
	cd web && npm test

.PHONY: e2e
e2e: ## Try the built bin/yamusi in a browser. Needs Playwright
	node web/e2e/run.js

.PHONY: lint
lint: web/node_modules/.package-lock.json ## Check formatting, types, and common mistakes
	golangci-lint run
	cd web && npm run check
	scripts/release notices -check

.PHONY: openapi
openapi: web/node_modules/.package-lock.json ## Regenerate the OpenAPI document and the web app's types
	go run ./cmd/yamusi openapi api/openapi.json
	cd web && npm run gen:api

.PHONY: notices
notices: web/node_modules/.package-lock.json ## Regenerate THIRD_PARTY_NOTICES.txt after changing dependencies
	scripts/release notices

.PHONY: docker
docker: ## Build the Docker image for this machine
	docker build --build-arg VERSION=$(VERSION) --tag $(IMAGE):dev .

.PHONY: dev
dev: web/node_modules/.package-lock.json ## Run the server and the web app with live reload
	@trap 'trap - TERM; kill 0' EXIT INT TERM; go run ./cmd/yamusi & cd web && npm run dev

# The commands below need a version, such as VERSION=0.0.1. See docs/releasing.md.

.PHONY: release-check
release-check: ## Check that VERSION can be released
	scripts/release check "$(VERSION)"

.PHONY: release-files
release-files: web ## Build the downloads of VERSION into dist
	scripts/release files "$(VERSION)"

.PHONY: release-image
release-image: web ## Build the image of VERSION. PLATFORMS=linux/amd64 leaves out the others
	scripts/release image "$(VERSION)"

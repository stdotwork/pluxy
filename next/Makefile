# Short names for the checks AGENTS.md ("Build and test") lists per folder. Run from next/.
# Each target runs the same commands as AGENTS.md and CI; those stay the reference.

.DEFAULT_GOAL := help
.PHONY: help panel build dev check go-check staticcheck lint rust-fmt comment-check test test-short test-quick ui ui-browser app-check app app-rust app-local tools all hooks

STATICCHECK_VERSION := v0.8.2

PORT ?= 8330
BASE ?= origin/main
OUT ?= dist
LOCAL ?= app/local-build

help: ## List the targets
	@awk -F':.*## ' '/^[a-z-]+:.*## /{printf "  make %-13s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

panel: ## Build the web panel core embeds (go generate ./internal/panel)
	go generate ./internal/panel

build: panel ## Build core with the panel, bundled extensions and coding-tool add-ons (OUT=dist)
	go run ./cmd/pluxy-pack -out $(OUT) -core

dev: ## Watch next/ui, rebuild the panel and serve it from a demo core (PORT=8330)
	@cd ui && bun install --frozen-lockfile --silent && exec bun dev.ts --port $(PORT)

check: go-check ui app-check rust-fmt comment-check ## The light checks CI's gate runs (clippy and the heavy runs: make tools, make test, the devbox)

go-check: staticcheck lint ## Go build, vet (for this system, Windows and macOS), gofmt, staticcheck and the source lints (fails if gofmt lists a file)
	go build ./...
	go vet ./...
	CGO_ENABLED=0 GOOS=windows go vet ./...
	CGO_ENABLED=0 GOOS=darwin go vet ./...
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "These files need gofmt (fix: gofmt -w .):"; echo "$$unformatted"; exit 1; \
	fi

staticcheck: ## Staticcheck for this system, Windows and macOS, at the version CI runs (STATICCHECK_VERSION, set here and used by next-ci.yml)
	@bin="$$(go env GOCACHE)/pluxy-staticcheck-$(STATICCHECK_VERSION)" && \
	GOBIN="$$bin" go install honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) && \
	status=0; \
	echo "staticcheck for this system"; "$$bin/staticcheck" ./... || status=1; \
	echo "staticcheck for Windows"; CGO_ENABLED=0 GOOS=windows "$$bin/staticcheck" ./... || status=1; \
	echo "staticcheck for macOS"; CGO_ENABLED=0 GOOS=darwin "$$bin/staticcheck" ./... || status=1; \
	exit $$status

lint: ## The source lints in internal/lint, each with an allowlist of today's sites that may only shrink
	go test -count=1 ./internal/lint

rust-fmt: ## cargo fmt --check in the desktop app and in app-tools
	cd app/src-tauri && cargo fmt --check
	cd app-tools && cargo fmt --check

comment-check: ## Fail on a comment this branch adds that AGENTS.md does not allow (BASE=origin/main; HEAD=rev, else the working tree)
	go run ./cmd/pluxy-commentcheck -base $(BASE) $(if $(HEAD),-head $(HEAD))

test: ## Whole Go suite with -race, including e2e, corpus and conformance
	CGO_ENABLED=1 go test -race -count=1 -timeout 20m ./...

test-short: ## Go suite with -race and -short, without e2e, corpus and conformance
	CGO_ENABLED=1 go test -race -count=1 -short $$(go list ./... | grep -Ev '/(e2e|corpus|conformance)(/|$$)')

test-quick: ## Go suite with -short, without -race, e2e, corpus and conformance: a pull request's CI run
	go test -count=1 -short -timeout 20m $$(go list ./... | grep -Ev '/(e2e|corpus|conformance)(/|$$)')

ui: ## UI kit: install, type check, Biome, unit tests
	cd ui && bun install --frozen-lockfile && bun run check && bun run lint && bun run test

ui-browser: ## UI kit browser test (headless Chromium)
	cd ui && bun run test:browser

app-check: ## Desktop app, bun side without the build: install (the kit's packages too), check, lint, test
	cd ui && bun install --frozen-lockfile
	cd app && bun install --frozen-lockfile && bun run check && bun run lint && bun run test

app: app-check ## Desktop app, bun side: app-check, then build
	cd app && bun run build

app-rust: ## Desktop app, Rust side: cargo fmt --check, cargo test
	cd app/src-tauri && cargo fmt --check && cargo test --locked

app-local: panel ## Desktop app you can open and use, with core, providers and tool add-ons inside (LOCAL=app/local-build)
	cd app && bun install --frozen-lockfile && bun run build && bun package.ts local $(abspath $(LOCAL))

tools: ## app-tools: cargo fmt --check, clippy, test
	cd app-tools && cargo fmt --check && cargo clippy --locked --all-targets -- -D warnings && cargo test --locked

all: check ui app ## check, ui and app (not the long suites)

hooks: ## Turn on the pre-commit hook in .githooks (formatting of staged files)
	git config core.hooksPath .githooks
	@echo "Pre-commit hook on for this clone and its worktrees. Turn it off: git config --unset core.hooksPath"

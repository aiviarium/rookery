# The Go code: rookery/ (the domain, the CLI, cmd/), platform/ and
# interfaces/, in one workspace (go.work). Every CI job of
# .github/workflows/go.yml is one target here, and runs the same way on a
# laptop. The Rust tree has its own commands; see AGENTS.md.

GO        ?= go
GOFLAGS   ?=
LINT      ?= golangci-lint
LINT_VERSION ?= v2.14.0
# Unit tests are bounded: nothing may stall.
TEST_TIMEOUT ?= 60s
E2E_TIMEOUT  ?= 5m

# The Postgres the platform's tests clone their databases from.
PG_NAME  ?= rookery-go-pg
PG_PORT  ?= 55433
PG_IMAGE ?= postgres:17-alpine
PG_URL   ?= postgres://rookery:rookery-test@127.0.0.1:$(PG_PORT)/postgres?sslmode=disable

DOMAIN    = ./rookery/... ./interfaces/...
PLATFORM  = ./platform/...

.PHONY: help go-check build vet lint fmt-check test gen-check platform-test integration e2e e2e-mesh pg-up pg-down go-test

help:
	@echo "go-check       build, vet, lint, gofmt and the unit tests (CI's first job)"
	@echo "test           the unit tests of rookery/ and interfaces/ (no Postgres)"
	@echo "platform-test  the platform's tests on Postgres (make pg-up first)"
	@echo "integration    the whole binary with the platform on Postgres"
	@echo "go-test        go test ./... over the workspace, the 30 s budget"
	@echo "e2e            rookery server install root@ADDRESS over SSH into an Incus container: on the mesh and signed in"
	@echo "pg-up, pg-down a local Postgres for the tests ($(PG_NAME) on 127.0.0.1:$(PG_PORT))"

go-check: build vet fmt-check lint test gen-check

build:
	$(GO) build $(DOMAIN) $(PLATFORM)

vet:
	$(GO) vet $(DOMAIN) $(PLATFORM)

fmt-check:
	@out=$$(gofmt -l rookery platform interfaces); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

lint:
	@if command -v $(LINT) >/dev/null 2>&1; then L=$(LINT); else L="$(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(LINT_VERSION)"; fi; \
	$$L run ./rookery/... ./platform/... ./interfaces/...

# The tests of embedded Nebula skip themselves under -race (a data race in
# Nebula 1.12.0, see rookery/internal/race), so they run again without it.
NEBULA_TESTS = ./rookery/mesh/... ./rookery/meshclient/... ./rookery/meshfacet/... ./rookery/hostd/...

test:
	$(GO) test -race -timeout $(TEST_TIMEOUT) $(DOMAIN) ./platform/seal/... ./platform/api/... ./platform/facets/... ./platform/internal/... ./platform/jobs/... ./platform/events/...
	$(GO) test -timeout $(TEST_TIMEOUT) $(NEBULA_TESTS)

gen-check:
	cd interfaces && $(GO) run ./cmd/gen -check

platform-test:
	ROOKERY_TEST_POSTGRES=$${ROOKERY_TEST_POSTGRES:-$(PG_URL)} $(GO) test -race -timeout $(TEST_TIMEOUT) $(PLATFORM)

integration:
	ROOKERY_TEST_POSTGRES=$${ROOKERY_TEST_POSTGRES:-$(PG_URL)} $(GO) test -race -timeout $(TEST_TIMEOUT) -run Integration -count=1 ./rookery/cmd/...

go-test:
	ROOKERY_TEST_POSTGRES=$${ROOKERY_TEST_POSTGRES:-$(PG_URL)} $(GO) test -timeout $(TEST_TIMEOUT) $(DOMAIN) $(PLATFORM)

# Its own module (chromedp needs Go 1.25), outside the workspace. Needs
# Incus (a member of incus-admin), Docker and Chrome.
# e2e-mesh is e2e: the one end-to-end test is the install over SSH onto
# the mesh (phase 2a), which covers phase 1's too.
e2e-mesh: e2e

e2e:
	cd rookery/e2e && GOWORK=off $(GO) test -tags e2e -timeout $(E2E_TIMEOUT) -count=1 -v ./

pg-up:
	@if ! docker inspect $(PG_NAME) >/dev/null 2>&1; then \
	  docker run -d --name $(PG_NAME) -e POSTGRES_USER=rookery -e POSTGRES_PASSWORD=rookery-test \
	    -p 127.0.0.1:$(PG_PORT):5432 $(PG_IMAGE) -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null; \
	else docker start $(PG_NAME) >/dev/null; fi
	@for i in $$(seq 1 60); do docker exec $(PG_NAME) pg_isready -U rookery -q && break; sleep 0.5; done; \
	docker exec $(PG_NAME) pg_isready -U rookery -q || { echo "Postgres did not start within 30 s; see docker logs $(PG_NAME)"; exit 1; }
	@echo "export ROOKERY_TEST_POSTGRES='$(PG_URL)'"

pg-down:
	docker rm -f $(PG_NAME) >/dev/null 2>&1 || true

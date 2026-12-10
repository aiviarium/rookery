# What scripts/check does not (see the repository's AGENTS.md): regenerating
# the interface files, a Postgres for the tests, a hub for developing clients
# and the release files. Run from this folder.

GO        ?= go
BUN       ?= bun

# The Postgres the tests clone their databases from.
PG_NAME  ?= magpie-pg
PG_PORT  ?= 55434
PG_IMAGE ?= postgres:17-alpine
PG_URL   ?= postgres://magpie:magpie-test@127.0.0.1:$(PG_PORT)/postgres?sslmode=disable

.PHONY: help gen pg-up pg-down dev-hub replica-bundle dist dist-files

help:
	@echo "gen            write the files generated from ../interfaces/: documents, vectors, docs and packages/api"
	@echo "pg-up, pg-down a local Postgres for the tests ($(PG_NAME) on 127.0.0.1:$(PG_PORT)); then ROOKERY_TEST_POSTGRES=... go test ./..."
	@echo "dev-hub        the dev host on a fresh database of ROOKERY_TEST_POSTGRES (FRONTEND=DIR serves a client's build); prints one line of JSON"
	@echo "replica-bundle build replica/bundle from packages/replica (bun install at the repository's root first)"
	@echo "dist           the release's files in $(DIST): magpie for each system, magpie-install.sh, magpie-release.json, the client packages, SHA256SUMS"

gen:
	../interfaces/heron/generate.sh
	cd ../interfaces && $(GO) run ./cmd/gen

pg-up:
	@if ! docker inspect $(PG_NAME) >/dev/null 2>&1; then \
	  docker run -d --name $(PG_NAME) -e POSTGRES_USER=magpie -e POSTGRES_PASSWORD=magpie-test \
	    -p 127.0.0.1:$(PG_PORT):5432 $(PG_IMAGE) -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null; \
	else docker start $(PG_NAME) >/dev/null; fi
	@for i in $$(seq 1 60); do docker exec $(PG_NAME) pg_isready -h 127.0.0.1 -U magpie -q && break; sleep 0.5; done; \
	docker exec $(PG_NAME) pg_isready -h 127.0.0.1 -U magpie -q || { echo "Postgres did not start within 30 s; see docker logs $(PG_NAME)"; exit 1; }
	@echo "export ROOKERY_TEST_POSTGRES='$(PG_URL)'"

pg-down:
	docker rm -f $(PG_NAME) >/dev/null 2>&1 || true

dev-hub:
	$(GO) run ./cmd/devhub $(if $(FRONTEND),-frontend $(FRONTEND))

# The live documents' replica, packages/replica, on Bun, and the bundle in
# replica/bundle that magpie embeds: scripts/check js finds it stale when it
# differs from a fresh build.
replica-bundle:
	cd packages/replica && $(BUN) run build

# The release: magpie for every system, from one Linux machine (no C), the
# install script and manifest under magpie- names (the release holds other
# programs' files too), and the client packages as tarballs. The repository's
# make dist builds these files with its own (dist-files) and sums them all.
DIST    ?= dist
VERSION ?= $(shell git describe --tags --match 'v*' 2>/dev/null | sed 's/^v//')
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
RELEASE_TARGETS = linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64
LDFLAGS = -s -w -X main.version=$(or $(VERSION),0.0.0-dev+$(shell git rev-parse --short HEAD)) -X main.commit=$(COMMIT)
HOST_TARGET = $(shell $(GO) env GOHOSTOS)-$(shell $(GO) env GOHOSTARCH)$(if $(filter windows,$(shell $(GO) env GOHOSTOS)),.exe)

dist: dist-files
	cd $(DIST) && sha256sum magpie-* > SHA256SUMS

dist-files:
	@mkdir -p $(DIST)
	@for t in $(RELEASE_TARGETS); do os=$${t%/*}; arch=$${t#*/}; ext=; [ $$os = windows ] && ext=.exe; \
	  echo "magpie-$$os-$$arch$$ext"; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/magpie-$$os-$$arch$$ext ./cmd/magpie || exit 1; done
	cp install.sh $(DIST)/magpie-install.sh
	$(DIST)/magpie-$(HOST_TARGET) version --json > $(DIST)/magpie-release.json
	@# The client packages, @aiviarium/magpie-api and @aiviarium/magpie-docs, as
	@# magpie-api-VERSION.tgz and magpie-docs-VERSION.tgz, packed from a staging
	@# copy (.pack/) with the release's version.
	@v=$$(jq -r .version $(DIST)/magpie-release.json); \
	mkdir -p .pack/api .pack/docs && cp -R packages/api/src packages/api/package.json .pack/api/ && cp -R packages/docs/src .pack/docs/; \
	jq --arg v "$$v" '.version = $$v | del(.private, .scripts, .devDependencies)' packages/api/package.json > .pack/api/package.json; \
	jq --arg v "$$v" '.version = $$v | del(.private)' packages/docs/package.json > .pack/docs/package.json; \
	for p in api docs; do (cd .pack/$$p && npm pack --silent --pack-destination $(abspath $(DIST)) >/dev/null) && mv $(DIST)/aiviarium-magpie-$$p-*.tgz $(DIST)/magpie-$$p-$$v.tgz; done

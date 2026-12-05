# Rookery: rookery/ (the domain, the CLI, cmd/), platform/ and interfaces/
# in one Go workspace (go.work), with sdk/, host/ and api/ in TypeScript.
# Every job of .github/workflows/ci.yml is one target here, and runs the
# same way on a laptop.

GO        ?= go
GOFLAGS   ?=
LINT      ?= golangci-lint
LINT_VERSION ?= v2.14.0
# Unit tests are bounded: nothing may stall. The bound is per test
# binary, and CI runs many at once on a few cores, which stretches a
# package's wall time several times over: the bound is for hangs, not speed.
TEST_TIMEOUT ?= 3m
E2E_TIMEOUT  ?= 5m
# The apply contract installs a desktop for real.
CONTRACT_TIMEOUT ?= 15m
# The machine images: the Docker and Incus container
# images $(MACHINE_IMAGE), their apply variant $(MACHINE_IMAGE)-apply (the
# e2e's hosts) and the Incus VM image $(MACHINE_IMAGE)-vm. Incus from a shell older than the incus-admin group:
# INCUS="sg incus-admin -c".
MACHINE_IMAGE ?= rookery-machine

# The Postgres the platform's tests clone their databases from.
PG_NAME  ?= rookery-go-pg
PG_PORT  ?= 55433
PG_IMAGE ?= postgres:17-alpine
PG_URL   ?= postgres://rookery:rookery-test@127.0.0.1:$(PG_PORT)/postgres?sslmode=disable

DOMAIN    = ./rookery/... ./interfaces/...
PLATFORM  = ./platform/...
# The platform's packages whose tests need no Postgres; dbtx's run in platform-test.
PLATFORM_UNIT = ./platform/seal/... ./platform/api/... ./platform/jobs/... ./platform/events/... ./platform/filter/... \
	./platform/internal/codes ./platform/internal/dyn ./platform/internal/ids ./platform/internal/names \
	./platform/internal/plain ./platform/internal/rank ./platform/internal/signal

.PHONY: help go-check build vet lint fmt-check test dep-direction gen-check platform-test integration e2e e2e-machines pg-up pg-down go-test e2e-nest \
	bun-check bun-deps host-bundle host-bundle-check exthost-test plugin-definitions apply-contract machine-images engine-contract dev-hub \
	media-iso boot-test cross dist sh-check vale cli-reference cli-reference-check

help:
	@echo "go-check       build, vet, lint, gofmt and the unit tests (CI's first job)"
	@echo "test           the unit tests of rookery/ and interfaces/ (no Postgres)"
	@echo "dep-direction  the dependency checks alone: no client's name in what Rookery ships, the platform apart from the domain, no Postgres in the domain"
	@echo "platform-test  the platform's tests on Postgres (make pg-up first)"
	@echo "integration    the whole binary on its SQLite state"
	@echo "go-test        go test ./... over the workspace, the 30 s budget"
	@echo "e2e            rookery server install root@ADDRESS over SSH into an Incus container, then hosts, applies and machines"
	@echo "e2e-machines   a node in an Incus container makes machines, from a server in the test's process"
	@echo "e2e-nest       rookery server install --nest over SSH: the server is a nest of its own and makes a machine"
	@echo "pg-up, pg-down a local Postgres for the tests ($(PG_NAME) on 127.0.0.1:$(PG_PORT))"
	@echo "bun-check      biome, tsc and bun test for sdk/ and host/"
	@echo "host-bundle    build the extension host into platform/exthost/bundle"
	@echo "bun-deps       bun install, for the tests that run plugins from the checkout"
	@echo "exthost-test   the extension host and the plugins on the real Bun host, from Go"
	@echo "plugin-definitions evaluate the built-in plugins' plugin.ts into rookery/plugins/definitions"
	@echo "apply-contract the fake Ansible against ansible-playbook, in an Incus container"
	@echo "machine-images the machine images for Docker and Incus and their apply variant, rebuilt when the recipe changes or weekly"
	@echo "engine-contract the Incus and Docker fakes against the real engines here"
	@echo "dev-hub        a Rookery with fakes on loopback for developing clients (FRONTEND=dir serves a web build)"
	@echo "media-iso      download Ubuntu Server's ISO for the boot test, checked against SHA256SUMS"
	@echo "boot-test      the installer media in QEMU: USB and ISO install unattended and enrol (needs KVM)"
	@echo "cross          build the CLI for macOS and Windows, as a check"
	@echo "dist           the release's files in $(DIST): rookery for each system, webdev, the install scripts, release.json and SHA256SUMS"
	@echo "sh-check       the shell syntax of install.sh and the recipes"
	@echo "vale           Vale on the docs and the plugins' guides"
	@echo "cli-reference  write the docs' command reference from rookery help --markdown"
	@echo "cli-reference-check  the command reference matches the program"

go-check: build vet fmt-check lint test gen-check

build:
	$(GO) build $(DOMAIN) $(PLATFORM)

vet:
	$(GO) vet $(DOMAIN) $(PLATFORM)
	$(GO) vet -tags boot ./rookery/media/boottest/

fmt-check:
	@out=$$(gofmt -l rookery platform interfaces); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

lint:
	@if command -v $(LINT) >/dev/null 2>&1; then L=$(LINT); else L="$(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(LINT_VERSION)"; fi; \
	$$L run ./rookery/... ./platform/... ./interfaces/...

# The tests of embedded Nebula skip themselves under -race (a data race in
# Nebula 1.12.0, see rookery/internal/race), so they run again without it:
# those tests alone, by name. A new one goes into NEBULA_RUN.
NEBULA_TESTS = ./rookery/mesh/... ./rookery/meshclient/... ./rookery/meshfacet/... ./rookery/hostd/...
NEBULA_RUN = ^(TestJoin|TestReloadsTheBlocklist|TestQUICInitialPacketsFit|TestFirewallAndRevocation|TestPersonJoinsRenewsAndIsRevoked|TestHostJoinsAndRenews|TestInvites|TestJoinAndRenewOverTheMesh|TestJoinRenewRevokeThroughTheHub)$$
# Single-threaded tests that the race detector only slows: the copy of
# charmbracelet/x/vt's own tests.
NORACE_TESTS = ./rookery/term/vt/

test:
	$(GO) test -count=1 -timeout $(TEST_TIMEOUT) ./rookery/internal/deprule
	$(GO) test -race -timeout $(TEST_TIMEOUT) $$($(GO) list $(DOMAIN) | grep -v '/rookery/term/vt$$') $(PLATFORM_UNIT)
	$(GO) test -timeout $(TEST_TIMEOUT) -run '$(NEBULA_RUN)' $(NEBULA_TESTS)
	$(GO) test -timeout $(TEST_TIMEOUT) $(NORACE_TESTS)

# Rookery names none of the projects that depend on it (the dependency direction), the platform
# never imports the domain, and the domain never reaches Postgres. They are among the unit tests
# of `make test`, so CI's test job runs them; this runs them alone.
dep-direction:
	$(GO) test -count=1 ./rookery/internal/deprule

gen-check:
	cd interfaces && $(GO) run ./cmd/gen -check

# The built-in plugins' definitions, evaluated by the sandbox, so a
# machine without Bun has them; exthost-test says when they are stale.
plugin-definitions: host-bundle
	ROOKERY_UPDATE_DEFINITIONS=1 $(GO) test -count=1 -run TestBuiltinDefinitionsAreCurrent ./rookery/cmd/rookery/

platform-test:
	ROOKERY_TEST_POSTGRES=$${ROOKERY_TEST_POSTGRES:-$(PG_URL)} $(GO) test -race -timeout $(TEST_TIMEOUT) $(PLATFORM)

integration:
	$(GO) test -race -timeout $(TEST_TIMEOUT) -run Integration -count=1 ./rookery/cmd/...

go-test:
	ROOKERY_TEST_POSTGRES=$${ROOKERY_TEST_POSTGRES:-$(PG_URL)} $(GO) test -timeout $(TEST_TIMEOUT) $(DOMAIN) $(PLATFORM)

# rookery/e2e is its own module (chromedp), outside the workspace. It needs
# Incus (a member of incus-admin) and Docker; e2e also Chrome. e2e is the
# whole of it, from the install over SSH; e2e-machines only the machines,
# from a server in the test's process (pull requests run it).
E2E = cd rookery/e2e && ROOKERY_MACHINE_IMAGE=$(MACHINE_IMAGE) GOWORK=off $(GO) test -tags e2e -count=1 -v

e2e: machine-images
	$(E2E) -timeout $(E2E_TIMEOUT) -run TestInstallOverSSH ./

e2e-machines: machine-images
	$(E2E) -timeout $(E2E_TIMEOUT) -run TestMachines ./

# The server as a nest of its own, which makes a real machine.
NEST_TIMEOUT ?= 15m
e2e-nest: machine-images
	$(E2E) -timeout $(NEST_TIMEOUT) -run TestServerNest ./

apply-contract: machine-images
	$(E2E) -timeout $(CONTRACT_TIMEOUT) -run TestApplyContract ./

# One recipe, rookery/machine/image, in two variants; the script does
# nothing while the images are current. The VM image is Ubuntu's cloud image, copied once.
machine-images:
	NAME=$(MACHINE_IMAGE) rookery/machine/image/build.sh
	@if [ -n "$$INCUS" ]; then I="$$INCUS"; else I="sh -c"; fi; \
	if $$I "incus list" >/dev/null 2>&1 && ! $$I "incus image show $(MACHINE_IMAGE)-vm" >/dev/null 2>&1; then \
	  NAME=$(MACHINE_IMAGE)-vm rookery/machine/image/vm.sh; fi

# The fakes' contract against this machine's Incus and Docker, with the
# machine image (make machine-images).
engine-contract: machine-images
	ROOKERY_ENGINE_CONTRACT=1 ROOKERY_MACHINE_IMAGE=$(MACHINE_IMAGE) $(GO) test -timeout $(TEST_TIMEOUT) -count=1 -run 'TestReal' ./rookery/machine/enginetest/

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

# The plugin SDK and the extension host (TypeScript, on Bun). Sparrow's
# protocol package is a workspace member from the deps/sparrow submodule,
# built by bun install.
BUN ?= bun

# The TypeScript packages the host, the SDK and the fixture plugins
# import, from bun.lock. Tests that run plugins skip without them.
bun-deps:
	@test -e node_modules/@rookery/sdk/package.json || $(BUN) install --frozen-lockfile

bun-check: bun-deps
	$(BUN)x biome ci sdk host rookery/plugins platform/plugins/testdata
	$(BUN)x tsc -p sdk/tsconfig.json --noEmit
	$(BUN)x tsc -p host/tsconfig.json --noEmit
	$(BUN)x tsc -p rookery/plugins/tsconfig.json --noEmit
	$(BUN) test sdk/test host/test

# rookery embeds the host's bundle; CI checks it matches the sources.
host-bundle: bun-deps
	cd host && $(BUN) run build

host-bundle-check: host-bundle
	@out=$$(git status --porcelain -- platform/exthost/bundle); if [ -n "$$out" ]; then \
	  echo "platform/exthost/bundle is out of date; run make host-bundle:"; echo "$$out"; exit 1; fi

exthost-test: bun-deps
	$(GO) test -race -timeout $(TEST_TIMEOUT) ./platform/exthost/... ./platform/plugins/...
	$(GO) test -race -timeout $(TEST_TIMEOUT) -run 'TestFixturePluginThroughTheHub|TestBuiltinDefinitionsAreCurrent' ./rookery/cmd/rookery/

# A Rookery with fakes and a fake host, on loopback, for developing clients
# against: it prints its address, tokens and the configuration a desktop page
# gets. Rookery has no UI; FRONTEND serves a client's web build at its root.
dev-hub:
	$(GO) run ./rookery/cmd/webdev $(if $(FRONTEND),-frontend $(FRONTEND))

# The installer media. The boot test builds the USB image and the
# ISO from Ubuntu's ISO, boots each in QEMU on a blank disk, and waits until
# the installed machine shows online in `rookery host list` of a server in
# the test's process. It needs KVM, qemu-system-x86_64, qemu-img, xorriso
# and OVMF; ROOKERY_BOOT_ISO uses an ISO already here. It is not part of
# pull requests (.github/workflows/media.yml runs it weekly).
BOOT_CACHE   ?= $(HOME)/.cache/rookery-boot
BOOT_TIMEOUT ?= 30m

media-iso:
	$(GO) run ./rookery/cmd/rookery media fetch --dir $(BOOT_CACHE)

boot-test:
	ROOKERY_BOOT_CACHE=$${ROOKERY_BOOT_CACHE:-$(BOOT_CACHE)} $(GO) test -tags boot -timeout $(BOOT_TIMEOUT) -count=1 -v -run TestBoot ./rookery/media/boottest/

# The release (.github/workflows/release.yml): one static binary for each
# system, which embeds the extension host's bundle,
# the Ansible role and the built-in plugins, named as install.sh and
# install.ps1 fetch them; webdev-linux-amd64, the hub with fakes that
# clients' CI runs against; the install scripts; release.json, the
# release manifest the program for this machine prints; and SHA256SUMS
# over all of them. VERSION is a tag without its v.
DIST    ?= dist
VERSION ?= $(shell git describe --tags --match 'v*' 2>/dev/null | sed 's/^v//')
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
RELEASE_TARGETS = linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64
LDFLAGS = -s -w -X main.version=$(or $(VERSION),0.0.0-dev+$(shell git rev-parse --short HEAD)) -X main.commit=$(COMMIT)
HOST_TARGET = $(shell $(GO) env GOHOSTOS)-$(shell $(GO) env GOHOSTARCH)$(if $(filter windows,$(shell $(GO) env GOHOSTOS)),.exe)

dist:
	@mkdir -p $(DIST)
	@for t in $(RELEASE_TARGETS); do os=$${t%/*}; arch=$${t#*/}; ext=; [ $$os = windows ] && ext=.exe; \
	  echo "rookery-$$os-$$arch$$ext"; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/rookery-$$os-$$arch$$ext ./rookery/cmd/rookery || exit 1; done
	@echo webdev-linux-amd64
	@CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "-s -w" -o $(DIST)/webdev-linux-amd64 ./rookery/cmd/webdev
	cp install.sh install.ps1 $(DIST)/
	$(DIST)/rookery-$(HOST_TARGET) version --json > $(DIST)/release.json
	cd $(DIST) && sha256sum rookery-* webdev-* install.sh install.ps1 release.json > SHA256SUMS

cross:
	@for t in darwin/amd64 darwin/arm64 windows/amd64; do \
	  CGO_ENABLED=0 GOOS=$${t%/*} GOARCH=$${t#*/} $(GO) build -o /dev/null ./rookery/cmd/rookery || exit 1; done

sh-check:
	sh -n install.sh
	bash -n recipes/rescue-install/install.sh
	@if command -v shellcheck >/dev/null; then shellcheck install.sh recipes/rescue-install/install.sh; fi

vale:
	vale --output=line --minAlertLevel=warning docs/AGENTS.md docs/content/docs rookery/plugins/*/guide.md

# The docs' command reference is the program's own: rookery help --markdown.
CLI_REFERENCE = docs/content/docs/(guide)/reference/cli.mdx

cli-reference:
	$(GO) run ./rookery/cmd/rookery help --markdown > '$(CLI_REFERENCE)'

cli-reference-check:
	@$(GO) run ./rookery/cmd/rookery help --markdown | diff -u '$(CLI_REFERENCE)' - || { \
	  echo "$(CLI_REFERENCE) is out of date; run make cli-reference"; exit 1; }
